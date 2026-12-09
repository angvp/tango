package csrf_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/csrf"
)

const masterKey = tango.Secret("a-master-key-of-at-least-thirty-two-bytes")

func TestWithMasterKeySignsTheCookie(t *testing.T) {
	h := app(csrf.WithMasterKey(masterKey))
	w, token := get(t, h)
	cookie := cookieOf(w)
	if cookie == nil || !strings.Contains(cookie.Value, ".") {
		t.Fatalf("cookie = %+v, want a signed value", cookie)
	}
	if got := post(h, cookie, url.Values{"csrf_token": {token}}, "").Code; got != http.StatusNoContent {
		t.Fatalf("post with the signed cookie = %d, want 204", got)
	}
}

func TestWithMasterKeyRefusesAPlantedUnsignedCookie(t *testing.T) {
	h := app(csrf.WithMasterKey(masterKey))
	planted := &http.Cookie{Name: "tango_csrf", Value: "attacker-chosen"}
	if got := post(h, planted, url.Values{"csrf_token": {"attacker-chosen"}}, "").Code; got != http.StatusForbidden {
		t.Fatalf("planted cookie = %d, want 403", got)
	}
}

func TestWithMasterKeyDerivesItsKeyAndNeverUsesTheMasterDirectly(t *testing.T) {
	signedWithMaster := app(csrf.WithSecret([]byte(masterKey)))
	w, token := get(t, signedWithMaster)
	h := app(csrf.WithMasterKey(masterKey))
	if got := post(h, cookieOf(w), url.Values{"csrf_token": {token}}, "").Code; got != http.StatusForbidden {
		t.Fatalf("a cookie signed with the raw master verified = %d, want 403", got)
	}
}

func TestWithMasterKeyIgnoresAnotherMaster(t *testing.T) {
	w, token := get(t, app(csrf.WithMasterKey(tango.Secret("another-master-key-of-thirty-two-bytes!"))))
	if got := post(app(csrf.WithMasterKey(masterKey)), cookieOf(w), url.Values{"csrf_token": {token}}, "").Code; got != http.StatusForbidden {
		t.Fatalf("a cookie from another master = %d, want 403", got)
	}
}

func TestWithMasterKeyEmptyLeavesTheTokenUnsigned(t *testing.T) {
	w, _ := get(t, app(csrf.WithMasterKey("")))
	if cookie := cookieOf(w); cookie == nil || strings.Contains(cookie.Value, ".") {
		t.Fatalf("cookie = %+v, want an unsigned value when no key is configured", cookie)
	}
}

func TestCheckerAcceptsTheSameMasterKeyOption(t *testing.T) {
	h := app(csrf.WithMasterKey(masterKey))
	w, token := get(t, h)
	r, _ := http.NewRequest(http.MethodPost, "/form", nil)
	r.AddCookie(cookieOf(w))
	if !csrf.Checker(r, csrf.WithMasterKey(masterKey))(token) {
		t.Fatal("Checker refused a valid token under the same master key")
	}
	if csrf.Checker(r)(token) != true {
		// Without the option a signed cookie is trusted as a plain value; the
		// option is what makes Checker reject a planted one.
		t.Fatal("unexpected: Checker without options should read the cookie as a plain value")
	}
	planted, _ := http.NewRequest(http.MethodPost, "/form", nil)
	planted.AddCookie(&http.Cookie{Name: "tango_csrf", Value: "planted"})
	if csrf.Checker(planted, csrf.WithMasterKey(masterKey))("planted") {
		t.Fatal("Checker accepted a planted unsigned cookie under a master key")
	}
}

func TestTheLaterOfWithSecretAndWithMasterKeyWins(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	// WithSecret after WithMasterKey: tokens verify under the raw secret.
	w, token := get(t, app(csrf.WithMasterKey(masterKey), csrf.WithSecret(secret)))
	if got := post(app(csrf.WithSecret(secret)), cookieOf(w), url.Values{"csrf_token": {token}}, "").Code; got != http.StatusNoContent {
		t.Fatalf("WithSecret given last did not win: %d", got)
	}
	// An empty master key leaves an earlier WithSecret in force.
	w, token = get(t, app(csrf.WithSecret(secret), csrf.WithMasterKey("")))
	if got := post(app(csrf.WithSecret(secret)), cookieOf(w), url.Values{"csrf_token": {token}}, "").Code; got != http.StatusNoContent {
		t.Fatalf("an empty master key undid WithSecret: %d", got)
	}
}
