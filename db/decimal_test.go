package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

type ticket struct {
	ID       int           `tango:"pk"`
	EventID  int           `tango:"index"`
	Price    model.Decimal `tango:"decimal=10:2,notnull,default=0"`
	Fee      model.Decimal `tango:"decimal=6:3"`
	Quantity int
}

func seedTickets(t *testing.T) (*db.Store, model.ModelMeta) {
	t.Helper()
	sqlDB, dialect, registry := openTables(t, ticket{})
	store := db.NewStore(sqlDB, dialect)
	store.UseModels(registry)
	meta := metaFor(t, registry, ticket{})
	ctx := context.Background()
	for _, row := range []ticket{
		{EventID: 1, Price: model.MustDecimal("19.99"), Fee: model.MustDecimal("0.125"), Quantity: 1},
		{EventID: 1, Price: model.MustDecimal("0.1"), Fee: model.MustDecimal("0.2"), Quantity: 1},
		{EventID: 1, Price: model.MustDecimal("0.2"), Quantity: 1},
		{EventID: 2, Price: model.MustDecimal("-5"), Quantity: 1},
		{EventID: 2, Price: model.MustDecimal("12345678.90"), Quantity: 1},
	} {
		row := row
		if err := store.Create(ctx, meta, &row); err != nil {
			t.Fatalf("Create %v: %v", row.Price, err)
		}
	}
	return store, meta
}

func TestDecimalRoundTripsExactly(t *testing.T) {
	store, meta := seedTickets(t)
	var rows []ticket
	if err := store.List(context.Background(), meta, db.Query{OrderBy: []string{"ID"}}, &rows); err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"19.99", "0.125"}, {"0.1", "0.2"}, {"0.2", "0"}, {"-5", "0"}, {"12345678.9", "0"}}
	for i, row := range rows {
		if !row.Price.Equal(model.MustDecimal(want[i][0])) || !row.Fee.Equal(model.MustDecimal(want[i][1])) {
			t.Errorf("row %d = price %s fee %s, want %s and %s", i, row.Price, row.Fee, want[i][0], want[i][1])
		}
	}
}

func TestDecimalComparesAndOrdersByValue(t *testing.T) {
	store, meta := seedTickets(t)
	ctx := context.Background()
	var cheap []ticket
	err := store.List(ctx, meta, db.Query{
		Where:   []db.Condition{{Field: "Price", Op: db.OpLt, Value: model.MustDecimal("1")}},
		OrderBy: []string{"Price"},
	}, &cheap)
	if err != nil || len(cheap) != 3 || !cheap[0].Price.Equal(model.MustDecimal("-5")) || !cheap[2].Price.Equal(model.MustDecimal("0.2")) {
		t.Fatalf("cheap = %+v, %v", cheap, err)
	}
	var exact []ticket
	if err := store.List(ctx, meta, db.Query{Where: []db.Condition{{Field: "Price", Op: db.OpEq, Value: model.MustDecimal("19.990")}}}, &exact); err != nil || len(exact) != 1 {
		t.Errorf("equal at another scale = %+v, %v", exact, err)
	}
}

func TestDecimalIsRefusedWhenItDoesNotFitTheColumn(t *testing.T) {
	store, meta := seedTickets(t)
	ctx := context.Background()
	for name, price := range map[string]string{
		"too many places": "1.001", "too many digits": "123456789.00", "negative too many": "-123456789", "rounds up": "0.005",
	} {
		row := ticket{Price: model.MustDecimal(price)}
		err := store.Create(ctx, meta, &row)
		var rangeErr *db.DecimalRangeError
		if !errors.Is(err, db.ErrDecimalOutOfRange) || !errors.As(err, &rangeErr) || rangeErr.Field != "Price" {
			t.Errorf("%s (%s): err = %v", name, price, err)
		}
	}
	row := ticket{Price: model.MustDecimal("1.50")}
	if err := store.Create(ctx, meta, &row); err != nil {
		t.Errorf("1.50 into scale 2: %v", err)
	}
	row.Price = model.MustDecimal("2.001")
	if err := store.Update(ctx, meta, &row); !errors.Is(err, db.ErrDecimalOutOfRange) {
		t.Errorf("Update err = %v", err)
	}
}

func TestSumDecimalAndGroupByAreExact(t *testing.T) {
	store, meta := seedTickets(t)
	ctx := context.Background()
	total, err := store.SumDecimal(ctx, meta, "Price", db.Query{Where: []db.Condition{{Field: "EventID", Op: db.OpEq, Value: 1}}})
	if err != nil || total.String() != "20.29" { // 19.99 + 0.1 + 0.2, scale 2
		t.Errorf("SumDecimal = %v, %v", total, err)
	}
	none, err := store.SumDecimal(ctx, meta, "Price", db.Query{Where: []db.Condition{{Field: "EventID", Op: db.OpEq, Value: 9}}})
	if err != nil || !none.IsZero() || none.Scale() != 2 {
		t.Errorf("SumDecimal over nothing = %v scale %d, %v", none, none.Scale(), err)
	}
	groups, err := store.GroupBy(ctx, meta, "EventID", "Price", db.Query{})
	if err != nil || len(groups) != 2 || groups[0].DecimalSum.String() != "20.29" || groups[1].DecimalSum.String() != "12345673.90" || groups[0].Count != 3 {
		t.Errorf("GroupBy = %+v, %v", groups, err)
	}
	if _, err := store.Sum(ctx, meta, "Price", db.Query{}); !errors.Is(err, db.ErrInvalidQuery) {
		t.Errorf("Sum over a decimal err = %v, want ErrInvalidQuery", err)
	}
	if _, err := store.SumDecimal(ctx, meta, "Quantity", db.Query{}); !errors.Is(err, db.ErrInvalidQuery) {
		t.Errorf("SumDecimal over an int err = %v", err)
	}
}

func TestZeroDecimalIsStoredAsZeroNotNull(t *testing.T) {
	store, meta := seedTickets(t)
	var rows []ticket
	if err := store.List(context.Background(), meta, db.Query{Where: []db.Condition{{Field: "Fee", Op: db.OpEq, Value: model.MustDecimal("0")}}}, &rows); err != nil || len(rows) != 3 {
		t.Errorf("rows with fee 0 = %d, %v; want the three that left Fee unset", len(rows), err)
	}
}

// TestDecimalColumnIsDeclaredWithItsSizeOnEveryDialect reads the declared type
// from the catalog: a value check cannot see a column of the wrong type.
func TestDecimalColumnIsDeclaredWithItsSizeOnEveryDialect(t *testing.T) {
	sqlDB, dialect, _ := openTables(t, ticket{})
	var query, want string
	switch dialect {
	case db.Postgres:
		query = "SELECT data_type || '(' || numeric_precision || ',' || numeric_scale || ')' FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'ticket' AND column_name = 'price'"
		want = "numeric(10,2)"
	case db.MySQL:
		query = "SELECT CONCAT(DATA_TYPE, '(', NUMERIC_PRECISION, ',', NUMERIC_SCALE, ')') FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'ticket' AND column_name = 'price'"
		want = "decimal(10,2)"
	default:
		query = "SELECT type FROM pragma_table_info('ticket') WHERE name = 'price'"
		want = "NUMERIC(10,2)"
	}
	var declared string
	if err := sqlDB.QueryRow(query).Scan(&declared); err != nil {
		t.Fatalf("read the declared type: %v", err)
	}
	if !strings.EqualFold(declared, want) {
		t.Errorf("price is declared %q, want %s", declared, want)
	}
}
