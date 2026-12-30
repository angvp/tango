package db_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/angvp/tango/db"
)

func bodies(comments []hasComment) []string {
	out := []string{}
	for _, comment := range comments {
		out = append(out, comment.Body)
	}
	return out
}

func TestPreloadQueryNarrowsAndOrdersChildren(t *testing.T) {
	f := openHas(t)
	ctx := context.Background()
	list := func(query db.Query) map[string][]string {
		t.Helper()
		f.counter.Reset()
		var posts []hasPost
		if err := f.store.List(ctx, f.posts, query, &posts); err != nil {
			t.Fatalf("List: %v", err)
		}
		if n := len(f.counter.Statements()); n != 2 {
			t.Errorf("sent %d statements, want 2", n)
		}
		got := map[string][]string{}
		for _, post := range posts {
			if post.Comments == nil {
				t.Errorf("%s has nil Comments, want an empty slice when none match", post.Title)
			}
			got[post.Title] = bodies(post.Comments)
		}
		return got
	}

	filter := approved()
	byPost := db.Has("Post", db.Cond("Title", db.OpEq, "both"))
	for _, tt := range []struct {
		name  string
		query db.Query
		want  map[string][]string
	}{
		{"control: an empty entry loads every live child", db.Query{},
			map[string][]string{"both": {"yes", "spam"}, "pending": {"yes"}, "idle": {"one", "two"}, "removed": {}, "orphan": {}}},
		{"where and order", db.Query{Where: []db.Condition{{Field: "Approved", Op: db.OpEq, Value: true}}, OrderBy: []string{"-ID"}},
			map[string][]string{"both": {"yes"}, "pending": {}, "idle": {"two", "one"}, "removed": {}, "orphan": {}}},
		{"any and filter", db.Query{Any: []db.Condition{{Field: "Body", Op: db.OpEq, Value: "yes"}, {Field: "Body", Op: db.OpEq, Value: "two"}}, Filter: &filter},
			map[string][]string{"both": {"yes"}, "pending": {}, "idle": {"two"}, "removed": {}, "orphan": {}}},
		{"has", db.Query{Filter: &byPost},
			map[string][]string{"both": {"yes", "spam"}, "pending": {}, "idle": {}, "removed": {}, "orphan": {}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			queries := map[string]db.Query{"Comments": tt.query}
			before := map[string]db.Query{"Comments": tt.query}
			if got := list(db.Query{Preload: []string{"Comments"}, PreloadQuery: queries}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("children = %v, want %v", got, tt.want)
			}
			if !reflect.DeepEqual(queries, before) {
				t.Errorf("the caller's PreloadQuery changed to %+v", queries)
			}
		})
	}
}

func TestPreloadQueryOnFirstAndOnANestedPath(t *testing.T) {
	f := openHas(t)
	ctx := context.Background()
	onlyApproved := db.Query{Where: []db.Condition{{Field: "Approved", Op: db.OpEq, Value: true}}}

	var post hasPost
	if err := f.store.First(ctx, f.posts, db.Query{Preload: []string{"Comments"}, PreloadQuery: map[string]db.Query{"Comments": onlyApproved}}, &post); err != nil {
		t.Fatalf("First: %v", err)
	}
	if got := bodies(post.Comments); !reflect.DeepEqual(got, []string{"yes"}) {
		t.Errorf("First loaded %v, want yes", got)
	}

	// "Posts" is only implied by "Posts.Comments", and is narrowed on its own.
	var authors []hasAuthor
	err := f.store.List(ctx, f.authors, db.Query{
		OrderBy: []string{"ID"},
		Preload: []string{"Posts.Comments"},
		PreloadQuery: map[string]db.Query{
			"Posts":          {Where: []db.Condition{{Field: "Score", Op: db.OpLte, Value: int64(2)}}, OrderBy: []string{"-Score"}},
			"Posts.Comments": onlyApproved,
		},
	}, &authors)
	if err != nil {
		t.Fatalf("List authors: %v", err)
	}
	ada, bob := authors[0], authors[1]
	if len(ada.Posts) != 2 || ada.Posts[0].Title != "pending" || ada.Posts[1].Title != "both" || len(bob.Posts) != 0 {
		t.Fatalf("posts = %+v and %+v, want pending, both and none", ada.Posts, bob.Posts)
	}
	if len(ada.Posts[0].Comments) != 0 || !reflect.DeepEqual(bodies(ada.Posts[1].Comments), []string{"yes"}) {
		t.Errorf("comments = %+v, want none for pending and yes for both", ada.Posts)
	}
}

func TestPreloadQueryRefusalsComeBeforeAnySQL(t *testing.T) {
	f := openHas(t)
	ctx := context.Background()
	unknown := db.Has("Nope")
	lists := make([]db.Expr, db.MaxQueryArgs/db.MaxInValues)
	for i := range lists {
		lists[i] = db.In("ID", make([]int64, db.MaxInValues))
	}
	full := db.And(lists...)
	for _, tt := range []struct {
		name    string
		preload []string
		path    string
		query   db.Query
		want    string
	}{
		{"nothing preloaded", nil, "Comments", db.Query{}, "Preload does not load that relation"},
		{"typo", []string{"Comments"}, "Comment", db.Query{}, `PreloadQuery "Comment": Preload does not load`},
		{"deeper than the request", []string{"Comments"}, "Comments.Post", db.Query{}, "Preload does not load that relation"},
		{"belongs_to", []string{"Author"}, "Author", db.Query{}, "only a has_many relation"},
		{"limit", []string{"Comments"}, "Comments", db.Query{Limit: 1}, "Limit and Offset"},
		{"offset", []string{"Comments"}, "Comments", db.Query{Offset: 1}, "Limit and Offset"},
		{"preload", []string{"Comments"}, "Comments", db.Query{Preload: []string{"Post"}}, "name a dotted path"},
		{"preload query", []string{"Comments"}, "Comments", db.Query{PreloadQuery: map[string]db.Query{"Post": {}}}, "name a dotted path"},
		{"deleted", []string{"Comments"}, "Comments", db.Query{Deleted: db.IncludeDeleted}, "Deleted is not supported"},
		{"unknown field", []string{"Comments"}, "Comments", db.Query{Where: []db.Condition{{Field: "Title", Op: db.OpEq, Value: "x"}}}, `"Title" for model hasComment`},
		{"unknown order", []string{"Comments"}, "Comments", db.Query{OrderBy: []string{"-Title"}}, `OrderBy field "Title"`},
		{"unknown relation", []string{"Comments"}, "Comments", db.Query{Filter: &unknown}, `unknown relation "Nope"`},
		{"no room for the parent keys", []string{"Comments"}, "Comments", db.Query{Filter: &full}, "bind values"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f.counter.Reset()
			var posts []hasPost
			query := db.Query{Preload: tt.preload, PreloadQuery: map[string]db.Query{tt.path: tt.query}}
			err := f.store.List(ctx, f.posts, query, &posts)
			if !errors.Is(err, db.ErrInvalidQuery) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want ErrInvalidQuery containing %q", err, tt.want)
			}
			if n := len(f.counter.Statements()); n != 0 {
				t.Errorf("sent %d statements before refusing", n)
			}
		})
	}

	err := f.store.RelatedMany(ctx, []hasPost{{ID: 1}}, "ID", f.comments, "PostID", db.Query{PreloadQuery: map[string]db.Query{"Post": {}}}, map[int64][]hasComment{})
	if !errors.Is(err, db.ErrInvalidQuery) || !strings.Contains(err.Error(), "not supported by RelatedMany") {
		t.Errorf("RelatedMany err = %v, want a refusal", err)
	}
	if _, err := f.store.Count(ctx, f.posts, db.Query{PreloadQuery: map[string]db.Query{"Nope": {}}}); err != nil {
		t.Errorf("Count must ignore PreloadQuery as it ignores Preload: %v", err)
	}
}
