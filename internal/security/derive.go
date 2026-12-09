package security

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"
)

const (
	deriveContext = "tango/v1/"
	nonceBytes    = 32
)

// DeriveKey derives a 32-byte subkey for one purpose from the app's master
// key: HMAC-SHA-256 of the label under the master. Distinct labels give
// unrelated keys, so a value signed for one purpose never verifies for
// another, and the master itself is never used to sign anything.
func DeriveKey(master []byte, label string) []byte {
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte(deriveContext + label))
	return mac.Sum(nil)
}

// NewSignedToken returns a random nonce followed by its HMAC-SHA-256 under
// key, as "nonce.signature" in unpadded URL-safe base64.
func NewSignedToken(key []byte) (string, error) {
	raw := make([]byte, nonceBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	nonce := base64.RawURLEncoding.EncodeToString(raw)
	return nonce + "." + signNonce(key, nonce), nil
}

// VerifySignedToken reports whether token is a nonce signed under key.
func VerifySignedToken(key []byte, token string) bool {
	nonce, sig, ok := strings.Cut(token, ".")
	if !ok || nonce == "" || sig == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(sig), []byte(signNonce(key, nonce))) == 1
}

func signNonce(key []byte, nonce string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(nonce))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

type keyCtx struct{}

// KeyMiddleware makes key available to KeyFrom for the requests it wraps,
// so a handler signs and verifies without the key travelling through every
// call. An empty key leaves the request untouched.
func KeyMiddleware(key []byte) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if len(key) == 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyCtx{}, key)))
		})
	}
}

// KeyFrom returns the key KeyMiddleware stored for r, or nil.
func KeyFrom(r *http.Request) []byte {
	key, _ := r.Context().Value(keyCtx{}).([]byte)
	return key
}
