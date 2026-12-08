package brotli_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	andybrotli "github.com/andybalholm/brotli"
	"github.com/angvp/tango"
	"github.com/angvp/tango/compress/brotli"
)

var body = strings.Repeat("brotli shrinks repeated text ", 200)

func server(t *testing.T, opts ...brotli.Option) *httptest.Server {
	t.Helper()
	registry, err := tango.BuildRegistry(tango.Config{InstalledApps: []tango.App{tango.NewApp("pages", func(r *tango.Registry) error {
		return r.Routes().Include("/", tango.URLs{
			tango.Path(http.MethodGet, "/page/", func(ctx *tango.Context) error {
				ctx.ResponseWriter().Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, err := io.WriteString(ctx.ResponseWriter(), body)
				return err
			}, tango.Compress(tango.Encoders(brotli.Encoder(opts...)))),
		})
	})}})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return s
}

func get(t *testing.T, s *httptest.Server, acceptEncoding string) (string, []byte) {
	t.Helper()
	request, _ := http.NewRequest(http.MethodGet, s.URL+"/page/", nil)
	request.Header.Set("Accept-Encoding", acceptEncoding)
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.Header.Get("Content-Encoding"), raw
}

func TestBrotliWinsATieAndDecodes(t *testing.T) {
	s := server(t)
	encoding, raw := get(t, s, "gzip, br")
	if encoding != "br" {
		t.Fatalf("Content-Encoding = %q, want br", encoding)
	}
	plain, err := io.ReadAll(andybrotli.NewReader(bytes.NewReader(raw)))
	if err != nil || string(plain) != body {
		t.Fatalf("decoded body differs (err %v)", err)
	}
}

func TestQValuesStillDecide(t *testing.T) {
	s := server(t, brotli.Level(11))
	if encoding, _ := get(t, s, "gzip;q=1, br;q=0.5"); encoding != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", encoding)
	}
	if encoding, _ := get(t, s, "br"); encoding != "br" {
		t.Fatalf("Content-Encoding = %q, want br", encoding)
	}
}

func TestLevelRejectsOutOfRange(t *testing.T) {
	for _, level := range []int{-1, 12} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("Level(%d) did not panic", level)
				}
			}()
			brotli.Level(level)
		}()
	}
}
