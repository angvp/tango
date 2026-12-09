package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

// doRequestWith is doRequest with extra headers, the way a browser's own
// provenance headers arrive.
func doRequestWith(t *testing.T, handler http.Handler, method, path string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	submitted := url.Values{"csrf_token": {testSessionCSRFToken}}
	for k, v := range form {
		submitted[k] = v
	}
	request := httptest.NewRequest(method, path, strings.NewReader(submitted.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(&http.Cookie{Name: "tango_admin_session", Value: testSessionToken})
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

var newProductForm = url.Values{"Name": {"Gadget"}, "Price": {"4.50"}}

func TestAdminOriginCheckRefusesACrossSitePostEvenWithAValidToken(t *testing.T) {
	handler, sqlDB := buildProductAdminWithOptions(t, admin.Options{ListDisplay: []string{"Name"}}, admin.WithOriginCheck("https://tools.example.com"))
	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"cross-site is refused", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"same-site is refused", map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"a foreign Origin is refused", map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		{"same-origin passes", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusFound},
		{"the site's own Origin passes", map[string]string{"Origin": "http://example.com"}, http.StatusFound},
		{"a trusted origin passes", map[string]string{"Origin": "https://tools.example.com", "Sec-Fetch-Site": "same-site"}, http.StatusFound},
		{"no browser headers pass", nil, http.StatusFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := countProducts(t, sqlDB)
			response := doRequestWith(t, handler, http.MethodPost, crudBasePath+"new/", newProductForm, c.headers)
			if response.Code != c.want {
				t.Fatalf("create = %d, want %d: %s", response.Code, c.want, response.Body.String())
			}
			created := countProducts(t, sqlDB) - before
			if (c.want == http.StatusForbidden) != (created == 0) {
				t.Fatalf("rows created = %d for status %d", created, response.Code)
			}
		})
	}
}

func TestAdminOriginCheckCoversLoginLogoutAndPreferences(t *testing.T) {
	handler, _ := buildProductAdminWithOptions(t, admin.Options{ListDisplay: []string{"Name"}}, admin.WithOriginCheck())
	cross := map[string]string{"Sec-Fetch-Site": "cross-site"}
	for _, path := range []string{"/admin/logout/", "/admin/theme/", "/admin/messages/dismiss/", "/admin/login/"} {
		response := doRequestWith(t, handler, http.MethodPost, path, url.Values{"username": {"admin"}, "password": {"secret"}}, cross)
		if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "cross-origin") {
			t.Errorf("POST %s cross-site = %d %q, want the origin refusal", path, response.Code, response.Body.String())
		}
	}
	// A link from another site to the admin must still load.
	request := httptest.NewRequest(http.MethodGet, "/admin/login/", nil)
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET login from another site = %d, want 200", response.Code)
	}
}

func TestAdminOriginCheckCoversDeleteAndBulkDelete(t *testing.T) {
	handler, sqlDB := buildProductAdminWithOptions(t, admin.Options{ListDisplay: []string{"Name"}, BulkDelete: true}, admin.WithOriginCheck())
	id := seedProduct(t, sqlDB, "Keep me", 1)
	cross := map[string]string{"Sec-Fetch-Site": "cross-site"}
	for _, path := range []string{crudBasePath + fmt.Sprint(id) + "/delete/", crudBasePath + "delete-selected/"} {
		if got := doRequestWith(t, handler, http.MethodPost, path, url.Values{"keys": {fmt.Sprint(id)}}, cross).Code; got != http.StatusForbidden {
			t.Errorf("POST %s cross-site = %d, want 403", path, got)
		}
	}
	if countProducts(t, sqlDB) != 1 {
		t.Fatal("a refused cross-site post deleted a row")
	}
}

func TestAdminWithoutTheOptionIgnoresOriginHeaders(t *testing.T) {
	handler, _ := buildProductAdmin(t)
	response := doRequestWith(t, handler, http.MethodPost, crudBasePath+"new/", newProductForm, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if response.Code != http.StatusFound {
		t.Fatalf("create = %d, want 302 (the check is opt-in)", response.Code)
	}
}

func TestAMalformedTrustedOriginFailsRegisteringAdmin(t *testing.T) {
	for _, bad := range []string{"*", "tools.example.com", "https://tools.example.com/admin"} {
		registry := tango.NewRegistry()
		sqlDB, store := migratedAdminDB(t, registry)
		_ = sqlDB
		if err := registry.Register(admin.New(store, admin.WithOriginCheck(bad))); err != nil {
			t.Fatalf("register: %v", err)
		}
		err := registry.RunRegistration()
		if err == nil || !strings.Contains(err.Error(), "WithOriginCheck") {
			t.Errorf("%q: got %v, want an error naming WithOriginCheck", bad, err)
		}
	}
}

func TestAdminOriginCheckCoversPagesTheHostMounts(t *testing.T) {
	handler, _ := pagesHandlerWith(t, []admin.Option{admin.WithOriginCheck()}, textPage("logos", "Client logos", "<p>logos</p>", false))
	cookie := loginAndGetSessionCookie(t, handler, "admin", "secret")

	request := httptest.NewRequest(http.MethodPost, "/admin/logos/", strings.NewReader(""))
	request.AddCookie(cookie)
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "cross-origin") {
		t.Fatalf("cross-site post to a host page = %d %q, want the origin refusal before the token check", response.Code, response.Body.String())
	}
}
