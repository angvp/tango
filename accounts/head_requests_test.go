package accounts_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/angvp/tango/accounts"
	"github.com/angvp/tango/mail/mailtest"
)

// A mail scanner may check a link with HEAD: it gets the page's answer and
// uses no token up.
func TestAccountsPagesAnswerHEADAsGET(t *testing.T) {
	site := newMailSite(t, &mailtest.Sender{}, true)
	alice := site.createAccount("alice@example.com", true)
	site.insertToken(alice, "reset-token", accounts.PurposePasswordReset, site.clock().Add(time.Hour))
	site.insertToken(alice, "verify-token", accounts.PurposeEmailVerification, site.clock().Add(time.Hour))
	for _, path := range []string{
		"/accounts/login/", "/accounts/register/", "/accounts/password-reset/",
		confirmPath + "reset-token", verifyPath + "verify-token", verifyPath + "unknown",
	} {
		answers := map[string]int{}
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			response := httptest.NewRecorder()
			site.handler.ServeHTTP(response, httptest.NewRequest(method, path, nil))
			answers[method] = response.Code
		}
		if answers[http.MethodHead] != answers[http.MethodGet] || answers[http.MethodGet] == http.StatusMethodNotAllowed {
			t.Errorf("%s: %v, want the same answer", path, answers)
		}
	}
	if got := len(site.tokens()); got != 2 {
		t.Fatalf("%d tokens left, want both untouched", got)
	}
}
