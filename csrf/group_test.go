package csrf_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/csrf"
)

// groupHandler mounts a group under one csrf.Protect: a cookie-and-form
// route and a bearer-token API route, the second exempted by its path.
func groupHandler(t *testing.T) http.Handler {
	t.Helper()
	view := func(ctx *tango.Context) error { return ctx.JSON(http.StatusOK, map[string]string{"ok": "yes"}) }
	bearer := func(r *http.Request) bool {
		return strings.HasPrefix(r.URL.Path, "/api/") && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	registry := tango.NewRegistry()
	app := tango.NewApp("group", func(registry *tango.Registry) error {
		return registry.Routes().Include("/", tango.URLs{
			tango.Path(http.MethodPost, "/settings/", view),
			tango.Path(http.MethodPost, "/api/items/", view),
		}, tango.WithMiddleware(csrf.Protect(csrf.Exempt(bearer))))
	})
	if err := registry.Register(app); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatalf("run registration: %v", err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatalf("build handler: %v", err)
	}
	return handler
}

func groupPost(h http.Handler, path string, header map[string]string) int {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(url.Values{}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestAGroupRefusesAFormPostWithoutATokenButNotABearerRoute(t *testing.T) {
	h := groupHandler(t)
	if got := groupPost(h, "/settings/", nil); got != http.StatusForbidden {
		t.Errorf("form route without a token = %d, want 403", got)
	}
	if got := groupPost(h, "/api/items/", map[string]string{"Authorization": "Bearer abc"}); got != http.StatusOK {
		t.Errorf("bearer route = %d, want 200", got)
	}
	// The exemption is the pair, not the path: an /api/ post with no bearer
	// header carries a browser's cookies and stays protected.
	if got := groupPost(h, "/api/items/", nil); got != http.StatusForbidden {
		t.Errorf("api route without a bearer header = %d, want 403", got)
	}
}
