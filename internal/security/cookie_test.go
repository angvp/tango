package security

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCookiesKeepTheCallersLifetimeAndShareTheRest(t *testing.T) {
	tests := []struct {
		name string
		send func(w http.ResponseWriter, r *http.Request)
		want string
	}{
		{"no lifetime", func(w http.ResponseWriter, r *http.Request) {
			SetCookie(w, r, http.Cookie{Name: "c", Value: "v", Path: "/a/"})
		}, "c=v; Path=/a/; HttpOnly"},
		{"expires", func(w http.ResponseWriter, r *http.Request) {
			SetCookie(w, r, http.Cookie{Name: "c", Value: "v", Path: "/", Expires: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)})
		}, "c=v; Path=/; Expires=Wed, 02 Jan 2030 03:04:05 GMT; HttpOnly"},
		{"max age", func(w http.ResponseWriter, r *http.Request) {
			SetCookie(w, r, http.Cookie{Name: "c", Value: "v", Path: "/", MaxAge: 300})
		}, "c=v; Path=/; Max-Age=300; HttpOnly"},
		{"expired", func(w http.ResponseWriter, r *http.Request) {
			ExpireCookie(w, r, "c", "/a/")
		}, "c=; Path=/a/; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Max-Age=0; HttpOnly"},
	}
	for _, tt := range tests {
		for proto, secure := range map[string]string{"http": "", "https": "; Secure"} {
			t.Run(tt.name+" over "+proto, func(t *testing.T) {
				r := httptest.NewRequest(http.MethodGet, "/", nil)
				r.Header.Set("X-Forwarded-Proto", proto)
				w := httptest.NewRecorder()
				tt.send(w, r)
				if got, want := w.Header().Get("Set-Cookie"), tt.want+secure+"; SameSite=Lax"; got != want {
					t.Fatalf("Set-Cookie = %q\nwant         %q", got, want)
				}
			})
		}
	}
}
