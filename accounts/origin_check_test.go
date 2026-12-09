package accounts_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
	"github.com/angvp/tango/mail/mailtest"
)

// formPost posts a form with a valid pre-session CSRF token and the given
// browser headers.
func formPost(t *testing.T, handler http.Handler, path string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	csrfCookie := fetchLoginCSRF(t, handler)
	submitted := url.Values{"csrf_token": {csrfCookie.Value}}
	for k, v := range form {
		submitted[k] = v
	}
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(submitted.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(csrfCookie)
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestAccountsOriginCheckRefusesACrossSitePostEvenWithAValidToken(t *testing.T) {
	handler, _ := buildRegisterTestHandler(t, accounts.WithOriginCheck("https://app.example.com"))
	registerAccount(t, handler, "tara@example.com", "correct-password")
	login := url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}}

	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"cross-site is refused", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"same-site is refused", map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"a foreign Origin is refused", map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		{"Origin null is refused", map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"same-origin passes", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusFound},
		{"the site's own Origin passes", map[string]string{"Origin": "http://example.com"}, http.StatusFound},
		{"a trusted origin passes", map[string]string{"Origin": "https://app.example.com", "Sec-Fetch-Site": "same-site"}, http.StatusFound},
		{"no browser headers pass", nil, http.StatusFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response := formPost(t, handler, "/accounts/login/", login, c.headers)
			if response.Code != c.want {
				t.Fatalf("login = %d, want %d: %s", response.Code, c.want, response.Body.String())
			}
			if c.want == http.StatusForbidden && !strings.Contains(response.Body.String(), "cross-origin") {
				t.Fatalf("body = %q, want it to say the request was cross-origin", response.Body.String())
			}
		})
	}
}

func TestAccountsOriginCheckCoversRegistrationAndLogout(t *testing.T) {
	handler, _ := buildRegisterTestHandler(t, accounts.WithOriginCheck())
	cross := map[string]string{"Sec-Fetch-Site": "cross-site"}
	for _, path := range []string{"/accounts/register/", "/accounts/login/", "/accounts/logout/"} {
		if got := formPost(t, handler, path, url.Values{"email": {"a@example.com"}, "password": {"correct-password"}}, cross).Code; got != http.StatusForbidden {
			t.Errorf("POST %s cross-site = %d, want 403", path, got)
		}
	}
	// Following a link from another site to the login page is not a post.
	request := httptest.NewRequest(http.MethodGet, "/accounts/login/", nil)
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET login from another site = %d, want 200", response.Code)
	}
}

func TestAccountsOriginCheckCoversThePasswordResetForms(t *testing.T) {
	site := newMailSite(t, &mailtest.Sender{}, false, accounts.WithOriginCheck())
	for _, path := range []string{"/accounts/password-reset/", "/accounts/password-reset/confirm/"} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader("email=a%40example.com"))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("Sec-Fetch-Site", "cross-site")
		response := httptest.NewRecorder()
		site.handler.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "cross-origin") {
			t.Errorf("POST %s cross-site = %d %q, want the origin refusal", path, response.Code, response.Body.String())
		}
	}
}

func TestAccountsOriginCheckLeavesTheBearerJSONEndpointsAlone(t *testing.T) {
	site := newJSONSite(t, &fakeAuth{}, accounts.WithOriginCheck())
	site.createAccount("alice@example.com", true)
	response := site.postJSON("/accounts/api/login/", `{"identifier":"alice@example.com","password":"old-password"}`, func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Origin", "https://spa.example.org")
	})
	if response.Code != http.StatusOK {
		t.Fatalf("JSON login from another origin = %d, want 200 (bearer APIs carry no cookie to forge): %s", response.Code, response.Body.String())
	}
}

func TestAccountsWithoutTheOptionIgnoresOriginHeaders(t *testing.T) {
	handler, _ := buildRegisterTestHandler(t)
	registerAccount(t, handler, "tara@example.com", "correct-password")
	response := formPost(t, handler, "/accounts/login/", url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}}, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if response.Code != http.StatusFound {
		t.Fatalf("login = %d, want 302 (the check is opt-in)", response.Code)
	}
}

func TestAMalformedTrustedOriginFailsRegisteringAccounts(t *testing.T) {
	for _, bad := range []string{"*", "example.com", "https://app.example.com/path"} {
		_, store := migratedAccountsDB(t)
		registry := tango.NewRegistry()
		if err := registry.Register(accounts.New(store, accounts.WithOriginCheck(bad))); err != nil {
			t.Fatalf("register: %v", err)
		}
		err := registry.RunRegistration()
		if err == nil || !strings.Contains(err.Error(), "WithOriginCheck") {
			t.Errorf("%q: got %v, want an error naming WithOriginCheck", bad, err)
		}
	}
}
