package migration

import (
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

type decimalRecord struct {
	ID    int64         `tango:"pk"`
	Price model.Decimal `tango:"decimal=10:2,notnull,default=0"`
}

func TestDecimalColumnCarriesItsSizeAndRendersPerDialect(t *testing.T) {
	registry := model.NewRegistry()
	if err := registry.Register(decimalRecord{}); err != nil {
		t.Fatal(err)
	}
	migrations, err := Diff(registry.All(), SchemaState{})
	if err != nil {
		t.Fatal(err)
	}
	var column Column
	for _, step := range migrations[0].Up {
		if create, ok := step.(CreateTable); ok {
			for _, c := range create.Columns {
				if c.Name == "price" {
					column = c
				}
			}
		}
	}
	if column.Type != "decimal" || column.Precision != 10 || column.Scale != 2 || !column.NotNull || column.DefaultKind != "integer" {
		t.Fatalf("price column = %+v", column)
	}
	for dialect, want := range map[db.Dialect]string{db.SQLite: "NUMERIC(10,2)", db.Postgres: "NUMERIC(10,2)", db.MySQL: "DECIMAL(10,2)"} {
		if got := columnTypeSQL(dialect, column); got != want {
			t.Errorf("dialect %d: %q, want %q", dialect, got, want)
		}
	}
}

func TestDecimalSizeIsValidatedAndOnlyOnDecimalColumns(t *testing.T) {
	for name, c := range map[string]Column{
		"no size":        {Name: "p", Type: "decimal"},
		"too big":        {Name: "p", Type: "decimal", Precision: 19},
		"scale over":     {Name: "p", Type: "decimal", Precision: 4, Scale: 5},
		"on text":        {Name: "p", Type: "text", Precision: 4},
		"on integer":     {Name: "p", Type: "integer", Scale: 1},
		"string default": {Name: "p", Type: "decimal", Precision: 4, DefaultKind: "string", DefaultValue: "x"},
	} {
		if err := validateColumn("t", c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := validateColumn("t", Column{Name: "p", Type: "decimal", Precision: 18, Scale: 18}); err != nil {
		t.Errorf("(18,18) refused: %v", err)
	}
}

func TestChangingADecimalSizeIsANarrowingStep(t *testing.T) {
	registry := model.NewRegistry()
	if err := registry.Register(decimalRecord{}); err != nil {
		t.Fatal(err)
	}
	state := SchemaState{Tables: map[string]TableState{"decimal_record": {Columns: []ColumnState{
		{Name: "id", Type: "integer", PrimaryKey: true},
		{Name: "price", Type: "decimal", Precision: 12, Scale: 2, NotNull: true, DefaultKind: "integer", DefaultValue: "0"},
	}}}}
	migrations, err := Diff(registry.All(), state)
	if err != nil || len(migrations) != 1 || len(migrations[0].Up) != 1 {
		t.Fatalf("Diff = %#v, %v", migrations, err)
	}
	step, ok := migrations[0].Up[0].(AlterColumnType)
	if !ok || step.FromPrecision != 12 || step.ToPrecision != 10 || step.ToScale != 2 || !migrations[0].Reversible {
		t.Errorf("step = %#v", migrations[0])
	}
}
