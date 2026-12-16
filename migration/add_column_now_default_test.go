package migration

import (
	"testing"

	"github.com/angvp/tango/testdb"
)

// TestAddColumnWithNowDefaultOnAnExistingTable adds an updated_at column with
// a "now" default to a table that already holds rows. SQLite refuses a
// non-constant default in ALTER TABLE ADD COLUMN, so it rebuilds the table.
func TestAddColumnWithNowDefaultOnAnExistingTable(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	applyExactSteps(t, sqlDB, dialect, CreateTable{Table: "booking", Columns: []Column{
		{Name: "id", Type: "integer", PrimaryKey: true},
		{Name: "name", Type: "text"},
	}})
	execExact(t, sqlDB, "INSERT INTO booking (id, name) VALUES (1, 'old')")

	applyExactSteps(t, sqlDB, dialect,
		AddColumn{Table: "booking", Column: Column{Name: "updated_at", Type: "timestamp", DefaultKind: "now"}},
	)

	if n := countWhere(t, sqlDB, "id = 1 AND name = 'old' AND updated_at IS NOT NULL"); n != 1 {
		t.Fatal("the existing row lost data or did not get the default")
	}
	execExact(t, sqlDB, "INSERT INTO booking (id, name) VALUES (2, 'new')")
	if n := countWhere(t, sqlDB, "id = 2 AND updated_at IS NOT NULL"); n != 1 {
		t.Fatal("a row inserted without the column did not get the default")
	}
}
