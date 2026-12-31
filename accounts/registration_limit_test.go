package accounts_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
	"golang.org/x/crypto/bcrypt"
)

func fromAddress(address string) func(*http.Request) {
	return func(r *http.Request) { r.RemoteAddr = address + ":1234" }
}

func TestAClientCanCreateTenAccountsAnHourByDefault(t *testing.T) {
	site := newJSONSite(t, &fakeAuth{}, accounts.WithPasswordCost(bcrypt.MinCost))
	register := func(i int, modify ...func(*http.Request)) (int, string) {
		response := site.postJSON("/accounts/api/register/", fmt.Sprintf(`{"email":"u%d@example.com","password":"correct-horse"}`, i), modify...)
		return response.Code, response.Header().Get("Retry-After")
	}
	// The HTML form and the JSON endpoint share the count.
	for i := range 5 {
		if got := site.postForm("/accounts/register/", url.Values{"email": {fmt.Sprintf("form%d@example.com", i)}, "password": {"correct-horse"}}); got.Code != http.StatusFound {
			t.Fatalf("form registration %d: status %d", i, got.Code)
		}
		if code, _ := register(i); code != http.StatusCreated {
			t.Fatalf("JSON registration %d: status %d", i, code)
		}
	}

	code, retryAfter := register(100)
	if code != http.StatusTooManyRequests {
		t.Fatalf("the eleventh account: status %d, want 429", code)
	}
	if seconds, err := strconv.Atoi(retryAfter); err != nil || seconds <= 60 || seconds > 3600 {
		t.Errorf("Retry-After = %q, want the rest of the hour", retryAfter)
	}
	if _, found := site.findAccount("u100@example.com"); found {
		t.Error("the refused account was created")
	}
	if got := site.postForm("/accounts/register/", url.Values{"email": {"form100@example.com"}, "password": {"correct-horse"}}); got.Code != http.StatusTooManyRequests {
		t.Errorf("the form after the limit: status %d, want 429", got.Code)
	}
	if code, _ := register(101, fromAddress("198.51.100.9")); code != http.StatusCreated {
		t.Errorf("another client: status %d, want 201", code)
	}
}

func TestARegistrationThatCreatesNothingDoesNotUseTheAccountLimit(t *testing.T) {
	handler, _ := buildRegisterTestHandler(t, accounts.WithRegistrationLimit(1, time.Hour))
	form := func(email, password string) int {
		return postRegister(t, handler, url.Values{"email": {email}, "password": {password}}).Code
	}
	if got := form("a@example.com", "short"); got != http.StatusBadRequest {
		t.Fatalf("a short password: status %d", got)
	}
	if got := form("a@example.com", "correct-password"); got != http.StatusFound {
		t.Fatalf("the first account: status %d, want it created", got)
	}
	if got := form("b@example.com", "correct-password"); got != http.StatusTooManyRequests {
		t.Fatalf("the second account: status %d, want 429", got)
	}
}

func TestWithRegistrationLimitRefusesValuesThatAreNotPositive(t *testing.T) {
	_, store := migratedAccountsDB(t)
	for _, option := range []accounts.Option{accounts.WithRegistrationLimit(0, time.Hour), accounts.WithRegistrationLimit(5, 0)} {
		registry := tango.NewRegistry()
		if err := registry.Register(accounts.New(store, option)); err != nil {
			t.Fatal(err)
		}
		if err := registry.RunRegistration(); err == nil {
			t.Error("want registering the app to fail")
		}
	}
}
