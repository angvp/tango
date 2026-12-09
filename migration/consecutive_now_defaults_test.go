package migration

import (
	"context"
	"database/sql"
	"testing"

	"github.com/angvp/tango/testdb"
)

func eventsTable() CreateTable {
	return CreateTable{Table: "booking", Columns: []Column{
		{Name: "id", Type: "integer", PrimaryKey: true},
		{Name: "name", Type: "text"},
		{Name: "created_at", Type: "timestamp"},
		{Name: "updated_at", Type: "timestamp"},
	}}
}

func countWhere(t *testing.T, sqlDB *sql.DB, where string) int {
	t.Helper()
	var n int
	if err := sqlDB.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM booking WHERE "+where).Scan(&n); err != nil {
		t.Fatalf("count where %s: %v", where, err)
	}
	return n
}

// TestTwoNowDefaultsInARowOnAnExistingTable is the consumer's migration: a
// table that already has created_at and updated_at gets a "now" default on
// each, one step after the other. On SQLite each step rebuilds the table, and
// the second rebuild must carry the first column's expression default along.
func TestTwoNowDefaultsInARowOnAnExistingTable(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	applyExactSteps(t, sqlDB, dialect, eventsTable())
	execExact(t, sqlDB, "INSERT INTO booking (id, name, created_at, updated_at) VALUES (1, 'old', '2020-01-02 03:04:05', '2020-01-02 03:04:06')")
	execExact(t, sqlDB, "INSERT INTO booking (id, name, created_at, updated_at) VALUES (2, 'older', '2019-01-02 03:04:05', NULL)")

	applyExactSteps(t, sqlDB, dialect,
		AlterColumnDefault{Table: "booking", Column: "created_at", DefaultKind: "now"},
		AlterColumnDefault{Table: "booking", Column: "updated_at", DefaultKind: "now"},
	)

	if n := countWhere(t, sqlDB, "id IN (1, 2)"); n != 2 {
		t.Fatalf("existing rows = %d, want both kept", n)
	}
	if n := countWhere(t, sqlDB, "id = 1 AND name = 'old' AND updated_at IS NOT NULL"); n != 1 {
		t.Fatal("row 1 lost its data across the rebuilds")
	}
	if n := countWhere(t, sqlDB, "id = 2 AND updated_at IS NULL"); n != 1 {
		t.Fatal("row 2's NULL was replaced by a default during the rebuild")
	}
	execExact(t, sqlDB, "INSERT INTO booking (id, name) VALUES (3, 'new')")
	if n := countWhere(t, sqlDB, "id = 3 AND created_at IS NOT NULL AND updated_at IS NOT NULL"); n != 1 {
		t.Fatal("a row inserted without timestamps did not get both defaults: the first column's default was lost")
	}

	// Down: the defaults come off again, in the reverse order.
	applyExactSteps(t, sqlDB, dialect,
		AlterColumnDefault{Table: "booking", Column: "updated_at"},
		AlterColumnDefault{Table: "booking", Column: "created_at"},
	)
	execExact(t, sqlDB, "INSERT INTO booking (id, name) VALUES (4, 'after')")
	if n := countWhere(t, sqlDB, "id = 4 AND created_at IS NULL AND updated_at IS NULL"); n != 1 {
		t.Fatal("a default survived the step that removes it")
	}
	if n := countWhere(t, sqlDB, "id IN (1, 2, 3)"); n != 3 {
		t.Fatal("rows were lost on the way down")
	}
}

// TestNowDefaultSurvivesEveryOtherRebuild checks that the steps which rebuild
// a SQLite table for another reason keep an expression default they did not
// touch.
func TestNowDefaultSurvivesEveryOtherRebuild(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	applyExactSteps(t, sqlDB, dialect, CreateTable{Table: "booking", Columns: []Column{
		{Name: "id", Type: "integer", PrimaryKey: true},
		{Name: "name", Type: "text"},
		{Name: "note", Type: "text"},
		{Name: "created_at", Type: "timestamp", DefaultKind: "now"},
	}})
	steps := []Step{
		AlterColumnNotNull{Table: "booking", Column: "name", NotNull: true, DefaultKind: "", DefaultValue: ""},
		AlterColumnNotNull{Table: "booking", Column: "name"},
		AlterColumnDefault{Table: "booking", Column: "note", DefaultKind: "string", DefaultValue: "n"},
		AlterColumnType{Table: "booking", Column: "name", From: "text", To: "varchar", ToLength: 40},
		AddColumn{Table: "booking", Column: Column{Name: "extra", Type: "text"}},
		AlterColumnNotNull{Table: "booking", Column: "extra"},
		DropColumn{Table: "booking", Column: "note"},
	}
	for _, step := range steps {
		applyExactSteps(t, sqlDB, dialect, step)
		execExact(t, sqlDB, "DELETE FROM booking")
		execExact(t, sqlDB, "INSERT INTO booking (id, name) VALUES (1, 'x')")
		if n := countWhere(t, sqlDB, "created_at IS NOT NULL"); n != 1 {
			t.Fatalf("after %T the created_at default is gone", step)
		}
	}
}

func TestNaiveNowDefaultsInARow(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	applyExactSteps(t, sqlDB, dialect, CreateTable{Table: "booking", Columns: []Column{
		{Name: "id", Type: "integer", PrimaryKey: true},
		{Name: "created_at", Type: "timestamp", Naive: true},
		{Name: "updated_at", Type: "timestamp", Naive: true},
	}})
	applyExactSteps(t, sqlDB, dialect,
		AlterColumnDefault{Table: "booking", Column: "created_at", DefaultKind: "now_naive"},
		AlterColumnDefault{Table: "booking", Column: "updated_at", DefaultKind: "now_naive"},
	)
	execExact(t, sqlDB, "INSERT INTO booking (id) VALUES (1)")
	if n := countWhere(t, sqlDB, "created_at IS NOT NULL AND updated_at IS NOT NULL"); n != 1 {
		t.Fatal("a naive now default was lost by the second rebuild")
	}
}

func TestSQLiteDefaultClauseParenthesizesExpressionsOnly(t *testing.T) {
	testdb.SQLiteOnly(t, "pure string function")
	cases := []struct{ reported, want string }{
		// What PRAGMA table_info reports for an expression: no outer parentheses.
		{"strftime('%Y-%m-%d %H:%M:%f','now')", "(strftime('%Y-%m-%d %H:%M:%f','now'))"},
		{"1+2", "(1+2)"},
		{"'a'||'b'", "('a'||'b')"},
		// Literals and keywords are written as they are.
		{"5", "5"},
		{"-5", "-5"},
		{"+5", "+5"},
		{"1.5", "1.5"},
		{"'x'", "'x'"},
		{"'it''s'", "'it''s'"},
		{"''", "''"},
		{"NULL", "NULL"},
		{"null", "null"},
		{"TRUE", "TRUE"},
		{"FALSE", "FALSE"},
		{"CURRENT_TIMESTAMP", "CURRENT_TIMESTAMP"},
		{"current_date", "current_date"},
		{"CURRENT_TIME", "CURRENT_TIME"},
		{"x'ABcd'", "x'ABcd'"},
		{"X'00'", "X'00'"},
	}
	for _, c := range cases {
		if got := sqliteDefaultClause(c.reported); got != c.want {
			t.Errorf("sqliteDefaultClause(%q) = %q, want %q", c.reported, got, c.want)
		}
	}
}
