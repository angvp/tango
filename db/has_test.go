package db_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/querycount"
	"github.com/angvp/tango/model"
)

type hasAuthor struct {
	ID        int64  `tango:"pk"`
	Name      string `tango:"varchar=100"`
	Active    bool
	Posts     []hasPost `tango:"has_many=AuthorID"`
	DeletedAt time.Time `tango:"deleted"`
}

type hasPost struct {
	ID       int64        `tango:"pk"`
	Title    string       `tango:"varchar=100"`
	Score    int64        `tango:"index"`
	AuthorID int64        `tango:"fk=hasAuthor,index"`
	Author   *hasAuthor   `tango:"belongs_to=AuthorID"`
	Comments []hasComment `tango:"has_many=PostID"`
}

type hasComment struct {
	ID        int64     `tango:"pk"`
	PostID    int64     `tango:"fk=hasPost,index"`
	Body      string    `tango:"varchar=100"`
	Approved  bool      `tango:"index"`
	Post      *hasPost  `tango:"belongs_to=PostID"`
	DeletedAt time.Time `tango:"deleted"`
}

type hasFixture struct {
	sqlDB                    *sql.DB
	store                    *db.Store
	authors, posts, comments model.ModelMeta
	counter                  *querycount.Counter
	postIDs                  map[string]int64
}

// openHas seeds, in this order:
//
//	both     (score 1)  ada, active      approved "yes", unapproved "spam"
//	pending  (score 2)  ada, active      unapproved "yes"
//	idle     (score 4)  bob, not active  approved "one", approved "two"
//	removed  (score 8)  ada, active      approved "gone", soft-deleted
//	orphan   (score 16) no author        no comments
func openHas(t *testing.T) hasFixture {
	t.Helper()
	ctx := context.Background()
	counter := querycount.Attach(t)
	sqlDB, dialect, registry := openTables(t, hasAuthor{}, hasPost{}, hasComment{})
	f := hasFixture{sqlDB: sqlDB, store: db.NewStore(sqlDB, dialect), counter: counter, postIDs: map[string]int64{}}
	f.store.UseModels(registry)
	f.authors, f.posts, f.comments = metaFor(t, registry, hasAuthor{}), metaFor(t, registry, hasPost{}), metaFor(t, registry, hasComment{})

	create := func(meta model.ModelMeta, row any) {
		t.Helper()
		if err := f.store.Create(ctx, meta, row); err != nil {
			t.Fatalf("create %+v: %v", row, err)
		}
	}
	ada, bob := hasAuthor{Name: "ada", Active: true}, hasAuthor{Name: "bob"}
	create(f.authors, &ada)
	create(f.authors, &bob)
	for i, seed := range []struct {
		title    string
		author   int64
		comments []hasComment
	}{
		{"both", ada.ID, []hasComment{{Body: "yes", Approved: true}, {Body: "spam"}}},
		{"pending", ada.ID, []hasComment{{Body: "yes"}}},
		{"idle", bob.ID, []hasComment{{Body: "one", Approved: true}, {Body: "two", Approved: true}}},
		{"removed", ada.ID, []hasComment{{Body: "gone", Approved: true}}},
		{"orphan", 0, nil},
	} {
		post := hasPost{Title: seed.title, Score: 1 << i, AuthorID: seed.author}
		create(f.posts, &post)
		f.postIDs[seed.title] = post.ID
		for _, comment := range seed.comments {
			comment.PostID = post.ID
			create(f.comments, &comment)
			if comment.Body == "gone" {
				if err := f.store.Delete(ctx, f.comments, comment.ID); err != nil {
					t.Fatalf("soft-delete comment: %v", err)
				}
			}
		}
	}
	counter.Reset()
	return f
}

func (f hasFixture) titles(t *testing.T, query db.Query) []string {
	t.Helper()
	var posts []hasPost
	if len(query.OrderBy) == 0 {
		query.OrderBy = []string{"ID"}
	}
	if err := f.store.List(context.Background(), f.posts, query, &posts); err != nil {
		t.Fatalf("List: %v", err)
	}
	got := []string{}
	for _, post := range posts {
		got = append(got, post.Title)
	}
	return got
}

func approved() db.Expr { return db.Cond("Approved", db.OpEq, true) }

func TestHasChoosesRowsByTheirRelatedRows(t *testing.T) {
	f := openHas(t)
	for _, tt := range []struct {
		name   string
		filter db.Expr
		want   []string
	}{
		{"belongs_to", db.Has("Author", db.Cond("Active", db.OpEq, true)), []string{"both", "pending", "removed"}},
		{"belongs_to set", db.Has("Author"), []string{"both", "pending", "idle", "removed"}},
		{"belongs_to negated includes an unset key", db.Not(db.Has("Author", db.Cond("Active", db.OpEq, true))), []string{"idle", "orphan"}},
		{"has_many, one row per parent", db.Has("Comments", approved()), []string{"both", "idle"}},
		{"has_many negated ignores deleted children", db.Not(db.Has("Comments")), []string{"removed", "orphan"}},
		{"conditions of one Has are about one row", db.Has("Comments", approved(), db.Cond("Body", db.OpEq, "spam")), []string{}},
		{"two Has may be met by two rows", db.And(db.Has("Comments", approved()), db.Has("Comments", db.Cond("Body", db.OpEq, "spam"))), []string{"both"}},
		{"group inside", db.Has("Comments", db.Or(db.Cond("Body", db.OpEq, "spam"), db.Cond("Body", db.OpEq, "two"))), []string{"both", "idle"}},
		{"not inside", db.Has("Comments", db.Not(approved())), []string{"both", "pending"}},
		{"in and null inside", db.Has("Author", db.In("Name", []string{"bob", "eve"}), db.IsNotNull("Name")), []string{"idle"}},
		{"beside a plain condition", db.Or(db.Has("Comments", approved()), db.Cond("Title", db.OpEq, "orphan")), []string{"both", "idle", "orphan"}},
		{"back to its own model", db.Has("Author", db.Has("Posts", db.Cond("Title", db.OpEq, "pending"))), []string{"both", "pending", "removed"}},
		{"three relations deep", db.Has("Comments", db.Has("Post", db.Has("Author", db.Cond("Name", db.OpEq, "bob")))), []string{"idle"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := f.titles(t, db.Query{Filter: &tt.filter}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("titles = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHasWorksInEveryReadThatTakesAFilter(t *testing.T) {
	f := openHas(t)
	ctx := context.Background()
	filter := db.Has("Comments", approved())
	query := db.Query{Where: []db.Condition{{Field: "Score", Op: db.OpGte, Value: int64(1)}}, Filter: &filter}

	if got := f.titles(t, db.Query{Filter: &filter, OrderBy: []string{"-ID"}, Limit: 1}); !reflect.DeepEqual(got, []string{"idle"}) {
		t.Errorf("last of two with Limit 1 = %v, want idle", got)
	}
	var first hasPost
	if err := f.store.First(ctx, f.posts, query, &first); err != nil || first.Title != "both" {
		t.Errorf("First = %q, %v; want both", first.Title, err)
	}
	if n, err := f.store.Count(ctx, f.posts, query); err != nil || n != 2 {
		t.Errorf("Count = %d, %v; want 2 though one post has two approved comments", n, err)
	}
	if ok, err := f.store.Exists(ctx, f.posts, query); err != nil || !ok {
		t.Errorf("Exists = %v, %v; want true", ok, err)
	}
	if sum, err := f.store.Sum(ctx, f.posts, "Score", query); err != nil || sum != 5 {
		t.Errorf("Sum = %d, %v; want 5", sum, err)
	}
	groups, err := f.store.GroupBy(ctx, f.posts, "AuthorID", "Score", query)
	if err != nil || len(groups) != 2 || groups[0].Sum != 1 || groups[1].Sum != 4 {
		t.Errorf("GroupBy = %+v, %v; want sums 1 and 4", groups, err)
	}

	byApproval := db.Has("Post", db.Cond("Title", db.OpEq, "both"))
	children := map[int64][]hasComment{}
	parents := []hasPost{{ID: f.postIDs["both"]}, {ID: f.postIDs["idle"]}}
	if err := f.store.RelatedMany(ctx, parents, "ID", f.comments, "PostID", db.Query{Filter: &byApproval}, children); err != nil {
		t.Fatalf("RelatedMany: %v", err)
	}
	if len(children) != 1 || len(children[f.postIDs["both"]]) != 2 {
		t.Errorf("RelatedMany = %+v, want only the two comments of both", children)
	}
}

func TestHasSkipsSoftDeletedParentsInEveryDeletedMode(t *testing.T) {
	f := openHas(t)
	ctx := context.Background()
	// Mark the row alone: Delete refuses, because posts cannot be marked.
	if _, err := f.sqlDB.ExecContext(ctx, "UPDATE has_author SET deleted_at = '2026-01-02 03:04:05' WHERE name = 'ada'"); err != nil {
		t.Fatalf("mark ada: %v", err)
	}
	filter := db.Has("Author")
	for _, mode := range []db.DeletedMode{db.ExcludeDeleted, db.IncludeDeleted} {
		if got := f.titles(t, db.Query{Filter: &filter, Deleted: mode}); !reflect.DeepEqual(got, []string{"idle"}) {
			t.Errorf("mode %v: titles = %v, want idle", mode, got)
		}
	}
}

func TestHasTellsASelfRelationsRowsApart(t *testing.T) {
	ctx := context.Background()
	sqlDB, dialect, registry := openTables(t, pathNode{})
	store := db.NewStore(sqlDB, dialect)
	store.UseModels(registry)
	meta := metaFor(t, registry, pathNode{})
	root := pathNode{}
	if err := store.Create(ctx, meta, &root); err != nil {
		t.Fatal(err)
	}
	middle := pathNode{ParentID: root.ID}
	if err := store.Create(ctx, meta, &middle); err != nil {
		t.Fatal(err)
	}
	leaf := pathNode{ParentID: middle.ID}
	if err := store.Create(ctx, meta, &leaf); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		filter db.Expr
		want   []int64
	}{
		{"with children", db.Has("Children"), []int64{root.ID, middle.ID}},
		{"with grandchildren", db.Has("Children", db.Has("Children")), []int64{root.ID}},
		{"whose parent is the root", db.Has("Parent", db.IsNull("ParentID")), []int64{middle.ID}},
		{"leaves", db.Not(db.Has("Children")), []int64{leaf.ID}},
	} {
		var nodes []pathNode
		if err := store.List(ctx, meta, db.Query{Filter: &tt.filter, OrderBy: []string{"ID"}}, &nodes); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		got := []int64{}
		for _, node := range nodes {
			got = append(got, node.ID)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: ids = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestHasRefusalsComeBeforeAnySQL(t *testing.T) {
	f := openHas(t)
	ctx := context.Background()
	wide := make([]db.Expr, db.MaxFilterNodes)
	for i := range wide {
		wide[i] = approved()
	}
	lists := make([]db.Expr, db.MaxQueryArgs/db.MaxInValues+1)
	for i := range lists {
		lists[i] = db.In("ID", make([]int64, db.MaxInValues))
	}
	for _, tt := range []struct {
		name   string
		filter db.Expr
		want   string
		limit  bool
	}{
		{"unknown relation", db.Has("Comment"), `unknown relation "Comment" for model hasPost`, false},
		{"a foreign key is not a relation", db.Has("AuthorID"), `unknown relation "AuthorID"`, false},
		{"a dotted path", db.Has("Comments.Post"), `unknown relation "Comments.Post"`, false},
		{"field of the wrong model", db.Has("Comments", db.Cond("Title", db.OpEq, "x")), `unknown field "Title" for model hasComment`, false},
		{"wrong value type", db.Has("Comments", db.Cond("Approved", db.OpEq, "yes")), "has type string", false},
		{"empty group inside", db.Has("Comments", db.And()), "AND group has no children", false},
		{"condition on the node", db.Expr{Op: db.ExprHas, Relation: "Comments", Cond: db.Condition{Field: "ID"}}, "HAS group carries a condition", false},
		{"relation on another node", db.Expr{Op: db.ExprAnd, Relation: "Comments", Children: []db.Expr{db.IsNull("ID")}}, "only Has takes one", false},
		{"four relations deep", db.Has("Comments", db.Has("Post", db.Has("Comments", db.Has("Post")))), "limit MaxHasDepth 3", true},
		{"too many nodes", db.Has("Comments", wide...), "limit 100", true},
		{"too many values", db.Has("Comments", lists...), "bind values", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f.counter.Reset()
			_, err := f.store.Count(ctx, f.posts, db.Query{Filter: &tt.filter})
			if !errors.Is(err, db.ErrInvalidQuery) || errors.Is(err, db.ErrQueryLimit) != tt.limit || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want ErrInvalidQuery (limit %v) containing %q", err, tt.limit, tt.want)
			}
			if n := len(f.counter.Statements()); n != 0 {
				t.Errorf("sent %d statements before refusing", n)
			}
		})
	}
}

func TestHasNeedsTheModelRegistry(t *testing.T) {
	sqlDB, dialect, registry := openTables(t, hasAuthor{}, hasPost{}, hasComment{})
	filter := db.Has("Comments")
	_, err := db.NewStore(sqlDB, dialect).Exists(context.Background(), metaFor(t, registry, hasPost{}), db.Query{Filter: &filter})
	if !errors.Is(err, db.ErrInvalidQuery) || !strings.Contains(err.Error(), "call UseModels first") {
		t.Errorf("err = %v, want a refusal naming UseModels", err)
	}
}

func TestHasSQLPerDialect(t *testing.T) {
	registry := registerModels(t, hasAuthor{}, hasPost{}, hasComment{})
	filter := db.Has("Comments", approved(), db.Has("Post", db.Cond("Title", db.OpEq, "t")))
	query := db.Query{Where: []db.Condition{{Field: "Score", Op: db.OpGt, Value: int64(1)}}, Filter: &filter}
	backtick := "SELECT COUNT(*) FROM `has_post` WHERE (`score` > ?) AND " +
		"EXISTS (SELECT 1 FROM `has_comment` `tango_has_1` WHERE `tango_has_1`.`post_id` = `has_post`.`id` AND `tango_has_1`.`approved` = ? AND " +
		"EXISTS (SELECT 1 FROM `has_post` `tango_has_2` WHERE `tango_has_2`.`id` = `tango_has_1`.`post_id` AND `tango_has_2`.`title` = ?) AND " +
		"`tango_has_1`.`deleted_at` IS NULL)"
	postgres := strings.ReplaceAll(backtick, "`", `"`)
	for _, n := range []string{"$1", "$2", "$3"} {
		postgres = strings.Replace(postgres, "?", n, 1)
	}
	for dialect, want := range map[db.Dialect]string{db.SQLite: backtick, db.MySQL: backtick, db.Postgres: postgres} {
		rec := &recorder{}
		store := db.NewStore(sql.OpenDB(rec), dialect)
		store.UseModels(registry)
		if _, err := store.Count(context.Background(), metaFor(t, registry, hasPost{}), query); err != nil {
			t.Fatalf("%v: %v", dialect, err)
		}
		got := rec.statements()
		if len(got) != 1 || got[0].SQL != want || got[0].Args != `[1, true, "t"]` {
			t.Errorf("%v sent\n%+v\nwant\n%s", dialect, got, want)
		}
	}
}
