package admin_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

const adminMasterKey = "a-master-key-of-at-least-thirty-two-bytes"

func buildKeyedAdminHandler(t *testing.T, key tango.Secret) http.Handler {
	t.Helper()
	registry, err := tango.BuildRegistry(tango.Config{SecretKey: key})
	if err != nil {
		t.Fatalf("BuildRegistry: %v", err)
	}
	sqlDB, store := migratedAdminDB(t, registry)
	_ = sqlDB
	if err := admin.CreateAccount(t.Context(), store, "admin", "secret"); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if err := registry.Register(admin.New(store)); err != nil {
		t.Fatalf("register admin: %v", err)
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

func loginWithCookie(handler http.Handler, value string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/admin/login/", strings.NewReader(url.Values{
		"username": {"admin"}, "password": {"secret"}, "csrf_token": {value},
	}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(&http.Cookie{Name: "tango_admin_login_csrf", Value: value})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestAdminLoginCookieIsSignedWhenAKeyIsConfigured(t *testing.T) {
	handler := buildKeyedAdminHandler(t, tango.Secret(adminMasterKey))
	cookie := fetchLoginCSRF(t, handler)
	if !strings.Contains(cookie.Value, ".") {
		t.Fatalf("cookie %q carries no signature", cookie.Value)
	}
	if got := loginWithCookie(handler, cookie.Value).Code; got != http.StatusFound {
		t.Fatalf("login with the signed cookie = %d, want 302", got)
	}
}

func TestAdminLoginCookieStaysUnsignedWithoutAKey(t *testing.T) {
	handler := buildAdminHandler(t)
	if cookie := fetchLoginCSRF(t, handler); strings.Contains(cookie.Value, ".") {
		t.Fatalf("cookie %q is signed although no key is configured", cookie.Value)
	}
}

func TestAdminRefusesAPlantedUnsignedLoginCookieWhenAKeyIsConfigured(t *testing.T) {
	handler := buildKeyedAdminHandler(t, tango.Secret(adminMasterKey))
	for _, planted := range []string{"attacker-chosen", "attacker.chosen"} {
		if got := loginWithCookie(handler, planted).Code; got != http.StatusForbidden {
			t.Errorf("planted %q: login = %d, want 403", planted, got)
		}
	}
}

func TestAdminReplacesAnOldUnsignedLoginCookie(t *testing.T) {
	handler := buildKeyedAdminHandler(t, tango.Secret(adminMasterKey))
	request := httptest.NewRequest(http.MethodGet, "/admin/login/", nil)
	request.AddCookie(&http.Cookie{Name: "tango_admin_login_csrf", Value: "an-old-unsigned-value"})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET login = %d, want 200", response.Code)
	}
	for _, c := range response.Result().Cookies() {
		if c.Name == "tango_admin_login_csrf" && strings.Contains(c.Value, ".") {
			return
		}
	}
	t.Fatal("the old cookie was not replaced by a signed one")
}

func TestAdminLoginCookieFromAnotherKeyIsRefused(t *testing.T) {
	one := buildKeyedAdminHandler(t, tango.Secret(adminMasterKey))
	two := buildKeyedAdminHandler(t, tango.Secret("another-master-key-of-thirty-two-bytes!"))
	cookie := fetchLoginCSRF(t, one)
	if got := loginWithCookie(two, cookie.Value).Code; got != http.StatusForbidden {
		t.Fatalf("a cookie from another key = %d, want 403", got)
	}
}
