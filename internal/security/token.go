package security

import (
	"crypto/rand"
	"encoding/base64"
)

// tokenBytes is how many random bytes a token carries.
const tokenBytes = 32

// RandomToken returns 32 random bytes in unpadded URL-safe base64, safe in a
// cookie, a form field or a link.
func RandomToken() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
