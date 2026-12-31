package admin_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/angvp/tango"
)

// loginFrom posts a login as a proxy would pass it on: every connection comes
// from one address and the visitor's is in X-Real-IP.
func loginFrom(handler http.Handler, csrf *http.Cookie, visitor, password string) int {
	form := url.Values{"username": {"admin"}, "password": {password}, "csrf_token": {csrf.Value}}
	request := httptest.NewRequest(http.MethodPost, "/admin/login/", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Real-IP", visitor)
	request.AddCookie(csrf)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response.Code
}

func TestLoginLimitCountsPerVisitorWithClientIPFromHeader(t *testing.T) {
	inner, _ := buildLoginTestHandler(t)
	handler := tango.ClientIPFromHeader("X-Real-IP")(inner)
	csrf := fetchLoginCSRF(t, handler)
	// Another address of the same IPv6 network is the same visitor.
	for _, visitor := range []string{"2001:db8::1", "2001:db8::2", "2001:db8::3", "2001:db8::4", "2001:db8::5"} {
		if got := loginFrom(handler, csrf, visitor, "wrong"); got != http.StatusUnauthorized {
			t.Fatalf("a wrong password: status %d", got)
		}
	}
	if got := loginFrom(handler, csrf, "2001:db8::6", "correct-password"); got != http.StatusTooManyRequests {
		t.Errorf("the visitor who failed: status %d, want 429", got)
	}
	if got := loginFrom(handler, csrf, "203.0.113.7", "correct-password"); got != http.StatusFound {
		t.Errorf("another visitor: status %d, want a login", got)
	}
}

func TestLoginsThatArriveTogetherCannotPassTheLimitTogether(t *testing.T) {
	handler, _ := buildLoginTestHandler(t)
	csrf := fetchLoginCSRF(t, handler)
	codes := make([]int, 20)
	var group sync.WaitGroup
	for i := range codes {
		group.Go(func() { codes[i] = loginFrom(handler, csrf, "", "wrong") })
	}
	group.Wait()
	checked := 0
	for _, code := range codes {
		if code == http.StatusUnauthorized {
			checked++
		} else if code != http.StatusTooManyRequests {
			t.Errorf("status %d, want 401 or 429", code)
		}
	}
	if checked != 5 {
		t.Errorf("%d passwords were checked, want 5", checked)
	}
}

func TestSuccessfulLoginsDoNotUseTheLimit(t *testing.T) {
	handler, _ := buildLoginTestHandler(t)
	csrf := fetchLoginCSRF(t, handler)
	for i := range 7 {
		if got := loginFrom(handler, csrf, "", "correct-password"); got != http.StatusFound {
			t.Fatalf("login %d: status %d", i, got)
		}
	}
}
