package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

type article struct {
	ID        int `tango:"pk"`
	Title     string
	DeletedAt time.Time `tango:"deleted"`
}

type plainNote struct {
	ID    int `tango:"pk"`
	Title string
}

type articleMeta struct{ meta model.ModelMeta }

var someDay = time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)

func seedArticles(t *testing.T) (*db.Store, articleMeta) {
	t.Helper()
	sqlDB, dialect, registry := openTables(t, article{})
	store := db.NewStore(sqlDB, dialect)
	store.UseModels(registry)
	meta := metaFor(t, registry, article{})
	ctx := context.Background()
	for _, row := range []article{{Title: "live one"}, {Title: "live two"}, {Title: "gone", DeletedAt: someDay}} {
		row := row
		if err := store.Create(ctx, meta, &row); err != nil {
			t.Fatalf("Create %q: %v", row.Title, err)
		}
	}
	return store, articleMeta{meta: meta}
}

func titles(rows []article) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Title
	}
	return out
}

func TestDefaultReadsExcludeSoftDeletedRows(t *testing.T) {
	store, m := seedArticles(t)
	ctx := context.Background()

	var rows []article
	if err := store.List(ctx, m.meta, db.Query{OrderBy: []string{"ID"}}, &rows); err != nil {
		t.Fatalf("List error = %v", err)
	}
	if got := titles(rows); len(got) != 2 || got[0] != "live one" || got[1] != "live two" {
		t.Errorf("List = %v, want the two live rows", got)
	}
	if n, err := store.Count(ctx, m.meta, db.Query{}); err != nil || n != 2 {
		t.Errorf("Count = %d, %v; want 2", n, err)
	}
	if ok, err := store.Exists(ctx, m.meta, db.Query{Where: []db.Condition{{Field: "Title", Op: db.OpEq, Value: "gone"}}}); err != nil || ok {
		t.Errorf("Exists(gone) = %v, %v; want false", ok, err)
	}
	var first article
	err := store.First(ctx, m.meta, db.Query{Where: []db.Condition{{Field: "Title", Op: db.OpEq, Value: "gone"}}}, &first)
	if !errors.Is(err, db.ErrNotFound) {
		t.Errorf("First(gone) error = %v, want ErrNotFound", err)
	}
	var got article
	if err := store.Get(ctx, m.meta, 3, &got); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Get(deleted) error = %v, want ErrNotFound", err)
	}
	if err := store.Get(ctx, m.meta, 1, &got); err != nil || got.Title != "live one" {
		t.Errorf("Get(live) = %+v, %v", got, err)
	}
}

func TestQueryDeletedIncludesOrSelectsOnlyDeletedRows(t *testing.T) {
	store, m := seedArticles(t)
	ctx := context.Background()

	var all []article
	if err := store.List(ctx, m.meta, db.Query{Deleted: db.IncludeDeleted, OrderBy: []string{"ID"}}, &all); err != nil || len(all) != 3 {
		t.Fatalf("List include = %v, %v; want 3 rows", titles(all), err)
	}
	var only []article
	if err := store.List(ctx, m.meta, db.Query{Deleted: db.OnlyDeleted}, &only); err != nil || len(only) != 1 || only[0].Title != "gone" {
		t.Fatalf("List only = %v, %v; want gone", titles(only), err)
	}
	if n, err := store.Count(ctx, m.meta, db.Query{Deleted: db.IncludeDeleted}); err != nil || n != 3 {
		t.Errorf("Count include = %d, %v; want 3", n, err)
	}
	if n, err := store.Count(ctx, m.meta, db.Query{Deleted: db.OnlyDeleted}); err != nil || n != 1 {
		t.Errorf("Count only = %d, %v; want 1", n, err)
	}
	var one article
	err := store.First(ctx, m.meta, db.Query{Deleted: db.IncludeDeleted, Where: []db.Condition{{Field: "Title", Op: db.OpEq, Value: "gone"}}}, &one)
	if err != nil || one.ID != 3 || one.DeletedAt.IsZero() {
		t.Errorf("First include = %+v, %v; want the deleted row with its mark", one, err)
	}
	if ok, err := store.Exists(ctx, m.meta, db.Query{Deleted: db.OnlyDeleted}); err != nil || !ok {
		t.Errorf("Exists only = %v, %v; want true", ok, err)
	}
}

func TestQueryDeletedOnAModelWithoutTheTag(t *testing.T) {
	sqlDB, dialect, registry := openTables(t, plainNote{})
	store := db.NewStore(sqlDB, dialect)
	meta := metaFor(t, registry, plainNote{})
	ctx := context.Background()
	if err := store.Create(ctx, meta, &plainNote{Title: "x"}); err != nil {
		t.Fatalf("Create error = %v", err)
	}

	var rows []plainNote
	if err := store.List(ctx, meta, db.Query{Deleted: db.IncludeDeleted}, &rows); err != nil || len(rows) != 1 {
		t.Errorf("List include on an untagged model = %v, %v; want it ignored", rows, err)
	}
	var qe *db.QueryError
	if err := store.List(ctx, meta, db.Query{Deleted: db.OnlyDeleted}, &rows); !errors.As(err, &qe) {
		t.Errorf("List only on an untagged model error = %v, want a *QueryError", err)
	}
}

type parent struct {
	ID        int `tango:"pk"`
	Name      string
	DeletedAt time.Time `tango:"deleted"`
	Children  []child   `tango:"has_many=ParentID"`
}

type child struct {
	ID        int `tango:"pk"`
	ParentID  int `tango:"fk=parent,index"`
	Name      string
	DeletedAt time.Time `tango:"deleted"`
	Parent    *parent   `tango:"belongs_to=ParentID"`
}

func TestRelationsFollowTheLoadedModelsTag(t *testing.T) {
	sqlDB, dialect, registry := openTables(t, parent{}, child{})
	store := db.NewStore(sqlDB, dialect)
	store.UseModels(registry)
	parentMeta := metaFor(t, registry, parent{})
	childMeta := metaFor(t, registry, child{})
	ctx := context.Background()

	live := parent{Name: "live"}
	gone := parent{Name: "gone"}
	for _, p := range []*parent{&live, &gone} {
		if err := store.Create(ctx, parentMeta, p); err != nil {
			t.Fatalf("Create parent: %v", err)
		}
	}
	for _, c := range []child{
		{ParentID: live.ID, Name: "kept"},
		{ParentID: live.ID, Name: "removed", DeletedAt: someDay},
		{ParentID: gone.ID, Name: "orphaned"},
	} {
		c := c
		if err := store.Create(ctx, childMeta, &c); err != nil {
			t.Fatalf("Create child: %v", err)
		}
	}

	// A store without UseModels marks the parent and leaves its child alone.
	if err := db.NewStore(sqlDB, dialect).Delete(ctx, parentMeta, gone.ID); err != nil {
		t.Fatalf("Delete parent: %v", err)
	}

	var parents []parent
	if err := store.List(ctx, parentMeta, db.Query{Preload: []string{"Children"}}, &parents); err != nil {
		t.Fatalf("List parents error = %v", err)
	}
	if len(parents) != 1 || len(parents[0].Children) != 1 || parents[0].Children[0].Name != "kept" {
		t.Errorf("parents = %+v, want one parent holding only the live child", parents)
	}

	var children []child
	if err := store.List(ctx, childMeta, db.Query{Preload: []string{"Parent"}, OrderBy: []string{"ID"}}, &children); err != nil {
		t.Fatalf("List children error = %v", err)
	}
	if len(children) != 2 {
		t.Fatalf("children = %+v, want the two live ones", children)
	}
	if children[0].Parent == nil || children[0].Parent.Name != "live" {
		t.Errorf("child 0 parent = %+v, want live", children[0].Parent)
	}
	if children[1].Parent != nil {
		t.Errorf("child of a deleted parent has Parent %+v, want it absent", children[1].Parent)
	}
}
