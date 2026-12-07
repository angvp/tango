package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

// legacyInvoice maps a table an older tool created, not tanGO: its amount is
// a hand-written DECIMAL(12,2) (NUMERIC on SQLite and PostgreSQL).
type legacyInvoice struct {
	ID     int64         `tango:"pk"`
	Amount model.Decimal `tango:"decimal=12:2,notnull,default=0"`
}

// TestADecimalFieldAdoptsALegacyDecimalColumnOnEveryDialect creates the table
// with raw DDL, writes rows with raw SQL, and then reads, sums, compares and
// writes them through the Store.
func TestADecimalFieldAdoptsALegacyDecimalColumnOnEveryDialect(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	ctx := context.Background()
	columnType := "NUMERIC(12,2)"
	if dialect == db.MySQL {
		columnType = "DECIMAL(12,2)"
	}
	idColumn := map[db.Dialect]string{
		db.SQLite:   "id INTEGER PRIMARY KEY",
		db.Postgres: "id BIGSERIAL PRIMARY KEY",
		db.MySQL:    "id BIGINT AUTO_INCREMENT PRIMARY KEY",
	}[dialect]
	if _, err := sqlDB.Exec("CREATE TABLE legacy_invoice (" + idColumn + ", amount " + columnType + " NOT NULL DEFAULT 0)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = sqlDB.Exec("DROP TABLE legacy_invoice") })
	if _, err := sqlDB.Exec("INSERT INTO legacy_invoice (amount) VALUES (1234567890.12), (0.10), (0.20), (-3.5)"); err != nil {
		t.Fatal(err)
	}

	meta := registerModel(t, legacyInvoice{})
	store := db.NewStore(sqlDB, dialect)
	var rows []legacyInvoice
	if err := store.List(ctx, meta, db.Query{OrderBy: []string{"ID"}}, &rows); err != nil {
		t.Fatal(err)
	}
	want := []string{"1234567890.12", "0.1", "0.2", "-3.5"}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v", rows)
	}
	for i, row := range rows {
		if !row.Amount.Equal(model.MustDecimal(want[i])) {
			t.Errorf("row %d = %s, want %s", i, row.Amount, want[i])
		}
	}
	total, err := store.SumDecimal(ctx, meta, "Amount", db.Query{})
	if err != nil || total.String() != "1234567886.92" {
		t.Errorf("SumDecimal = %v, %v; want 1234567886.92", total, err)
	}
	var small []legacyInvoice
	if err := store.List(ctx, meta, db.Query{Where: []db.Condition{{Field: "Amount", Op: db.OpLte, Value: model.MustDecimal("0.2")}}}, &small); err != nil || len(small) != 3 {
		t.Errorf("Amount <= 0.2: %d rows, %v; want 3", len(small), err)
	}

	row := legacyInvoice{Amount: model.MustDecimal("9999999999.99")}
	if err := store.Create(ctx, meta, &row); err != nil {
		t.Fatalf("create at the column's limit: %v", err)
	}
	var stored string
	if err := sqlDB.QueryRow(bind(dialect, "SELECT CAST(amount AS CHAR(20)) FROM legacy_invoice WHERE id = ?"), row.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(stored) != "9999999999.99" { // CHAR pads on PostgreSQL
		t.Errorf("stored = %q, want 9999999999.99", stored)
	}
	row.ID = 0
	row.Amount = model.MustDecimal("10000000000.00")
	if err := store.Create(ctx, meta, &row); !errors.Is(err, db.ErrDecimalOutOfRange) {
		t.Errorf("one digit too many: err = %v, want ErrDecimalOutOfRange", err)
	}
}
