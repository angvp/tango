package migration

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

func pricedModels(precision, scale int) []Model {
	return []Model{{App: "shop", Name: "item", Struct: "Item", Fields: map[string]string{"id": "ID", "price": "Price"}, Columns: []Column{
		idKey,
		{Name: "price", Type: "decimal", Precision: precision, Scale: scale, NotNull: true, DefaultKind: "integer", DefaultValue: "0"},
	}}}
}

func baseItems(models []Model) Migration {
	return Migration{App: "shop", Name: "0001_initial", Reversible: true,
		Up:   []Step{CreateTable{Table: "item", Columns: models[0].Columns}},
		Down: []Step{DropTable{Table: "item"}},
	}
}

func generatedItems(t *testing.T, base Migration, models []Model) Migration {
	t.Helper()
	state, err := Replay([]Migration{base})
	if err != nil {
		t.Fatal(err)
	}
	migrations, err := DiffModels(models, state)
	if err != nil || len(migrations) != 1 {
		t.Fatalf("DiffModels = %v, %v; want one migration", migrations, err)
	}
	migrations[0].Name = "0002_resize"
	return migrations[0]
}

func resize(fromP, fromS, toP, toS int) AlterColumnType {
	return AlterColumnType{Table: "item", Column: "price",
		From: "decimal", FromPrecision: fromP, FromScale: fromS,
		To: "decimal", ToPrecision: toP, ToScale: toS,
		DefaultKind: "integer", DefaultValue: "0"}
}

func TestDiffWidensADecimalIrreversiblyAndNarrowsItReversibly(t *testing.T) {
	base := baseItems(pricedModels(10, 2))
	widen := generatedItems(t, base, pricedModels(12, 4))
	if want := []Step{resize(10, 2, 12, 4)}; !reflect.DeepEqual(widen.Up, want) || widen.Down != nil || widen.Reversible {
		t.Errorf("widening = %#v", widen)
	}
	narrow := generatedItems(t, base, pricedModels(8, 1))
	if want := []Step{resize(10, 2, 8, 1)}; !reflect.DeepEqual(narrow.Up, want) || !narrow.Reversible || !reflect.DeepEqual(narrow.Down, []Step{resize(8, 1, 10, 2)}) {
		t.Errorf("narrowing = %#v", narrow)
	}
	// More places but fewer whole digits loses values both ways: a narrowing.
	mixed := generatedItems(t, base, pricedModels(10, 4))
	if !mixed.Reversible {
		t.Errorf("(10,2) to (10,4) drops whole digits, so it must be a checked, reversible narrowing: %#v", mixed)
	}
}

func TestDiffStillRefusesADecimalBecomingAnotherType(t *testing.T) {
	state, err := Replay([]Migration{baseItems(pricedModels(10, 2))})
	if err != nil {
		t.Fatal(err)
	}
	models := pricedModels(10, 2)
	models[0].Columns[1] = Column{Name: "price", Type: "integer", NotNull: true, DefaultKind: "integer", DefaultValue: "0"}
	_, err = DiffModels(models, state)
	if err == nil || !strings.Contains(err.Error(), "decimal") {
		t.Fatalf("decimal to integer err = %v", err)
	}
	// The refusal must point to a path that exists: there is no raw SQL
	// migration step, so it names the add, copy and remove sequence instead.
	if strings.Contains(err.Error(), "RunSQL") || !strings.Contains(err.Error(), "add a new field") {
		t.Errorf("decimal to integer err = %q, want the add, copy and remove path and no RunSQL", err)
	}
}

func TestADecimalResizeIsValidated(t *testing.T) {
	for name, s := range map[string]AlterColumnType{
		"no target size":       {Table: "t", Column: "c", From: "decimal", FromPrecision: 10, FromScale: 2, To: "decimal"},
		"too big":              {Table: "t", Column: "c", From: "decimal", FromPrecision: 10, FromScale: 2, To: "decimal", ToPrecision: 19},
		"size on another type": {Table: "t", Column: "c", From: "text", FromPrecision: 10, To: "text"},
	} {
		if err := validateAlterLengths(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// prices reads the price column. Each call's SQL differs (by stage), because
// pgx caches a prepared statement per text and PostgreSQL refuses to reuse
// one whose result type an ALTER changed.
func prices(t *testing.T, sqlDB *sql.DB, stage string) []string {
	t.Helper()
	rows, err := sqlDB.Query("SELECT price AS " + stage + " FROM item ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var d model.Decimal
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		normalized, err := d.Round(2) // compare values, not scales
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, normalized.String())
	}
	return got
}

func declaredDecimal(t *testing.T, sqlDB *sql.DB, dialect db.Dialect) string {
	t.Helper()
	query := "SELECT lower(type) FROM pragma_table_info('item') WHERE name = 'price'"
	switch dialect {
	case db.Postgres:
		query = "SELECT data_type || '(' || numeric_precision || ',' || numeric_scale || ')' FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'item' AND column_name = 'price'"
	case db.MySQL:
		query = "SELECT lower(column_type) FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'item' AND column_name = 'price'"
	}
	var got string
	if err := sqlDB.QueryRow(query).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return strings.Replace(got, "decimal", "numeric", 1)
}

func TestADecimalWidensAndNarrowsOnEveryDialect(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	base := baseItems(pricedModels(10, 2))
	if err := applyAll(t, sqlDB, dialect, base); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec("INSERT INTO item (price) VALUES (12345678.90), (-0.50), (0)"); err != nil {
		t.Fatal(err)
	}
	want := []string{"12345678.90", "-0.50", "0.00"}

	widen := generatedItems(t, base, pricedModels(14, 4))
	if err := applyAll(t, sqlDB, dialect, base, widen); err != nil {
		t.Fatalf("widen: %v", err)
	}
	if got := prices(t, sqlDB, "widened"); !reflect.DeepEqual(got, want) {
		t.Errorf("after widening = %v, want %v", got, want)
	}
	if got := declaredDecimal(t, sqlDB, dialect); got != "numeric(14,4)" {
		t.Errorf("declared after widening = %q", got)
	}

	// Back to (10,2): every value fits, so the checked narrowing applies.
	state, err := Replay([]Migration{base, widen})
	if err != nil {
		t.Fatal(err)
	}
	narrowing, err := DiffModels(pricedModels(10, 2), state)
	if err != nil || len(narrowing) != 1 {
		t.Fatalf("DiffModels = %v, %v", narrowing, err)
	}
	narrow := narrowing[0]
	narrow.Name = "0003_narrow"
	if err := applyAll(t, sqlDB, dialect, base, widen, narrow); err != nil {
		t.Fatalf("narrow: %v", err)
	}
	if got := prices(t, sqlDB, "narrowed"); !reflect.DeepEqual(got, want) {
		t.Errorf("after narrowing = %v, want %v", got, want)
	}
	if got := declaredDecimal(t, sqlDB, dialect); got != "numeric(10,2)" {
		t.Errorf("declared after narrowing = %q", got)
	}
	if err := RollbackLast(context.Background(), sqlDB, dialect, []Migration{base, widen, narrow}); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if got := declaredDecimal(t, sqlDB, dialect); got != "numeric(14,4)" {
		t.Errorf("declared after rollback = %q", got)
	}
}

func TestADecimalNarrowingRefusesToDropADigitBeforeAnyDDL(t *testing.T) {
	for name, target := range map[string][2]int{"fewer places": {10, 1}, "fewer whole digits": {6, 2}} {
		t.Run(name, func(t *testing.T) {
			sqlDB, dialect := testdb.Open(t)
			base := baseItems(pricedModels(10, 2))
			if err := applyAll(t, sqlDB, dialect, base); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.Exec("INSERT INTO item (price) VALUES (1.50), (12345.25), (2.00)"); err != nil {
				t.Fatal(err)
			}
			narrow := generatedItems(t, base, pricedModels(target[0], target[1]))
			err := applyAll(t, sqlDB, dialect, base, narrow)
			if err == nil {
				t.Fatal("a narrowing that drops a digit succeeded")
			}
			for _, want := range []string{"item.price", "id = 2", "decimal(10,2)"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			if got := prices(t, sqlDB, "refused"); !reflect.DeepEqual(got, []string{"1.50", "12345.25", "2.00"}) {
				t.Errorf("data after the failure = %v", got)
			}
			if got := declaredDecimal(t, sqlDB, dialect); got != "numeric(10,2)" {
				t.Errorf("declared after the failure = %q", got)
			}
		})
	}
}

// SQLite holds a decimal exactly only to db.MaxSQLiteDecimalPrecision digits,
// so a wider decimal column is refused there, before any DDL; the other
// dialects take it.
func TestSQLiteRefusesADecimalWiderThanItHoldsExactly(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	wide := baseItems(pricedModels(18, 2))
	err := applyAll(t, sqlDB, dialect, wide)
	if dialect != db.SQLite {
		if err != nil {
			t.Fatalf("decimal(18,2) on %v: %v", dialect, err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "item.price") || !strings.Contains(err.Error(), "15 digits") {
		t.Fatalf("error = %v, want a refusal naming item.price and the 15-digit limit", err)
	}
	var tables int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'item'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("item tables = %d, %v; want none created", tables, err)
	}

	base := baseItems(pricedModels(10, 2))
	if err := applyAll(t, sqlDB, dialect, base); err != nil {
		t.Fatal(err)
	}
	if err := applyAll(t, sqlDB, dialect, base, generatedItems(t, base, pricedModels(16, 2))); err == nil {
		t.Fatal("a resize to decimal(16,2) succeeded on SQLite")
	}
	if got := declaredDecimal(t, sqlDB, dialect); got != "numeric(10,2)" {
		t.Errorf("declared after the refusal = %q", got)
	}
	added := Migration{App: "shop", Name: "0002_add", Up: []Step{AddColumn{Table: "item", Column: Column{Name: "tax", Type: "decimal", Precision: 17, Scale: 2}}}}
	if err := applyAll(t, sqlDB, dialect, base, added); err == nil {
		t.Fatal("adding a decimal(17,2) column succeeded on SQLite")
	}
}
