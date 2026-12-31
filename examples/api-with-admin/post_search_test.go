package main

import (
	"net/url"
	"reflect"
	"strconv"
	"testing"

	"api-with-admin/apps/authors"
	"api-with-admin/apps/posts"
)

// TestPostSearchFindsWhatWasTyped runs on the dialect TANGO_TEST_DSN names, so
// it also checks that the three databases give the same posts.
func TestPostSearchFindsWhatWasTyped(t *testing.T) {
	handler, store, registry := newTestServer(t)
	authorMeta, _ := registry.Models().Get("Author")
	postMeta, _ := registry.Models().Get("Post")
	ada := authors.Author{Name: "Ada", Email: "ada@example.com"}
	if err := store.Create(t.Context(), authorMeta, &ada); err != nil {
		t.Fatal(err)
	}
	for _, post := range []posts.Post{
		{Title: "Sale", Body: "50% off", AuthorID: ada.ID},
		{Title: "Big SALE", Body: "500 off"},
		{Title: "snake_case", Body: "names"},
	} {
		if err := store.Create(t.Context(), postMeta, &post); err != nil {
			t.Fatal(err)
		}
	}
	byAda := "&author_id=" + strconv.FormatInt(ada.ID, 10)
	for _, tt := range []struct {
		name, query string
		want        map[string]bool
	}{
		{"case is ignored", "q=sale", map[string]bool{"Sale": true, "Big SALE": true}},
		{"a percent sign is a percent sign", "q=" + url.QueryEscape("50%"), map[string]bool{"Sale": true}},
		{"an underscore is an underscore", "q=_", map[string]bool{"snake_case": true}},
		{"with the author filter", "q=off" + byAda, map[string]bool{"Sale": true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]bool{}
			for _, post := range getJSON[[]listedPost](t, handler, "/posts/?"+tt.query) {
				got[post.Title] = true
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("found %v, want %v", got, tt.want)
			}
		})
	}
}
