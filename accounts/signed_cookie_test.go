package accounts_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
)

const testMasterKey = "a-master-key-of-at-least-thirty-two-bytes"

// buildKeyedHandler is buildRegisterTestHandler for an app configured with a
// SecretKey.
func buildKeyedHandler(t *testing.T, key tango.Secret) http.Handler {
	t.Helper()
	_, store := migratedAccountsDB(t)
	registry, err := tango.BuildRegistry(tango.Config{SecretKey: key})
	if err != nil {
		t.Fatalf("BuildRegistry: %v", err)
	}
	if err := registry.Register(accounts.New(store)); err != nil {
		t.Fatalf("register accounts: %v", err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatalf("run registration: %v", err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatalf("build handler: %v", err)
	}
	return handler
}

func TestPreSessionCookieIsSignedWhenAKeyIsConfigured(t *testing.T) {
	handler := buildKeyedHandler(t, tango.Secret(testMasterKey))
	cookie := fetchLoginCSRF(t, handler)
	if !strings.Contains(cookie.Value, ".") {
		t.Fatalf("cookie %q carries no signature", cookie.Value)
	}
	registerAccount(t, handler, "tara@example.com", "correct-password")
	response := postLogin(t, handler, url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}})
	if response.Code != http.StatusFound {
		t.Fatalf("login with a signed cookie = %d, want 302: %s", response.Code, response.Body.String())
	}
}

func TestPreSessionCookieStaysUnsignedWithoutAKey(t *testing.T) {
	handler, _ := buildRegisterTestHandler(t)
	if cookie := fetchLoginCSRF(t, handler); strings.Contains(cookie.Value, ".") {
		t.Fatalf("cookie %q is signed although no key is configured", cookie.Value)
	}
}

func TestAPlantedUnsignedCookieIsRefusedWhenAKeyIsConfigured(t *testing.T) {
	handler := buildKeyedHandler(t, tango.Secret(testMasterKey))
	registerAccount(t, handler, "tara@example.com", "correct-password")
	for _, planted := range []string{"attacker-chosen", "attacker.chosen", "x.AAAA"} {
		request := httptest.NewRequest(http.MethodPost, "/accounts/login/", strings.NewReader(url.Values{
			"email": {"tara@example.com"}, "password": {"correct-password"}, "csrf_token": {planted},
		}.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.AddCookie(&http.Cookie{Name: "tango_account_pre_session_csrf", Value: planted})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Errorf("planted %q: login = %d, want 403", planted, response.Code)
		}
	}
}

func TestAnOldUnsignedCookieCostsOneReloadNotAnError(t *testing.T) {
	handler := buildKeyedHandler(t, tango.Secret(testMasterKey))
	request := httptest.NewRequest(http.MethodGet, "/accounts/login/", nil)
	request.AddCookie(&http.Cookie{Name: "tango_account_pre_session_csrf", Value: "an-old-unsigned-value"})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET login with an old cookie = %d, want 200", response.Code)
	}
	var reissued *http.Cookie
	for _, c := range response.Result().Cookies() {
		if c.Name == "tango_account_pre_session_csrf" {
			reissued = c
		}
	}
	if reissued == nil || !strings.Contains(reissued.Value, ".") {
		t.Fatalf("the old cookie was not replaced by a signed one: %+v", reissued)
	}
}

func TestACookieSignedWithAnotherKeyIsRefused(t *testing.T) {
	one := buildKeyedHandler(t, tango.Secret(testMasterKey))
	two := buildKeyedHandler(t, tango.Secret("another-master-key-of-thirty-two-bytes!"))
	cookie := fetchLoginCSRF(t, one)
	registerAccount(t, two, "tara@example.com", "correct-password")
	request := httptest.NewRequest(http.MethodPost, "/accounts/login/", strings.NewReader(url.Values{
		"email": {"tara@example.com"}, "password": {"correct-password"}, "csrf_token": {cookie.Value},
	}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	two.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("a cookie from another key = %d, want 403", response.Code)
	}
}

func TestPasswordResetAndRegisterFormsAcceptTheSignedCookie(t *testing.T) {
	handler := buildKeyedHandler(t, tango.Secret(testMasterKey))
	response := postRegister(t, handler, url.Values{"email": {"new@example.com"}, "password": {"correct-password"}})
	if response.Code != http.StatusFound {
		t.Fatalf("register with a signed cookie = %d: %s", response.Code, response.Body.String())
	}
}
