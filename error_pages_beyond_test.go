package tango_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/csrf"
	"github.com/angvp/tango/ratelimit"
)

func beyondSite(t *testing.T, config tango.Config) http.Handler {
	t.Helper()
	limiter, err := ratelimit.NewLimiter(ratelimit.Options{Limit: 1, Refill: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	fixedKey := func(*http.Request) (string, error) { return "one", nil }
	handler, _, _ := observedSite(t, config, tango.URLs{
		tango.Path(http.MethodGet, "/books/", func(ctx *tango.Context) error { return ctx.JSON(200, "ok") }),
		tango.Path(http.MethodPost, "/form/", func(ctx *tango.Context) error { return ctx.JSON(200, "ok") }, tango.Use(csrf.Protect())),
		tango.Path(http.MethodGet, "/limited/", func(ctx *tango.Context) error { return ctx.JSON(200, "ok") }, tango.Use(ratelimit.Middleware(limiter, fixedKey))),
	}, nil)
	return handler
}

func send(handler http.Handler, method, path, accept string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	if accept != "" {
		request.Header.Set("Accept", accept)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func isHTML(r *httptest.ResponseRecorder) bool {
	return strings.HasPrefix(r.Header().Get("Content-Type"), "text/html")
}

func TestUnmatchedRoutesGetPages(t *testing.T) {
	handler := beyondSite(t, tango.Config{ErrorPages: &tango.ErrorPages{}})
	page := send(handler, http.MethodGet, "/nowhere/", browserAccept)
	if page.Code != 404 || !isHTML(page) {
		t.Fatalf("browser 404: %d %q", page.Code, page.Header().Get("Content-Type"))
	}
	body := send(handler, http.MethodGet, "/nowhere/", "application/json")
	if body.Code != 404 || body.Body.String() != "{\"error\":\"Not Found\",\"code\":\"not_found\"}\n" {
		t.Fatalf("JSON 404: %d %q", body.Code, body.Body.String())
	}
	for _, accept := range []string{browserAccept, "application/json"} {
		refused := send(handler, http.MethodDelete, "/items/books/", accept)
		if refused.Code != 405 || refused.Header().Get("Allow") == "" {
			t.Fatalf("405 for %q: %d Allow=%q", accept, refused.Code, refused.Header().Get("Allow"))
		}
		if accept == browserAccept && !isHTML(refused) {
			t.Fatal("browser 405 is not a page")
		}
		if accept != browserAccept && refused.Body.String() != "{\"error\":\"Method Not Allowed\",\"code\":\"method_not_allowed\"}\n" {
			t.Fatalf("JSON 405 = %q", refused.Body.String())
		}
	}
}

func TestHostUnmatchedViewsStillWin(t *testing.T) {
	handler := beyondSite(t, tango.Config{ErrorPages: &tango.ErrorPages{}, NotFound: func(ctx *tango.Context) error {
		return ctx.JSON(404, "mine")
	}})
	if got := send(handler, http.MethodGet, "/nowhere/", browserAccept).Body.String(); got != "\"mine\"\n" {
		t.Fatalf("host NotFound lost: %q", got)
	}
}

func TestCSRFFailureGetsPages(t *testing.T) {
	handler := beyondSite(t, tango.Config{ErrorPages: &tango.ErrorPages{}})
	page := send(handler, http.MethodPost, "/items/form/", browserAccept)
	if page.Code != 403 || !isHTML(page) {
		t.Fatalf("browser CSRF failure: %d %q", page.Code, page.Header().Get("Content-Type"))
	}
	body := send(handler, http.MethodPost, "/items/form/", "application/json")
	if body.Code != 403 || body.Body.String() != "{\"error\":\"invalid or missing CSRF token\",\"code\":\"invalid_csrf_token\"}\n" {
		t.Fatalf("JSON CSRF failure: %d %q", body.Code, body.Body.String())
	}
}

func TestRateLimitGetsPagesAndKeepsRetryAfter(t *testing.T) {
	handler := beyondSite(t, tango.Config{ErrorPages: &tango.ErrorPages{}})
	send(handler, http.MethodGet, "/items/limited/", browserAccept)
	page := send(handler, http.MethodGet, "/items/limited/", browserAccept)
	if page.Code != 429 || !isHTML(page) || page.Header().Get("Retry-After") == "" {
		t.Fatalf("browser 429: %d %q Retry-After=%q", page.Code, page.Header().Get("Content-Type"), page.Header().Get("Retry-After"))
	}
	body := send(handler, http.MethodGet, "/items/limited/", "application/json")
	if body.Code != 429 || body.Body.String() != "{\"error\":\"rate limit exceeded\",\"code\":\"rate_limited\"}\n" || body.Header().Get("Retry-After") == "" {
		t.Fatalf("JSON 429: %d %q", body.Code, body.Body.String())
	}
}

// Without ErrorPages, the router's, csrf's and ratelimit's answers are as before.
func TestWithoutErrorPagesNothingChanges(t *testing.T) {
	handler := beyondSite(t, tango.Config{})
	if got := send(handler, http.MethodGet, "/nowhere/", browserAccept); got.Body.String() != "404 page not found\n" {
		t.Fatalf("404 = %q", got.Body.String())
	}
	if got := send(handler, http.MethodPost, "/items/form/", browserAccept); got.Body.String() != "invalid or missing CSRF token\n" {
		t.Fatalf("403 = %q", got.Body.String())
	}
	send(handler, http.MethodGet, "/items/limited/", "")
	if got := send(handler, http.MethodGet, "/items/limited/", browserAccept); got.Body.String() != "{\"error\":\"rate limit exceeded\"}\n" {
		t.Fatalf("429 = %q", got.Body.String())
	}
}

func TestWriteErrorReportsWhetherPagesAreOn(t *testing.T) {
	response := httptest.NewRecorder()
	if tango.WriteError(response, httptest.NewRequest(http.MethodGet, "/", nil), &tango.Error{Status: 418}) {
		t.Fatal("WriteError wrote without ErrorPages")
	}
	if response.Body.Len() != 0 || response.Code != 200 {
		t.Fatal("WriteError wrote something")
	}
}

func TestErrorPagesUnderMiddlewareScopeAll(t *testing.T) {
	handler := beyondSite(t, tango.Config{ErrorPages: &tango.ErrorPages{}, MiddlewareScope: tango.MiddlewareScopeAll})
	if page := send(handler, http.MethodGet, "/nowhere/", browserAccept); page.Code != 404 || !isHTML(page) {
		t.Fatalf("404 under scope all: %d %q", page.Code, page.Header().Get("Content-Type"))
	}
	if page := send(handler, http.MethodPost, "/items/form/", browserAccept); page.Code != 403 || !isHTML(page) {
		t.Fatalf("CSRF under scope all: %d %q", page.Code, page.Header().Get("Content-Type"))
	}
}

func TestMaxBodySizeAndRecovererGetPages(t *testing.T) {
	registry, err := tango.BuildRegistry(tango.Config{
		ErrorPages: &tango.ErrorPages{},
		Middleware: []tango.Middleware{tango.Recoverer(), tango.MaxBodySize(4)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Routes().Include("/items", []tango.Route{
		tango.Path(http.MethodPost, "/echo/", func(ctx *tango.Context) error { return nil }),
		tango.Path(http.MethodGet, "/panic/", func(ctx *tango.Context) error { panic("boom") }),
	}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/items/echo/", strings.NewReader("12345"))
	req.Header.Set("Accept", browserAccept)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || !isHTML(rec) {
		t.Fatalf("early 413: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	if page := send(handler, http.MethodGet, "/items/panic/", browserAccept); page.Code != http.StatusInternalServerError || !isHTML(page) {
		t.Fatalf("panic 500: %d %q %q", page.Code, page.Header().Get("Content-Type"), page.Body.String())
	}
}
