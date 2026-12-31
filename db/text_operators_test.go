package db_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/testdb"
)

type searchText string

type searchBook struct {
	ID    int64      `tango:"pk"`
	Title string     `tango:"varchar=100"`
	Notes searchText // unbounded, which is another column type on MySQL
	Pages int64
}

// openSearchBooks stores each title in both string fields.
func openSearchBooks(t *testing.T, titles ...string) (*sql.DB, func(db.Query) []string) {
	t.Helper()
	ctx := context.Background()
	sqlDB, dialect, registry := openTables(t, searchBook{})
	store, meta := db.NewStore(sqlDB, dialect), metaFor(t, registry, searchBook{})
	for _, title := range titles {
		if err := store.Create(ctx, meta, &searchBook{Title: title, Notes: searchText(title), Pages: 1}); err != nil {
			t.Fatalf("create %q: %v", title, err)
		}
	}
	return sqlDB, func(query db.Query) []string {
		t.Helper()
		query.OrderBy = []string{"ID"}
		var books []searchBook
		if err := store.List(ctx, meta, query, &books); err != nil {
			t.Fatalf("List: %v", err)
		}
		found := []string{}
		for _, book := range books {
			found = append(found, book.Title)
		}
		return found
	}
}

// The expected rows name no dialect: the same search gives the same rows on
// SQLite, PostgreSQL and MySQL.
func TestTextSearchFindsTheSameRowsOnEveryDatabase(t *testing.T) {
	titles := []string{"Le Guin", "guinea pig", "50% off", "500 off", "a_b", "axb", "Wow! 100", `back\slash`, "it's", "García", "Garcia", ""}
	_, search := openSearchBooks(t, titles...)
	for _, tt := range []struct {
		name string
		op   db.Op
		text string
		want []string
	}{
		{"contains ignores case", db.OpContains, "GUIN", []string{"Le Guin", "guinea pig"}},
		{"starts with ignores case", db.OpStartsWith, "GUIN", []string{"guinea pig"}},
		{"ends with ignores case", db.OpEndsWith, "GUIN", []string{"Le Guin"}},
		{"percent", db.OpContains, "50%", []string{"50% off"}},
		{"percent at the start", db.OpStartsWith, "%", []string{}},
		{"percent at the end", db.OpEndsWith, "%", []string{}},
		{"underscore", db.OpContains, "_", []string{"a_b"}},
		{"underscore between letters", db.OpStartsWith, "A_B", []string{"a_b"}},
		{"the escape character", db.OpContains, "!", []string{"Wow! 100"}},
		{"the escape character before a wildcard", db.OpContains, "!%", []string{}},
		{"the escape character before a letter", db.OpContains, "wow! 1", []string{"Wow! 100"}},
		{"backslash", db.OpContains, `K\S`, []string{`back\slash`}},
		{"backslash at the end", db.OpEndsWith, `\`, []string{}},
		{"quote", db.OpContains, "T'S", []string{"it's"}},
		{"several words are one phrase", db.OpContains, "le guin", []string{"Le Guin"}},
		{"words in another order", db.OpContains, "guin le", []string{}},
		{"an accent counts", db.OpContains, "GARCía", []string{"García"}},
		{"no accent does not find one", db.OpContains, "garcia", []string{"Garcia"}},
		{"contains empty", db.OpContains, "", titles},
		{"starts with empty", db.OpStartsWith, "", titles},
		{"ends with empty", db.OpEndsWith, "", titles},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := search(db.Query{Where: []db.Condition{{Field: "Title", Op: tt.op, Value: tt.text}}}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Title %s %q = %q, want %q", tt.op, tt.text, got, tt.want)
			}
			if got := search(db.Query{Filter: ptr(db.Cond("Notes", tt.op, searchText(tt.text)))}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Notes %s %q = %q, want %q", tt.op, tt.text, got, tt.want)
			}
		})
	}
}

func TestTextSearchIgnoresTheCaseOfAccentedLettersExceptOnSQLite(t *testing.T) {
	_, search := openSearchBooks(t, "García", "GARCÍA", "GARCIA")
	want := []string{"García", "GARCÍA"}
	if testdb.Dialect() == db.SQLite {
		want = []string{"García"}
	}
	if got := search(db.Query{Filter: ptr(db.Contains("Title", "garcía"))}); !reflect.DeepEqual(got, want) {
		t.Errorf("garcía found %q, want %q", got, want)
	}
}

func TestEmptyTextLeavesNullOut(t *testing.T) {
	sqlDB, search := openSearchBooks(t, "kept", "unset")
	if _, err := sqlDB.Exec("UPDATE search_book SET title = NULL WHERE title = 'unset'"); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []db.Expr{db.Contains("Title", ""), db.StartsWith("Title", ""), db.EndsWith("Title", "")} {
		if got := search(db.Query{Filter: &filter}); !reflect.DeepEqual(got, []string{"kept"}) {
			t.Errorf("%s \"\" found %q, want only the row with a title", filter.Cond.Op, got)
		}
	}
}

func TestTextSearchWorksWhereverAConditionDoes(t *testing.T) {
	f := openHas(t)
	ctx := context.Background()
	for _, tt := range []struct {
		name  string
		query db.Query
		want  []string
	}{
		{"Where", db.Query{Where: []db.Condition{{Field: "Title", Op: db.OpContains, Value: "D"}, {Field: "Title", Op: db.OpEndsWith, Value: "LE"}}}, []string{"idle"}},
		{"Any", db.Query{Any: []db.Condition{{Field: "Title", Op: db.OpStartsWith, Value: "BO"}, {Field: "Title", Op: db.OpEndsWith, Value: "AN"}}}, []string{"both", "orphan"}},
		{"Not", db.Query{Filter: ptr(db.Not(db.Contains("Title", "D")))}, []string{"both", "orphan"}},
		{"inside Has", db.Query{Filter: ptr(db.Has("Author", db.StartsWith("Name", "AD")))}, []string{"both", "pending", "removed"}},
		{"every word, here or in the related row", db.Query{Filter: ptr(db.And(
			db.Or(db.Contains("Title", "PEND"), db.Has("Author", db.Contains("Name", "PEND"))),
			db.Or(db.Contains("Title", "ADA"), db.Has("Author", db.Contains("Name", "ADA"))),
		))}, []string{"pending"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := f.titles(t, tt.query); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("titles = %v, want %v", got, tt.want)
			}
			if n, err := f.store.Count(ctx, f.posts, tt.query); err != nil || n != len(tt.want) {
				t.Errorf("Count = %d, %v; want %d", n, err, len(tt.want))
			}
		})
	}

	// "removed" and "pending" are ada's, "idle" is bob's.
	query := db.Query{Filter: ptr(db.Contains("Title", "D"))}
	if ok, err := f.store.Exists(ctx, f.posts, query); err != nil || !ok {
		t.Errorf("Exists = %v, %v; want true", ok, err)
	}
	if ok, err := f.store.Exists(ctx, f.posts, db.Query{Filter: ptr(db.Contains("Title", "%"))}); err != nil || ok {
		t.Errorf("Exists for a percent sign = %v, %v; want false", ok, err)
	}
	if sum, err := f.store.Sum(ctx, f.posts, "Score", query); err != nil || sum != 14 {
		t.Errorf("Sum = %d, %v; want 14", sum, err)
	}
	groups, err := f.store.GroupBy(ctx, f.posts, "AuthorID", "Score", query)
	if err != nil || len(groups) != 2 || groups[0].Sum != 10 || groups[1].Sum != 4 {
		t.Errorf("GroupBy = %+v, %v; want sums 10 and 4", groups, err)
	}

	var posts []hasPost
	if err := f.store.List(ctx, f.posts, db.Query{
		Where:        []db.Condition{{Field: "Title", Op: db.OpEq, Value: "both"}},
		Preload:      []string{"Comments"},
		PreloadQuery: map[string]db.Query{"Comments": {Filter: ptr(db.StartsWith("Body", "SP"))}},
	}, &posts); err != nil {
		t.Fatalf("List with PreloadQuery: %v", err)
	}
	if len(posts) != 1 || !reflect.DeepEqual(bodies(posts[0].Comments), []string{"spam"}) {
		t.Errorf("PreloadQuery loaded %+v, want only the spam comment", posts)
	}
}

func TestTextSearchRefusals(t *testing.T) {
	store, meta := db.NewStore(nil, db.SQLite), registerModel(t, searchBook{})
	for _, op := range []db.Op{db.OpContains, db.OpStartsWith, db.OpEndsWith} {
		for _, tt := range []struct {
			name  string
			query db.Query
			want  string
		}{
			{"number field", db.Query{Filter: ptr(db.Cond("Pages", op, "1"))}, `tango db: invalid query: operator "` + string(op) + `" is only supported for string fields, got "Pages"`},
			{"number field in Where", db.Query{Where: []db.Condition{{Field: "Pages", Op: op, Value: "1"}}}, `tango db: Where operator "` + string(op) + `" is only supported for string fields, got "Pages"`},
			{"value that is not a text", db.Query{Filter: ptr(db.Cond("Title", op, 1))}, `has type int, want string`},
			{"no value", db.Query{Filter: ptr(db.Cond("Title", op, nil))}, `needs a value (field "Title")`},
		} {
			_, err := store.Count(context.Background(), meta, tt.query)
			if !errors.Is(err, db.ErrInvalidQuery) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%s, %s: err = %v, want ErrInvalidQuery containing %q", op, tt.name, err, tt.want)
			}
		}
	}
}

// The pattern travels as a bind argument, and the placeholders after it keep
// their numbers.
func TestTextSearchSQLGoldens(t *testing.T) {
	query := db.Query{Where: []db.Condition{
		{Field: "Title", Op: db.OpContains, Value: "50%!"},
		{Field: "Title", Op: db.OpStartsWith, Value: "a_b"},
		{Field: "Title", Op: db.OpEndsWith, Value: `c\`},
		{Field: "Score", Op: db.OpEq, Value: 1},
	}}
	for dialect, want := range map[db.Dialect]struct{ quote, where string }{
		db.SQLite:   {"`", " WHERE (`title` LIKE ? ESCAPE '!' AND `title` LIKE ? ESCAPE '!' AND `title` LIKE ? ESCAPE '!' AND `score` = ?)"},
		db.Postgres: {`"`, ` WHERE ("title" ILIKE $1 ESCAPE '!' AND "title" ILIKE $2 ESCAPE '!' AND "title" ILIKE $3 ESCAPE '!' AND "score" = $4)`},
		db.MySQL: {"`", " WHERE (`title` LIKE ? COLLATE utf8mb4_0900_as_ci ESCAPE '!' AND `title` LIKE ? COLLATE utf8mb4_0900_as_ci ESCAPE '!'" +
			" AND `title` LIKE ? COLLATE utf8mb4_0900_as_ci ESCAPE '!' AND `score` = ?)"},
	} {
		rec := &recorder{}
		var rows []goldenPost
		if err := db.NewStore(sql.OpenDB(rec), dialect).List(context.Background(), registerGoldenModels(t), query, &rows); err != nil {
			t.Fatal(err)
		}
		assertStatement(t, rec, goldenSelect(want.quote)+want.where, `["%50!%!!%", "a!_b%", "%c\\", 1]`)
	}
}
