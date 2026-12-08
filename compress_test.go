package tango_test

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/storage"
	"github.com/angvp/tango/storage/local"
)

// rawClient neither asks for nor decodes compression, so a test sees the
// headers and bytes the server sent.
var rawClient = &http.Client{Transport: &http.Transport{DisableCompression: true}}

var bigJSON = map[string]string{"text": strings.Repeat("compress me ", 200)}

func compressServer(t *testing.T, config tango.Config, routes tango.URLs) *httptest.Server {
	t.Helper()
	handler, _, _ := observedSite(t, config, routes, nil)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func fetch(t *testing.T, server *httptest.Server, method, path string, header map[string]string) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(method, server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range header {
		request.Header.Set(name, value)
	}
	response, err := rawClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("reading the body: %v", err)
	}
	return response, body
}

func gunzip(t *testing.T, body []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	plain, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("bad gzip: %v", err)
	}
	return plain
}

func hasVary(response *http.Response) bool {
	for _, value := range response.Header.Values("Vary") {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "Accept-Encoding") {
				return true
			}
		}
	}
	return false
}

func jsonRoutes(opts ...tango.RouteOption) tango.URLs {
	return tango.URLs{
		tango.Path(http.MethodGet, "/big/", func(ctx *tango.Context) error { return ctx.JSON(200, bigJSON) }, opts...),
		tango.Path(http.MethodHead, "/big/", func(ctx *tango.Context) error { return ctx.JSON(200, bigJSON) }, opts...),
		tango.Path(http.MethodGet, "/small/", func(ctx *tango.Context) error { return ctx.JSON(200, "tiny") }, opts...),
		tango.Path(http.MethodGet, "/png/", func(ctx *tango.Context) error {
			ctx.ResponseWriter().Header().Set("Content-Type", "image/png")
			_, err := ctx.ResponseWriter().Write(bytes.Repeat([]byte{0x89}, 4096))
			return err
		}, opts...),
		tango.Path(http.MethodGet, "/encoded/", func(ctx *tango.Context) error {
			ctx.ResponseWriter().Header().Set("Content-Type", "application/json")
			ctx.ResponseWriter().Header().Set("Content-Encoding", "gzip")
			_, err := ctx.ResponseWriter().Write(bytes.Repeat([]byte("x"), 4096))
			return err
		}, opts...),
		tango.Path(http.MethodGet, "/empty/", func(ctx *tango.Context) error { return nil }, opts...),
		tango.Path(http.MethodGet, "/sniffed/", func(ctx *tango.Context) error {
			_, err := ctx.ResponseWriter().Write([]byte("<!DOCTYPE html><p>" + strings.Repeat("hello ", 400)))
			return err
		}, opts...),
	}
}

func TestCompressGzipsLargeJSON(t *testing.T) {
	server := compressServer(t, tango.Config{}, jsonRoutes(tango.Compress()))
	plainResponse, plain := fetch(t, server, http.MethodGet, "/items/big/", nil)
	response, body := fetch(t, server, http.MethodGet, "/items/big/", map[string]string{"Accept-Encoding": "gzip"})
	if response.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q", response.Header.Get("Content-Encoding"))
	}
	if response.ContentLength != -1 && response.ContentLength != int64(len(body)) {
		t.Fatalf("Content-Length %d for %d bytes", response.ContentLength, len(body))
	}
	if !bytes.Equal(gunzip(t, body), plain) {
		t.Fatal("decoded body differs from the uncompressed one")
	}
	if !hasVary(response) || !hasVary(plainResponse) {
		t.Fatal("Vary: Accept-Encoding missing")
	}
	if plainResponse.Header.Get("Content-Encoding") != "" {
		t.Fatal("compressed without Accept-Encoding")
	}
}

func TestCompressLeavesAlone(t *testing.T) {
	server := compressServer(t, tango.Config{}, jsonRoutes(tango.Compress()))
	gzipOK := map[string]string{"Accept-Encoding": "gzip"}
	for _, tt := range []struct {
		name, method, path string
		header             map[string]string
	}{
		{"a body under 1 KiB", http.MethodGet, "/items/small/", gzipOK},
		{"a type off the allow-list", http.MethodGet, "/items/png/", gzipOK},
		{"HEAD", http.MethodHead, "/items/big/", gzipOK},
		{"a handler that writes nothing, no gzip asked", http.MethodGet, "/items/empty/", nil},
		{"gzip refused with q=0", http.MethodGet, "/items/big/", map[string]string{"Accept-Encoding": "gzip;q=0, identity"}},
		{"a handler that writes nothing", http.MethodGet, "/items/empty/", gzipOK},
		{"nothing supported, identity refused", http.MethodGet, "/items/big/", map[string]string{"Accept-Encoding": "compress, identity;q=0"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response, _ := fetch(t, server, tt.method, tt.path, tt.header)
			if response.StatusCode != 200 || response.Header.Get("Content-Encoding") != "" {
				t.Fatalf("status %d, Content-Encoding %q", response.StatusCode, response.Header.Get("Content-Encoding"))
			}
			if !hasVary(response) {
				t.Fatal("Vary: Accept-Encoding missing")
			}
		})
	}
	response, body := fetch(t, server, http.MethodGet, "/items/encoded/", gzipOK)
	if response.Header.Get("Content-Encoding") != "gzip" || string(body) != strings.Repeat("x", 4096) {
		t.Fatal("an already encoded response was encoded again")
	}
}

func TestCompressSniffsTheUncompressedBody(t *testing.T) {
	server := compressServer(t, tango.Config{}, jsonRoutes(tango.Compress()))
	response, body := fetch(t, server, http.MethodGet, "/items/sniffed/", map[string]string{"Accept-Encoding": "gzip"})
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("Content-Type = %q", response.Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(string(gunzip(t, body)), "<!DOCTYPE html>") {
		t.Fatal("bad body")
	}
}

func TestCompressHonoursQValues(t *testing.T) {
	server := compressServer(t, tango.Config{}, jsonRoutes(tango.Compress()))
	response, _ := fetch(t, server, http.MethodGet, "/items/big/", map[string]string{"Accept-Encoding": "br;q=1, gzip;q=0.5"})
	if response.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip, the only one offered", response.Header.Get("Content-Encoding"))
	}
	response, _ = fetch(t, server, http.MethodGet, "/items/big/", map[string]string{"Accept-Encoding": "*"})
	if response.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("wildcard: Content-Encoding = %q", response.Header.Get("Content-Encoding"))
	}
}

func TestCompressOrderDoesNotMatter(t *testing.T) {
	stamp := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Stamp", "yes")
			next.ServeHTTP(w, r)
		})
	}
	routes := tango.URLs{
		tango.Path(http.MethodGet, "/a/", func(ctx *tango.Context) error { return ctx.JSON(200, bigJSON) }, tango.Compress(), tango.Use(stamp)),
		tango.Path(http.MethodGet, "/b/", func(ctx *tango.Context) error { return ctx.JSON(200, bigJSON) }, tango.Use(stamp), tango.Compress()),
		tango.JSONPath(http.MethodGet, "/c/", func(ctx *tango.Context, _ struct{}) (map[string]string, error) { return bigJSON, nil }, tango.Compress()),
	}
	for _, scope := range []tango.MiddlewareScope{tango.MiddlewareScopeRoutes, tango.MiddlewareScopeAll} {
		server := compressServer(t, tango.Config{MiddlewareScope: scope}, routes)
		for _, path := range []string{"/items/a/", "/items/b/", "/items/c/"} {
			response, _ := fetch(t, server, http.MethodGet, path, map[string]string{"Accept-Encoding": "gzip"})
			if response.Header.Get("Content-Encoding") != "gzip" {
				t.Fatalf("scope %v %s: Content-Encoding = %q", scope, path, response.Header.Get("Content-Encoding"))
			}
		}
	}
}

func TestCompressLevelRejectsOutOfRange(t *testing.T) {
	for _, level := range []int{0, 10, -2} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("CompressLevel(%d) did not panic", level)
				}
			}()
			tango.Compress(tango.CompressLevel(level))
		}()
	}
	server := compressServer(t, tango.Config{}, jsonRoutes(tango.Compress(tango.CompressLevel(1))))
	response, body := fetch(t, server, http.MethodGet, "/items/big/", map[string]string{"Accept-Encoding": "gzip"})
	if response.Header.Get("Content-Encoding") != "gzip" || len(gunzip(t, body)) == 0 {
		t.Fatal("level 1 did not compress")
	}
}

func storageServer(t *testing.T) (*httptest.Server, storage.Object, []byte) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := local.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(strings.Repeat("a line of a plain text report\n", 300))
	object, err := store.Put(context.Background(), bytes.NewReader(content), storage.PutOptions{MaxSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	server := compressServer(t, tango.Config{}, tango.URLs{
		tango.Path(http.MethodGet, "/file/", func(ctx *tango.Context) error {
			return storage.Serve(ctx.ResponseWriter(), ctx.Request(), store, object.Key, storage.ServeOptions{Filename: "report.txt"})
		}, tango.Compress()),
	})
	return server, object, content
}

func TestCompressedStorageDownloadArrivesWhole(t *testing.T) {
	server, _, content := storageServer(t)
	response, body := fetch(t, server, http.MethodGet, "/items/file/", map[string]string{"Accept-Encoding": "gzip"})
	if response.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q", response.Header.Get("Content-Encoding"))
	}
	if !bytes.Equal(gunzip(t, body), content) {
		t.Fatal("download differs")
	}
	etag := response.Header.Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("ETag %q is not weak", etag)
	}
	revalidated, _ := fetch(t, server, http.MethodGet, "/items/file/", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": etag})
	if revalidated.StatusCode != http.StatusNotModified || !hasVary(revalidated) {
		t.Fatalf("revalidation: %d, Vary %v", revalidated.StatusCode, hasVary(revalidated))
	}
}

func TestCompressedRouteServesRangesUncompressed(t *testing.T) {
	server, _, content := storageServer(t)
	response, body := fetch(t, server, http.MethodGet, "/items/file/", map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=10-109"})
	if response.StatusCode != http.StatusPartialContent || response.Header.Get("Content-Encoding") != "" {
		t.Fatalf("status %d, Content-Encoding %q", response.StatusCode, response.Header.Get("Content-Encoding"))
	}
	if !bytes.Equal(body, content[10:110]) {
		t.Fatal("range differs")
	}
	if strings.HasPrefix(response.Header.Get("ETag"), "W/") {
		t.Fatal("ETag weakened without encoding")
	}
}

func TestCompressedSSEDeliversEachFlush(t *testing.T) {
	release := make(chan struct{})
	server := compressServer(t, tango.Config{}, tango.URLs{
		tango.Path(http.MethodGet, "/events/", func(ctx *tango.Context) error {
			w := ctx.ResponseWriter()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: first\n\n")
			w.(http.Flusher).Flush()
			<-release
			_, _ = io.WriteString(w, "data: second\n\n")
			return nil
		}, tango.Compress()),
	})
	defer close(release)
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/items/events/", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	response, err := rawClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Content-Encoding") != "" {
		t.Fatal("an event stream was encoded")
	}
	lines := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(response.Body).ReadString('\n')
		lines <- line
	}()
	select {
	case line := <-lines:
		if line != "data: first\n" {
			t.Fatalf("first line = %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the flushed event never arrived")
	}
}

// A JSON stream flushed before 1 KiB still arrives as it is flushed.
func TestCompressFlushBeforeTheMinimumStreams(t *testing.T) {
	release := make(chan struct{})
	server := compressServer(t, tango.Config{}, tango.URLs{
		tango.Path(http.MethodGet, "/stream/", func(ctx *tango.Context) error {
			w := ctx.ResponseWriter()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "[1,\n")
			http.NewResponseController(w).Flush()
			<-release
			_, _ = io.WriteString(w, "2]\n")
			return nil
		}, tango.Compress()),
	})
	defer close(release)
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/items/stream/", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	response, err := rawClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	lines := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(response.Body).ReadString('\n')
		lines <- line
	}()
	select {
	case line := <-lines:
		if line != "[1,\n" {
			t.Fatalf("first line = %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the flushed part never arrived")
	}
}

// A panicking View behind Recoverer still answers the clean 500.
func TestCompressDoesNotLeakAPanickingResponse(t *testing.T) {
	handler, _, _ := observedSite(t, tango.Config{MiddlewareScope: tango.MiddlewareScopeAll}, tango.URLs{
		tango.Path(http.MethodGet, "/boom/", func(ctx *tango.Context) error {
			ctx.ResponseWriter().Header().Set("Content-Type", "application/json")
			_, _ = ctx.ResponseWriter().Write([]byte(`{"partial":`))
			panic("boom")
		}, tango.Compress()),
	}, func(logger *slog.Logger) []tango.Middleware {
		return []tango.Middleware{tango.Recoverer(tango.WithRecoveryLogger(logger))}
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	response, body := fetch(t, server, http.MethodGet, "/items/boom/", map[string]string{"Accept-Encoding": "gzip"})
	if response.StatusCode != 500 || strings.Contains(string(body), "partial") {
		t.Fatalf("status %d body %q", response.StatusCode, body)
	}
}
