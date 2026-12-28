package csrf_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/csrf"
)

func app(opts ...csrf.Option) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/form", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(csrf.Token(r.Context())))
	})
	return csrf.Protect(opts...)(mux)
}

func get(t *testing.T, h http.Handler, cookies ...*http.Cookie) (*httptest.ResponseRecorder, string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/form", nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w, w.Body.String()
}

func cookieOf(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == "tango_csrf" {
			return c
		}
	}
	return nil
}

func post(h http.Handler, cookie *http.Cookie, form url.Values, header string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if header != "" {
		r.Header.Set(csrf.HeaderName, header)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGetIssuesCookieAndTokenForTheTemplate(t *testing.T) {
	w, token := get(t, app())
	c := cookieOf(w)
	if c == nil || token == "" || c.Value != token {
		t.Fatalf("cookie = %+v, token = %q; want a cookie whose value is the token", c, token)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge <= 0 || c.Secure {
		t.Errorf("cookie attributes = %+v", c)
	}
}

func TestCookieIsSecureOverTLS(t *testing.T) {
	w := httptest.NewRecorder()
	app().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://example.com/form", nil))
	if c := cookieOf(w); c == nil || !c.Secure {
		t.Errorf("cookie over TLS = %+v, want Secure", c)
	}
}

func TestExistingCookieIsReusedNotReissued(t *testing.T) {
	w, token := get(t, app())
	w2, again := get(t, app(), cookieOf(w))
	if again != token || cookieOf(w2) != nil {
		t.Fatalf("second GET token = %q, reissued = %v", again, cookieOf(w2) != nil)
	}
}

func TestPostWithMatchingFieldOrHeaderPasses(t *testing.T) {
	w, token := get(t, app())
	c := cookieOf(w)
	if got := post(app(), c, url.Values{csrf.FieldName: {token}}, "").Code; got != http.StatusNoContent {
		t.Errorf("field: status = %d", got)
	}
	if got := post(app(), c, nil, token).Code; got != http.StatusNoContent {
		t.Errorf("header: status = %d", got)
	}
}

func TestPostIsRefused(t *testing.T) {
	w, token := get(t, app())
	c := cookieOf(w)
	other := &http.Cookie{Name: "tango_csrf", Value: "different"}
	cases := map[string]*httptest.ResponseRecorder{
		"no cookie":    post(app(), nil, url.Values{csrf.FieldName: {token}}, ""),
		"no token":     post(app(), c, nil, ""),
		"empty token":  post(app(), c, url.Values{csrf.FieldName: {""}}, ""),
		"wrong token":  post(app(), c, url.Values{csrf.FieldName: {"nope"}}, ""),
		"other cookie": post(app(), other, url.Values{csrf.FieldName: {token}}, ""),
		"empty cookie": post(app(), &http.Cookie{Name: "tango_csrf"}, url.Values{csrf.FieldName: {""}}, ""),
	}
	for name, got := range cases {
		if got.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, got.Code)
		}
	}
}

func TestSecretRejectsAnInjectedCookie(t *testing.T) {
	h := app(csrf.WithSecret([]byte("0123456789abcdef0123456789abcdef")))
	w, token := get(t, h)
	c := cookieOf(w)
	if got := post(h, c, url.Values{csrf.FieldName: {token}}, "").Code; got != http.StatusNoContent {
		t.Fatalf("signed token status = %d", got)
	}
	forged := &http.Cookie{Name: "tango_csrf", Value: "attacker-chosen"}
	if got := post(h, forged, url.Values{csrf.FieldName: {"attacker-chosen"}}, "").Code; got != http.StatusForbidden {
		t.Errorf("injected cookie status = %d, want 403", got)
	}
	w2, token2 := get(t, h, forged)
	if token2 == "attacker-chosen" || cookieOf(w2) == nil {
		t.Errorf("an unsigned cookie must be replaced, got token %q", token2)
	}
}

func TestSafeMethodsAndExemptPathsSkipTheCheck(t *testing.T) {
	h := app(csrf.Exempt(func(r *http.Request) bool { return r.URL.Path == "/form" && r.Header.Get("X-Webhook") != "" }))
	r := httptest.NewRequest(http.MethodPost, "/form", nil)
	r.Header.Set("X-Webhook", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("exempt POST status = %d", w.Code)
	}
	for _, m := range []string{http.MethodHead, http.MethodOptions, http.MethodTrace} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(m, "/form", nil))
		if w.Code == http.StatusForbidden {
			t.Errorf("%s was refused", m)
		}
	}
	for _, m := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete, "get"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(m, "/form", nil))
		if w.Code != http.StatusForbidden {
			t.Errorf("%s without a token = %d, want 403", m, w.Code)
		}
	}
}

func TestCheckerMatchesTheCookieForMultipartForms(t *testing.T) {
	w, token := get(t, app())
	r := httptest.NewRequest(http.MethodPost, "/form", nil)
	r.AddCookie(cookieOf(w))
	check := csrf.Checker(r)
	if !check(token) || check("") || check("x") {
		t.Error("Checker did not accept exactly the cookie's token")
	}
}

func TestCustomFailureHandler(t *testing.T) {
	h := app(csrf.OnFailure(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })))
	if got := post(h, nil, nil, "").Code; got != http.StatusTeapot {
		t.Errorf("status = %d", got)
	}
}

func TestCookieOptionsSetNamePathAndLifetime(t *testing.T) {
	h := app(csrf.WithCookieName("form_token"), csrf.WithPath("/forms"), csrf.WithMaxAge(30*time.Minute))
	w, token := get(t, h)
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "form_token" {
			cookie = c
		}
	}
	if cookie == nil || cookie.Path != "/forms" || cookie.MaxAge != 1800 {
		t.Fatalf("cookies = %v, want form_token on /forms for 1800 seconds", w.Result().Cookies())
	}
	if got := post(h, cookie, url.Values{csrf.FieldName: {token}}, ""); got.Code != http.StatusNoContent {
		t.Errorf("post with the renamed cookie = %d, want 204", got.Code)
	}
	if got := post(h, &http.Cookie{Name: "tango_csrf", Value: cookie.Value}, url.Values{csrf.FieldName: {token}}, ""); got.Code == http.StatusNoContent {
		t.Error("the default cookie name was still accepted")
	}
}
