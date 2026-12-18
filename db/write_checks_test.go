package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

type checkedParent struct {
	ID   int64 `tango:"pk"`
	Name string
}

type checkedRow struct {
	ID       int64         `tango:"pk"`
	ParentID int64         `tango:"fk=checkedParent"`
	Title    string        `tango:"varchar=5"`
	Body     string        `tango:"json"`
	Amount   model.Decimal `tango:"decimal=5:2"`
}

// validRow is a row every write check accepts, for a parent that exists.
func validRow(parentID int64) checkedRow {
	return checkedRow{ParentID: parentID, Title: "ok", Body: `{"a":1}`, Amount: model.MustDecimal("1.50")}
}

// TestEveryWritePathRunsEveryWriteCheck guards the paths agreeing: a new
// check added to one write path and not another would let a bad value in
// through the path that was missed.
func TestEveryWritePathRunsEveryWriteCheck(t *testing.T) {
	sqlDB, dialect, registry := openTables(t, checkedParent{}, checkedRow{})
	store := db.NewStore(sqlDB, dialect)
	store.UseModels(registry)
	meta, _ := registry.Get("checkedRow")
	parentMeta, _ := registry.Get("checkedParent")
	ctx := context.Background()

	parent := checkedParent{}
	if err := store.Create(ctx, parentMeta, &parent); err != nil {
		t.Fatal(err)
	}
	stored := validRow(parent.ID)
	if err := store.Create(ctx, meta, &stored); err != nil {
		t.Fatalf("a valid row was refused: %v", err)
	}

	breakers := []struct {
		name string
		want error
		bad  func(*checkedRow)
	}{
		{"too long", db.ErrValueTooLong, func(r *checkedRow) { r.Title = strings.Repeat("a", 6) }},
		{"invalid JSON", db.ErrInvalidJSON, func(r *checkedRow) { r.Body = "{not json" }},
		{"decimal out of range", db.ErrDecimalOutOfRange, func(r *checkedRow) { r.Amount = model.MustDecimal("123456.00") }},
		{"missing parent", db.ErrInvalidForeignKey, func(r *checkedRow) { r.ParentID = 9999 }},
	}
	paths := []struct {
		name  string
		write func(checkedRow) error
	}{
		{"Create", func(r checkedRow) error { return store.Create(ctx, meta, &r) }},
		{"Update", func(r checkedRow) error { r.ID = stored.ID; return store.Update(ctx, meta, &r) }},
		{"Upsert", func(r checkedRow) error { r.ID = stored.ID; return store.Upsert(ctx, meta, &r, []string{"ID"}) }},
		{"CreateMany", func(r checkedRow) error { return store.CreateMany(ctx, meta, []checkedRow{r}) }},
	}
	for _, path := range paths {
		for _, breaker := range breakers {
			t.Run(path.name+"/"+breaker.name, func(t *testing.T) {
				row := validRow(parent.ID)
				breaker.bad(&row)
				if err := path.write(row); !errors.Is(err, breaker.want) {
					t.Fatalf("%s error = %v, want %v", path.name, err, breaker.want)
				}
			})
		}
	}
}
