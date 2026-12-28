package staticasset_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/angvp/tango"
	"github.com/angvp/tango/internal/staticasset"
)

var files = fstest.MapFS{"assets/site.min.css": {Data: []byte("abc")}}

func TestAnAssetIsNamedAndServedByItsContent(t *testing.T) {
	asset := staticasset.New(files, "/x/_assets/", "assets/site.min.css", "text/css; charset=utf-8")
	// The SHA-256 of "abc" starts with ba7816bf8f01cfea.
	if want := "/x/_assets/site.min.ba7816bf8f01cfea.css"; asset.URL != want {
		t.Fatalf("URL = %q, want %q", asset.URL, want)
	}

	registry := tango.NewRegistry()
	if err := registry.Routes().Include("", tango.URLs{tango.Path(http.MethodGet, asset.URL, asset.Serve)}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, asset.URL, nil))
	if response.Code != http.StatusOK || response.Body.String() != "abc" {
		t.Errorf("response = %d %q, want 200 \"abc\"", response.Code, response.Body)
	}
	for name, want := range map[string]string{
		"Content-Type":           "text/css; charset=utf-8",
		"Cache-Control":          "public, max-age=31536000, immutable",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := response.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestAMissingFilePanicsNamingIt(t *testing.T) {
	defer func() {
		message, _ := recover().(string)
		if !strings.Contains(message, "assets/gone.js") || !strings.Contains(message, "/x/_assets/") {
			t.Errorf("panic = %q, want one naming the file and its prefix", message)
		}
	}()
	staticasset.New(files, "/x/_assets/", "assets/gone.js", "text/javascript")
}
