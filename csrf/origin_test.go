package csrf_test

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango/csrf"
)

type originCase struct {
	name    string
	headers map[string]string
	tls     bool
	want    int
}

// postWithOrigin posts with a valid token and the given browser headers, the
// way a form submission would arrive.
func postWithOrigin(t *testing.T, h http.Handler, headers map[string]string, useTLS bool) *httptest.ResponseRecorder {
	t.Helper()
	w, token := get(t, h)
	r := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader(url.Values{"csrf_token": {token}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(cookieOf(w))
	if useTLS {
		r.TLS = &tls.ConnectionState{}
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	out := httptest.NewRecorder()
	h.ServeHTTP(out, r)
	return out
}

func TestOriginCheck(t *testing.T) {
	cases := []originCase{
		{"same-origin fetch metadata passes", map[string]string{"Sec-Fetch-Site": "same-origin"}, false, http.StatusNoContent},
		{"cross-site fetch metadata is refused", map[string]string{"Sec-Fetch-Site": "cross-site"}, false, http.StatusForbidden},
		{"same-site fetch metadata is refused", map[string]string{"Sec-Fetch-Site": "same-site"}, false, http.StatusForbidden},
		{"a user-initiated request passes", map[string]string{"Sec-Fetch-Site": "none"}, false, http.StatusNoContent},
		{"an Origin that is the request's own passes", map[string]string{"Origin": "http://example.com"}, false, http.StatusNoContent},
		{"an Origin with the wrong scheme is refused", map[string]string{"Origin": "https://example.com"}, false, http.StatusForbidden},
		{"an https Origin passes over TLS", map[string]string{"Origin": "https://example.com"}, true, http.StatusNoContent},
		{"a foreign Origin is refused", map[string]string{"Origin": "http://evil.example"}, false, http.StatusForbidden},
		{"a sibling subdomain Origin is refused", map[string]string{"Origin": "http://app.example.com"}, false, http.StatusForbidden},
		{"Origin null is refused", map[string]string{"Origin": "null"}, false, http.StatusForbidden},
		{"Origin null is vouched for by same-origin", map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"}, false, http.StatusNoContent},
		{"neither header passes, a non-browser client", nil, false, http.StatusNoContent},
		{"a cross-site request with the site's own Origin is refused by its fetch metadata", map[string]string{"Origin": "http://evil.example", "Sec-Fetch-Site": "cross-site"}, false, http.StatusForbidden},
	}
	h := app(csrf.WithOriginCheck())
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := postWithOrigin(t, h, c.headers, c.tls).Code; got != c.want {
				t.Fatalf("status = %d, want %d", got, c.want)
			}
		})
	}
}

func TestOriginCheckTrustedOrigins(t *testing.T) {
	h := app(csrf.WithOriginCheck("https://app.example.com", "http://localhost:3000"))
	cases := []originCase{
		{"a trusted origin passes", map[string]string{"Origin": "https://app.example.com"}, false, http.StatusNoContent},
		{"a trusted origin passes even when fetch metadata says cross-site", map[string]string{"Origin": "https://app.example.com", "Sec-Fetch-Site": "cross-site"}, false, http.StatusNoContent},
		{"a trusted origin passes when fetch metadata says same-site", map[string]string{"Origin": "https://app.example.com", "Sec-Fetch-Site": "same-site"}, false, http.StatusNoContent},
		{"a trusted origin with a port", map[string]string{"Origin": "http://localhost:3000"}, false, http.StatusNoContent},
		{"the same host on another port is refused", map[string]string{"Origin": "http://localhost:3001"}, false, http.StatusForbidden},
		{"the same host on another scheme is refused", map[string]string{"Origin": "http://app.example.com"}, false, http.StatusForbidden},
		{"the case of an Origin does not matter", map[string]string{"Origin": "HTTPS://APP.example.com"}, false, http.StatusNoContent},
		{"an untrusted origin is still refused", map[string]string{"Origin": "https://evil.example"}, false, http.StatusForbidden},
		{"the site's own origin still passes", map[string]string{"Origin": "http://example.com"}, false, http.StatusNoContent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := postWithOrigin(t, h, c.headers, c.tls).Code; got != c.want {
				t.Fatalf("status = %d, want %d", got, c.want)
			}
		})
	}
}

func TestOriginCheckIsOffByDefault(t *testing.T) {
	h := app()
	if got := postWithOrigin(t, h, map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "http://evil.example"}, false).Code; got != http.StatusNoContent {
		t.Fatalf("without WithOriginCheck a valid token must still pass, got %d", got)
	}
}

func TestOriginCheckDoesNotReplaceTheToken(t *testing.T) {
	h := app(csrf.WithOriginCheck())
	r := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader("x=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("a same-origin post without a token = %d, want 403", w.Code)
	}
}

func TestOriginCheckIgnoresSafeMethods(t *testing.T) {
	h := app(csrf.WithOriginCheck())
	r := httptest.NewRequest(http.MethodGet, "/form", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Origin", "http://evil.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET = %d, want 200: navigation from another site must work", w.Code)
	}
}

func TestOriginCheckSkipsExemptRequests(t *testing.T) {
	h := app(csrf.WithOriginCheck(), csrf.Exempt(func(r *http.Request) bool { return true }))
	r := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader(""))
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("an exempt webhook = %d, want 204", w.Code)
	}
}

func TestOriginRefusalHasItsOwnMessageAndCustomFailureStillRuns(t *testing.T) {
	h := app(csrf.WithOriginCheck())
	w := postWithOrigin(t, h, map[string]string{"Sec-Fetch-Site": "cross-site"}, false)
	if !strings.Contains(w.Body.String(), "cross-origin") {
		t.Fatalf("body = %q, want it to say the request was cross-origin", w.Body.String())
	}

	called := false
	custom := app(csrf.WithOriginCheck(), csrf.OnFailure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusTeapot)
	})))
	if got := postWithOrigin(t, custom, map[string]string{"Sec-Fetch-Site": "cross-site"}, false).Code; got != http.StatusTeapot || !called {
		t.Fatalf("custom OnFailure: status %d, called %v", got, called)
	}
}

func TestWithOriginCheckPanicsOnAMalformedTrustedOrigin(t *testing.T) {
	for _, bad := range []string{"*", "example.com", "https://", "https://example.com/path", "ftp://example.com", "https://user@example.com", ""} {
		t.Run(bad, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("WithOriginCheck(%q) did not panic", bad)
				}
			}()
			csrf.Protect(csrf.WithOriginCheck(bad))
		})
	}
}
