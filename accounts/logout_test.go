package accounts_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestLogoutDeletesSessionAndCookieNoLongerAuthenticates(t *testing.T) {
	handler, _ := buildProtectedTestHandler(t)
	registerAccount(t, handler, "rick@example.com", "correct-password")
	loginResponse := postLogin(t, handler, url.Values{"email": {"rick@example.com"}, "password": {"correct-password"}})

	var sessionCookie *http.Cookie
	for _, cookie := range loginResponse.Result().Cookies() {
		if cookie.Name == "tango_account_session" {
			sessionCookie = cookie
		}
	}
	if sessionCookie == nil {
		t.Fatal("login did not set a session cookie")
	}

	if before := performProtectedRequest(t, handler, sessionCookie); before.Code != http.StatusOK {
		t.Fatalf("protected route before logout = %d, want %d", before.Code, http.StatusOK)
	}

	logoutRequest := httptest.NewRequest(http.MethodPost, "/accounts/logout/", nil)
	logoutRequest.AddCookie(sessionCookie)
	logoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(logoutResponse, logoutRequest)

	if logoutResponse.Code != http.StatusFound {
		t.Fatalf("logout status = %d, want %d", logoutResponse.Code, http.StatusFound)
	}
	if got := logoutResponse.Header().Get("Location"); got != "/accounts/login/" {
		t.Fatalf("logout Location = %q, want %q", got, "/accounts/login/")
	}

	after := performProtectedRequest(t, handler, sessionCookie)
	if after.Code != http.StatusFound {
		t.Fatalf("protected route after logout = %d, want %d (redirect, session deleted)", after.Code, http.StatusFound)
	}
}

func TestLogoutHasNoGetRoute(t *testing.T) {
	handler, _ := buildProtectedTestHandler(t)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/accounts/logout/", nil))

	if response.Code == http.StatusOK || response.Code == http.StatusFound {
		t.Fatalf("GET /accounts/logout/ status = %d, want it rejected (no GET route)", response.Code)
	}
}

// TestLogoutWithNoSessionCookieStillRedirects covers logout's other
// branch: a request with no session cookie at all (e.g. a user who
// already logged out in another tab double-submitting the logout form)
// must still succeed with a redirect, never an error, since there is
// nothing to delete.
func TestLogoutWithNoSessionCookieStillRedirects(t *testing.T) {
	handler, _ := buildProtectedTestHandler(t)

	request := httptest.NewRequest(http.MethodPost, "/accounts/logout/", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusFound)
	}
	if got := response.Header().Get("Location"); got != "/accounts/login/" {
		t.Fatalf("Location = %q, want %q", got, "/accounts/login/")
	}
}

func TestLogoutDoesNotAffectOtherSessionsForSameAccount(t *testing.T) {
	handler, _ := buildProtectedTestHandler(t)
	registerAccount(t, handler, "sara@example.com", "correct-password")

	firstLogin := postLogin(t, handler, url.Values{"email": {"sara@example.com"}, "password": {"correct-password"}})
	secondLogin := postLogin(t, handler, url.Values{"email": {"sara@example.com"}, "password": {"correct-password"}})

	var firstCookie, secondCookie *http.Cookie
	for _, cookie := range firstLogin.Result().Cookies() {
		if cookie.Name == "tango_account_session" {
			firstCookie = cookie
		}
	}
	for _, cookie := range secondLogin.Result().Cookies() {
		if cookie.Name == "tango_account_session" {
			secondCookie = cookie
		}
	}
	if firstCookie == nil || secondCookie == nil {
		t.Fatal("both logins should have set a session cookie")
	}

	logoutRequest := httptest.NewRequest(http.MethodPost, "/accounts/logout/", nil)
	logoutRequest.AddCookie(firstCookie)
	handler.ServeHTTP(httptest.NewRecorder(), logoutRequest)

	// The second session, from a separate login, must still work.
	stillWorks := performProtectedRequest(t, handler, secondCookie)
	if stillWorks.Code != http.StatusOK {
		t.Fatalf("second session after first session's logout = %d, want %d (untouched)", stillWorks.Code, http.StatusOK)
	}
}

// A form on another site can post here, and the browser then leaves out the
// SameSite=Lax session cookie. The answer must not clear a cookie the request
// did not carry, or any site could sign a visitor out.
func TestLogoutClearsOnlyACookieTheRequestCarried(t *testing.T) {
	handler, _ := buildProtectedTestHandler(t)
	for name, tt := range map[string]struct {
		cookie *http.Cookie
		clears bool
	}{
		"no session cookie, as from another site": {nil, false},
		"another cookie":          {&http.Cookie{Name: "theme", Value: "dark"}, false},
		"a session already ended": {&http.Cookie{Name: "tango_account_session", Value: "stale"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/accounts/logout/", nil)
			if tt.cookie != nil {
				request.AddCookie(tt.cookie)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusFound {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusFound)
			}
			if got := response.Header().Values("Set-Cookie"); (len(got) > 0) != tt.clears {
				t.Fatalf("Set-Cookie = %q, want a clearing cookie: %v", got, tt.clears)
			}
		})
	}
}
