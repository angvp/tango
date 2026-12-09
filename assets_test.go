package tango_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/angvp/tango"
)

func TestAssetsManifestHashedServingAndSRI(t *testing.T) {
	css := []byte("body { color: #111; }\n")
	fsys := fstest.MapFS{
		"css/site.css": {Data: css},
		"font.woff2":   {Data: []byte("woff2-bytes")},
	}
	assets, err := tango.NewAssets(fsys)
	if err != nil {
		t.Fatal(err)
	}

	hashedURL, err := assets.URL("css/site.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hashedURL, "/static/css/site.") || !strings.HasSuffix(hashedURL, ".css") || hashedURL == "/static/css/site.css" {
		t.Fatalf("URL = %q, want /static/css/site.<hash>.css", hashedURL)
	}

	sum := sha256.Sum256(css)
	wantSRI := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
	gotSRI, err := assets.Integrity("css/site.css")
	if err != nil || gotSRI != wantSRI {
		t.Fatalf("Integrity = %q, %v; want %q", gotSRI, err, wantSRI)
	}

	handler := assets.Handler()

	// Hashed path is served with immutable Cache-Control.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, hashedURL, nil))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), css) {
		t.Fatalf("hashed GET: status %d body %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("hashed Cache-Control = %q, want immutable", cc)
	}

	// Unhashed path is still served (for relative CSS references) without immutable.
	unhashed := httptest.NewRecorder()
	handler.ServeHTTP(unhashed, httptest.NewRequest(http.MethodGet, "/static/font.woff2", nil))
	if unhashed.Code != http.StatusOK || unhashed.Body.String() != "woff2-bytes" {
		t.Fatalf("unhashed GET: status %d body %q", unhashed.Code, unhashed.Body.String())
	}
	if cc := unhashed.Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
		t.Fatalf("unhashed Cache-Control = %q, must not be immutable", cc)
	}

	// Missing path returns 404.
	missing := httptest.NewRecorder()
	handler.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/static/nope.css", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing GET: status %d, want 404", missing.Code)
	}
}

func TestAssetsCDNBaseURLAndTemplateFailureOnUnknown(t *testing.T) {
	fsys := fstest.MapFS{"app.js": {Data: []byte("console.log(1)")}}
	assets, err := tango.NewAssets(fsys, tango.AssetBaseURL("https://cdn.example.com/assets"))
	if err != nil {
		t.Fatal(err)
	}
	gotURL, err := assets.URL("app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotURL, "https://cdn.example.com/assets/app.") || !strings.HasSuffix(gotURL, ".js") {
		t.Fatalf("CDN URL = %q", gotURL)
	}

	tmpl := template.Must(template.New("page").Funcs(assets.FuncMap()).Parse(`<script src="{{asset_url "missing.js"}}"></script>`))
	var out bytes.Buffer
	if err := tmpl.Execute(&out, nil); err == nil {
		t.Fatal("expected template render to fail on unknown asset")
	}
}
