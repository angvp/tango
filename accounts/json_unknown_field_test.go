package accounts_test

import (
	"net/http"
	"testing"
)

func TestAnUnknownJSONFieldIsNamedInTheError(t *testing.T) {
	site := newJSONSite(t, &fakeAuth{})
	response := site.postJSON("/accounts/api/login/", `{"identifier":"a@b.c","password":"x","extra":1}`)
	body := decode(t, response)
	if response.Code != http.StatusBadRequest || body["error"] != "unknown field extra" {
		t.Fatalf("status %d, body %s; want 400 and error %q", response.Code, response.Body.String(), "unknown field extra")
	}
}
