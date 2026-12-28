package security

import (
	"crypto/subtle"
	"net/http"
)

// EnsurePreSessionCSRF returns the token for a form shown before any session
// exists, such as a login form, to be rendered as its hidden CSRF field. The
// check is a double submit: the token is also the value of the named cookie.
// A valid cookie the request already carries is kept, so reloading the page
// does not break a form open in another tab; a missing or invalid one is
// replaced.
func EnsurePreSessionCSRF(w http.ResponseWriter, r *http.Request, cookieName, path string) (string, error) {
	key := KeyFrom(r)
	if cookie, err := r.Cookie(cookieName); err == nil && cookie.Value != "" && (len(key) == 0 || VerifySignedToken(key, cookie.Value)) {
		return cookie.Value, nil
	}
	token, err := newPreSessionToken(key)
	if err != nil {
		return "", err
	}
	SetCookie(w, r, http.Cookie{Name: cookieName, Value: token, Path: path})
	return token, nil
}

// VerifyPreSessionCSRF reports whether the form value named field matches the
// cookie EnsurePreSessionCSRF set when the form was rendered.
func VerifyPreSessionCSRF(r *http.Request, cookieName, field string) bool {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	if key := KeyFrom(r); len(key) > 0 && !VerifySignedToken(key, cookie.Value) {
		return false
	}
	submitted := r.PostFormValue(field)
	return submitted != "" && subtle.ConstantTimeCompare([]byte(submitted), []byte(cookie.Value)) == 1
}

// newPreSessionToken is a fresh token: signed under key when the app has a
// SecretKey, a plain random value otherwise.
func newPreSessionToken(key []byte) (string, error) {
	if len(key) > 0 {
		return NewSignedToken(key)
	}
	return RandomToken()
}
