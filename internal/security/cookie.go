package security

import (
	"net/http"
	"time"
)

// SetCookie sends cookie with the attributes every cookie of the admin and
// accounts shares: HttpOnly, SameSite=Lax, and Secure when the client
// connected over HTTPS, directly or through a TLS-terminating proxy (see
// IsHTTPS). The caller sets the rest: name, value, path and lifetime.
//
// Secure is not always on: a fixed Secure=true would silently stop login from
// working over the plain-HTTP localhost most local development (and the
// tutorial) uses, and this framework's documented boundary is "TLS if
// exposed," not "TLS always" — see docs/limitations.md.
func SetCookie(w http.ResponseWriter, r *http.Request, cookie http.Cookie) {
	cookie.HttpOnly = true
	cookie.Secure = IsHTTPS(r)
	cookie.SameSite = http.SameSiteLaxMode
	http.SetCookie(w, &cookie)
}

// ExpireCookie makes the browser drop the cookie SetCookie sent under name
// and path.
func ExpireCookie(w http.ResponseWriter, r *http.Request, name, path string) {
	SetCookie(w, r, http.Cookie{Name: name, Path: path, Expires: time.Unix(0, 0), MaxAge: -1})
}
