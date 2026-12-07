package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

// Every typed read gives a decimal at its column's scale, so the same stored
// value has one text form on every dialect: SQLite hands back 0.1 for 0.10.
func TestDecimalsReadBackAtTheColumnScale(t *testing.T) {
	store, meta := seedTickets(t)
	var rows []ticket
	if err := store.List(context.Background(), meta, db.Query{OrderBy: []string{"ID"}}, &rows); err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"19.99", "0.125"}, {"0.10", "0.200"}, {"0.20", "0.000"}, {"-5.00", "0.000"}, {"12345678.90", "0.000"}}
	for i, row := range rows {
		if row.Price.String() != want[i][0] || row.Fee.String() != want[i][1] {
			t.Errorf("row %d = price %s fee %s, want %s and %s", i, row.Price, row.Fee, want[i][0], want[i][1])
		}
	}
	var one ticket
	if err := store.Get(context.Background(), meta, rows[2].ID, &one); err != nil || one.Price.String() != "0.20" {
		t.Errorf("Get price = %s, %v; want 0.20", one.Price, err)
	}
}

type ledgerLine struct {
	ID     int           `tango:"pk"`
	Amount model.Decimal `tango:"decimal=15:2"`
}

// Fifteen-digit amounts add past what a float holds exactly (2^53); the sum
// is still exact to the cent on every dialect.
func TestSumDecimalIsExactPastFloatPrecision(t *testing.T) {
	sqlDB, dialect, registry := openTables(t, ledgerLine{})
	store := db.NewStore(sqlDB, dialect)
	meta := metaFor(t, registry, ledgerLine{})
	ctx := context.Background()
	amounts := []string{"0.01", "-0.03"}
	for range 1000 {
		amounts = append(amounts, "9999999999999.99")
	}
	err := store.InTx(ctx, func(tx *db.Store) error {
		for _, amount := range amounts {
			if err := tx.Create(ctx, meta, &ledgerLine{Amount: model.MustDecimal(amount)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	total, err := store.SumDecimal(ctx, meta, "Amount", db.Query{})
	if err != nil || total.String() != "9999999999999989.98" {
		t.Fatalf("SumDecimal = %s, %v; want 9999999999999989.98", total, err)
	}
	groups, err := store.GroupBy(ctx, meta, "ID", "Amount", db.Query{Where: []db.Condition{{Field: "ID", Op: db.OpGte, Value: 3}, {Field: "ID", Op: db.OpLte, Value: 5}}})
	if err != nil || len(groups) != 3 || groups[0].DecimalSum.String() != "9999999999999.99" {
		t.Fatalf("GroupBy = %+v, %v", groups, err)
	}
	empty, err := store.SumDecimal(ctx, meta, "Amount", db.Query{Where: []db.Condition{{Field: "ID", Op: db.OpEq, Value: -1}}})
	if err != nil || empty.String() != "0.00" {
		t.Errorf("SumDecimal of no rows = %s, %v; want 0.00", empty, err)
	}
}

type wideAmount struct {
	ID     int64         `tango:"pk"`
	Amount model.Decimal `tango:"decimal=18:2"`
}

// SQLite keeps a NUMERIC value as a float, exact only to 15 significant
// digits, so on SQLite the store refuses a value with more digits rather than
// corrupt it. A table made by hand can still declare a wider column.
func TestSQLiteRefusesADecimalItCannotHoldExactly(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	if dialect != db.SQLite {
		t.Skip("SQLite only")
	}
	if _, err := sqlDB.Exec("CREATE TABLE wide_amount (id INTEGER PRIMARY KEY, amount NUMERIC(18,2))"); err != nil {
		t.Fatal(err)
	}
	registry := registerModels(t, wideAmount{})
	store := db.NewStore(sqlDB, dialect)
	meta := metaFor(t, registry, wideAmount{})
	ctx := context.Background()
	if err := store.Create(ctx, meta, &wideAmount{Amount: model.MustDecimal("9999999999999.99")}); err != nil {
		t.Fatalf("15 digits: %v", err)
	}
	err := store.Create(ctx, meta, &wideAmount{Amount: model.MustDecimal("999999999999999.99")})
	if !errors.Is(err, db.ErrDecimalOutOfRange) {
		t.Fatalf("17 digits error = %v, want ErrDecimalOutOfRange", err)
	}
	row := wideAmount{ID: 1, Amount: model.MustDecimal("1234567890123456.78")}
	if err := store.Update(ctx, meta, &row); !errors.Is(err, db.ErrDecimalOutOfRange) {
		t.Fatalf("Update with 18 digits error = %v, want ErrDecimalOutOfRange", err)
	}
}
