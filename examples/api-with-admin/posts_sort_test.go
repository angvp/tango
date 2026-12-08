package main

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/admin"

	"api-with-admin/apps/posts"
)

var adminAscendingHeader = regexp.MustCompile(`(?s)<th[^>]*aria-sort="(ascending|descending)"[^>]*>`)

// TestPostChangelistSortsByCreatedAtDescending requests the Post changelist
// with the Column sort ?o=-CreatedAt and checks that the newest post comes
// first and that the CreatedAt header reports a descending sort.
func TestPostChangelistSortsByCreatedAtDescending(t *testing.T) {
	// newTestServer opens the database through testdb, so this runs on the
	// dialect TANGO_TEST_DSN names, not only on SQLite.
	handler, store, registry := newTestServer(t)
	postMeta, ok := registry.Models().Get("Post")
	if !ok {
		t.Fatal("Post isn't registered")
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, post := range []posts.Post{
		{Title: "sort-oldest", Body: "a", CreatedAt: base},
		{Title: "sort-newest", Body: "b", CreatedAt: base.AddDate(0, 0, 2)},
		{Title: "sort-middle", Body: "c", CreatedAt: base.AddDate(0, 0, 1)},
	} {
		if err := store.Create(t.Context(), postMeta, &post); err != nil {
			t.Fatal(err)
		}
	}
	if err := admin.CreateAccount(t.Context(), store, "editor", "correct-password"); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	list := signedInFetch(t, server.URL, "/admin/post/?o=-CreatedAt")

	newest := strings.Index(list, "sort-newest")
	middle := strings.Index(list, "sort-middle")
	oldest := strings.Index(list, "sort-oldest")
	if newest < 0 || middle < 0 || oldest < 0 {
		t.Fatalf("changelist does not list all three posts")
	}
	if !(newest < middle && middle < oldest) {
		t.Fatalf("?o=-CreatedAt rows out of order: newest at %d, middle at %d, oldest at %d", newest, middle, oldest)
	}

	var sorted []string
	for _, header := range adminAscendingHeader.FindAllStringSubmatch(list, -1) {
		sorted = append(sorted, header[1])
	}
	if len(sorted) != 1 || sorted[0] != "descending" {
		t.Fatalf("aria-sort headers = %q, want exactly one \"descending\"", sorted)
	}
	createdHeader := regexp.MustCompile(`(?s)<th[^>]*aria-sort="descending"[^>]*>.*?href="[^"]*o=CreatedAt[^"]*"`)
	if !createdHeader.MatchString(list) {
		t.Fatalf("the descending header is not the CreatedAt column; its link should toggle to o=CreatedAt")
	}
}

// signedInFetch logs in to the admin as the account created in the test and
// returns the body of one admin page.
func signedInFetch(t *testing.T, serverURL, path string) string {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	loginPage := fetch(t, browser, serverURL+"/admin/login/")
	csrf := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(loginPage)
	if csrf == nil {
		t.Fatalf("the admin login page has no CSRF token")
	}
	loggedIn, err := browser.PostForm(serverURL+"/admin/login/", url.Values{
		"username": {"editor"}, "password": {"correct-password"}, "csrf_token": {csrf[1]},
	})
	if err != nil {
		t.Fatal(err)
	}
	loggedIn.Body.Close()
	return fetch(t, browser, serverURL+path)
}
