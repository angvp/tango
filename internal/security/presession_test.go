package security_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/angvp/tango/internal/security"
)

// keyedRequest is r as a handler sees it in an app whose derived key is key.
func keyedRequest(key []byte, r *http.Request) *http.Request {
	security.KeyMiddleware(key)(http.HandlerFunc(func(_ http.ResponseWriter, seen *http.Request) { r = seen })).
		ServeHTTP(httptest.NewRecorder(), r)
	return r
}

func TestPreSessionCSRFRoundTrip(t *testing.T) {
	for name, key := range map[string][]byte{"signed": security.DeriveKey(master, "login"), "unsigned": nil} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			token, err := security.EnsurePreSessionCSRF(w, keyedRequest(key, httptest.NewRequest(http.MethodGet, "/login/", nil)), "form_csrf", "/login/")
			if err != nil {
				t.Fatal(err)
			}
			if got, want := w.Header().Get("Set-Cookie"), "form_csrf="+token+"; Path=/login/; HttpOnly; SameSite=Lax"; got != want {
				t.Fatalf("Set-Cookie = %q, want %q", got, want)
			}

			again := httptest.NewRequest(http.MethodGet, "/login/", nil)
			again.AddCookie(&http.Cookie{Name: "form_csrf", Value: token})
			w = httptest.NewRecorder()
			if kept, err := security.EnsurePreSessionCSRF(w, keyedRequest(key, again), "form_csrf", "/login/"); err != nil || kept != token || w.Header().Get("Set-Cookie") != "" {
				t.Fatalf("second visit = %q, %v, Set-Cookie %q; want the same token and no cookie", kept, err, w.Header().Get("Set-Cookie"))
			}

			for submitted, want := range map[string]bool{token: true, "other": false, "": false} {
				r := httptest.NewRequest(http.MethodPost, "/login/", strings.NewReader("token="+submitted))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.AddCookie(&http.Cookie{Name: "form_csrf", Value: token})
				if got := security.VerifyPreSessionCSRF(keyedRequest(key, r), "form_csrf", "token"); got != want {
					t.Errorf("submitted %q: verified = %v, want %v", submitted, got, want)
				}
			}
		})
	}
}

func TestPreSessionCSRFReplacesAndRefusesAnInvalidCookie(t *testing.T) {
	key := security.DeriveKey(master, "login")
	r := httptest.NewRequest(http.MethodPost, "/login/", strings.NewReader("token=planted"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "form_csrf", Value: "planted"})
	r = keyedRequest(key, r)
	if security.VerifyPreSessionCSRF(r, "form_csrf", "token") {
		t.Error("a planted unsigned cookie was accepted")
	}
	token, err := security.EnsurePreSessionCSRF(httptest.NewRecorder(), r, "form_csrf", "/login/")
	if err != nil || !security.VerifySignedToken(key, token) {
		t.Errorf("replacement = %q, %v; want a signed token", token, err)
	}
}

// A request with no cookie is refused before its body is read.
func TestVerifyPreSessionCSRFWithoutACookieLeavesTheBody(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/login/", strings.NewReader("token=value"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if security.VerifyPreSessionCSRF(r, "form_csrf", "token") {
		t.Fatal("a request without the cookie was accepted")
	}
	if body, _ := io.ReadAll(r.Body); string(body) != "token=value" {
		t.Fatalf("body left = %q, want it unread", body)
	}
}
