package security

import (
	"encoding/base64"
	"testing"
)

func TestRandomTokenIs32FreshBytes(t *testing.T) {
	first, err := RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	second, err := RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(first); err != nil || len(raw) != 32 {
		t.Fatalf("token holds %d bytes, %v; want 32 in unpadded URL-safe base64", len(raw), err)
	}
	if first == second {
		t.Fatal("two tokens are equal")
	}
}
