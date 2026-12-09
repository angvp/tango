package tango_test

import (
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/angvp/tango"
)

var errPageCause = errors.New("secret table bookshelf_v2 is gone")

func errorPagesSite(t *testing.T, pages *tango.ErrorPages, middleware ...tango.Middleware) http.Handler {
	t.Helper()
	handler, _, _ := observedSite(t, tango.Config{ErrorPages: pages}, tango.URLs{
		tango.Path(http.MethodGet, "/missing/", func(*tango.Context) error {
			return &tango.Error{Status: http.StatusNotFound, Message: "no such book", Err: errPageCause}
		}),
		tango.Path(http.MethodGet, "/conflict/", func(*tango.Context) error {
			return &tango.Error{Status: http.StatusConflict, Message: "already there", Code: "unique", Fields: map[string]string{"isbn": "taken"}}
		}),
		tango.Path(http.MethodGet, "/broken/", func(*tango.Context) error { return errPageCause }),
		tango.Path(http.MethodGet, "/ok/", func(ctx *tango.Context) error { return ctx.JSON(200, "fine") }),
	}, func(*slog.Logger) []tango.Middleware { return middleware })
	return handler
}

func get(handler http.Handler, path, accept string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/items"+path, nil)
	if accept != "" {
		request.Header.Set("Accept", accept)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

const browserAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

func TestErrorPagesNegotiate(t *testing.T) {
	handler := errorPagesSite(t, &tango.ErrorPages{})
	tests := []struct {
		name, path, accept string
		wantStatus         int
		wantHTML           bool
		wantText           string
	}{
		{"browser gets the 404 page", "/missing/", browserAccept, 404, true, "no such book"},
		{"browser gets the generic 500 page", "/broken/", browserAccept, 500, true, "Internal Server Error"},
		{"JSON client gets the Error body", "/missing/", "application/json", 404, false, `{"error":"no such book"}`},
		{"no Accept gets the Error body", "/missing/", "", 404, false, `{"error":"no such book"}`},
		{"JSON preferred over HTML", "/missing/", "application/json, text/html;q=0.5", 404, false, `{"error":"no such book"}`},
		{"HTML refused with q=0", "/missing/", "text/html;q=0, */*", 404, false, `{"error":"no such book"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := get(handler, tt.path, tt.accept)
			if response.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, tt.wantStatus)
			}
			isHTML := strings.HasPrefix(response.Header().Get("Content-Type"), "text/html")
			if isHTML != tt.wantHTML {
				t.Fatalf("Content-Type = %q, want HTML %v", response.Header().Get("Content-Type"), tt.wantHTML)
			}
			if !strings.Contains(response.Body.String(), tt.wantText) {
				t.Fatalf("body %q lacks %q", response.Body.String(), tt.wantText)
			}
			if strings.Contains(response.Body.String(), "bookshelf_v2") {
				t.Fatal("the cause reached the response")
			}
		})
	}
}

func TestHostErrorPagesWinAndFallBack(t *testing.T) {
	pages := &tango.ErrorPages{Templates: fstest.MapFS{
		"404.html": {Data: []byte(`<p>lost: {{.Message}} ({{.Status}})</p>`)},
		"4xx.html": {Data: []byte(`<p>client {{.Status}} {{.StatusText}} {{.Code}} {{range $k, $v := .Fields}}{{$k}}={{$v}}{{end}}</p>`)},
	}}
	handler := errorPagesSite(t, pages)
	if body := get(handler, "/missing/", browserAccept).Body.String(); body != "<p>lost: no such book (404)</p>" {
		t.Fatalf("404 page = %q", body)
	}
	if body := get(handler, "/conflict/", browserAccept).Body.String(); body != "<p>client 409 Conflict unique isbn=taken</p>" {
		t.Fatalf("4xx page = %q", body)
	}
	if body := get(handler, "/broken/", browserAccept).Body.String(); !strings.Contains(body, "Internal Server Error") || !strings.Contains(body, "<html") {
		t.Fatalf("missing 5xx.html did not fall back to the built-in page: %q", body)
	}
}

func TestBrokenHostTemplateFailsAtStartUp(t *testing.T) {
	_, err := tango.BuildRegistry(tango.Config{ErrorPages: &tango.ErrorPages{Templates: fstest.MapFS{
		"404.html": {Data: []byte(`{{.Message`)},
	}}})
	if err == nil {
		t.Fatal("a broken template was accepted")
	}
}

// The built-in page carries no inline script or style, so the strict policy
// allows it as is.
func TestBuiltInPageRunsUnderStrictCSP(t *testing.T) {
	handler := errorPagesSite(t, &tango.ErrorPages{}, tango.SecurityHeaders())
	response := get(handler, "/missing/", browserAccept)
	body := response.Body.String()
	if response.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("no CSP header")
	}
	for _, banned := range []string{"<script", "<style", "style=", "onload="} {
		if strings.Contains(body, banned) {
			t.Fatalf("built-in page has %s: %s", banned, body)
		}
	}
}

// Without ErrorPages, a browser still gets the covered JSON.
func TestNoErrorPagesKeepsJSON(t *testing.T) {
	handler := errorPagesSite(t, nil)
	response := get(handler, "/broken/", browserAccept)
	if response.Body.String() != "{\"error\":\"internal error\"}\n" {
		t.Fatalf("body = %q", response.Body.String())
	}
}

func TestErrorPagesTemplateSetAndDataHook(t *testing.T) {
	tmpl := template.Must(template.New("site").Parse(`
		{{define "header"}}<header data-cart="{{.CartCount}}">{{.Title}}</header>{{end}}
		{{define "4xx.html"}}{{template "header" .}}<p>{{.Page.Status}} {{.Page.Message}}</p>{{end}}
		{{define "5xx.html"}}{{.MissingMethod}}{{end}}
	`))
	pages := &tango.ErrorPages{
		TemplateSet: tmpl,
		Data: func(_ *http.Request, data tango.ErrorPageData) any {
			return struct {
				Title     string
				CartCount int
				Page      tango.ErrorPageData
			}{
				Title:     "Bookshop",
				CartCount: 3,
				Page:      data,
			}
		},
	}
	handler := errorPagesSite(t, pages)

	notFound := get(handler, "/missing/", browserAccept)
	body := notFound.Body.String()
	if notFound.Code != 404 || !strings.Contains(body, `<header data-cart="3">Bookshop</header><p>404 no such book</p>`) {
		t.Fatalf("404 with TemplateSet = %d %q", notFound.Code, body)
	}

	// A failing host template falls back to builtInErrorPage with ErrorPageData.
	broken := get(handler, "/broken/", browserAccept)
	if broken.Code != 500 || !strings.Contains(broken.Body.String(), "<h1>500 Internal Server Error</h1>") {
		t.Fatalf("500 fallback = %d %q", broken.Code, broken.Body.String())
	}
}

// The most specific name wins whichever source holds it: a Templates 404.html
// beats a TemplateSet 4xx.html, and the set's 4xx.html still serves the rest.
func TestErrorPagesSpecificNameWinsAcrossTemplateSources(t *testing.T) {
	pages := &tango.ErrorPages{
		Templates:   fstest.MapFS{"404.html": {Data: []byte(`<p>from the files: {{.Message}}</p>`)}},
		TemplateSet: template.Must(template.New("site").Parse(`{{define "4xx.html"}}<p>from the set: {{.Message}}</p>{{end}}`)),
	}
	handler := errorPagesSite(t, pages)
	if body := get(handler, "/missing/", browserAccept).Body.String(); !strings.Contains(body, "from the files: no such book") {
		t.Fatalf("404 = %q, want the Templates 404.html", body)
	}
	if body := get(handler, "/conflict/", browserAccept).Body.String(); !strings.Contains(body, "from the set: already there") {
		t.Fatalf("409 = %q, want the TemplateSet 4xx.html", body)
	}
}
