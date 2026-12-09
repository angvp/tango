package security_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/angvp/tango/internal/security"
)

var master = []byte("a-master-key-of-at-least-thirty-two-bytes")

func TestDeriveKeyIsStableAndDistinctPerLabel(t *testing.T) {
	a := security.DeriveKey(master, "csrf")
	if !bytes.Equal(a, security.DeriveKey(master, "csrf")) {
		t.Fatal("the same master and label gave two keys")
	}
	seen := map[string]string{string(a): "csrf"}
	for _, label := range []string{"accounts-pre-session", "admin-login"} {
		k := security.DeriveKey(master, label)
		if prior, dup := seen[string(k)]; dup {
			t.Fatalf("%q and %q derived the same key", label, prior)
		}
		seen[string(k)] = label
	}
	if bytes.Equal(a, master) || len(a) != 32 {
		t.Fatalf("derived key must be 32 bytes and not the master itself, got %d", len(a))
	}
	if bytes.Equal(a, security.DeriveKey([]byte("another-master-key-of-thirty-two-bytes!"), "csrf")) {
		t.Fatal("two masters derived the same key")
	}
}

func TestSignedTokenVerifiesOnlyWithItsOwnKey(t *testing.T) {
	login := security.DeriveKey(master, "admin-login")
	token, err := security.NewSignedToken(login)
	if err != nil {
		t.Fatalf("NewSignedToken: %v", err)
	}
	if !security.VerifySignedToken(login, token) {
		t.Fatal("a fresh token did not verify")
	}
	if security.VerifySignedToken(security.DeriveKey(master, "accounts-pre-session"), token) {
		t.Fatal("a token signed for one label verified for another")
	}
	for name, bad := range map[string]string{
		"unsigned":  strings.SplitN(token, ".", 2)[0],
		"empty":     "",
		"no nonce":  "." + strings.SplitN(token, ".", 2)[1],
		"tampered":  "x" + token,
		"bad sig":   strings.SplitN(token, ".", 2)[0] + ".AAAA",
		"empty sig": strings.SplitN(token, ".", 2)[0] + ".",
	} {
		if security.VerifySignedToken(login, bad) {
			t.Errorf("%s token verified", name)
		}
	}
	other, _ := security.NewSignedToken(login)
	if other == token {
		t.Fatal("two tokens were equal")
	}
}
