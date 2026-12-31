package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango/accounts"
)

func TestARefusedFormIsShownAgain(t *testing.T) {
	app := newTestApp(t)
	ana := newBrowser(t, app, false)
	ana.submit("/accounts/register/", url.Values{"email": {"ana@example.com"}, "password": {"correct horse battery"}})
	ana.requireCookie(accounts.DefaultSessionCookieName)

	rec := ana.submit("/new/", url.Values{"title": {"  "}, "body": {"Keep <this>"}})
	page := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", rec.Code)
	}
	for _, want := range []string{"Give your post a title.", `aria-describedby="f-title-err"`, "Keep &lt;this&gt;", `maxlength="200"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the new post page is missing %q:\n%s", want, page)
		}
	}

	postPath := ana.submit("/new/", url.Values{"title": {"Hello"}}).Header().Get("Location")
	rec = ana.submitTo(postPath, postPath+"comments/", url.Values{"body": {""}})
	page = rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(page, "Write something first.") || !strings.Contains(page, "<h1>Hello</h1>") {
		t.Errorf("an empty comment: status %d\n%s", rec.Code, page)
	}

	if rec := ana.do("POST", "/new/", url.Values{"csrf_token": {"forged"}, "title": {"x"}}); rec.Code != http.StatusForbidden {
		t.Errorf("a forged token: status %d, want 403", rec.Code)
	}
}
