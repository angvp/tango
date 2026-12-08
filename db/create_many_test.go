package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/angvp/tango/db"
)

func TestCreateManyPastOneStatementsParameterLimit(t *testing.T) {
	when := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	clock := &ticker{now: when}
	store, metas, dialect := upsertStoreOn(t, clock)
	// 6 columns a row: 12,000 rows need 72,000 parameters, past PostgreSQL's
	// 65,535 and SQLite's 32,766. MySQL inserts row by row, so fewer do.
	count := 12000
	if dialect == db.MySQL {
		count = 300
	}
	lines := make([]cartLine, count)
	for i := range lines {
		lines[i] = cartLine{CartID: int64(i / 10), BookID: int64(i % 10), Quantity: int64(i)}
	}
	if err := store.CreateMany(context.Background(), metas["cart"], lines); err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for i, line := range lines {
		if line.ID == 0 || seen[line.ID] {
			t.Fatalf("row %d: primary key %d missing or repeated", i, line.ID)
		}
		seen[line.ID] = true
		if !line.CreatedAt.Equal(when) || !line.UpdatedAt.Equal(when) {
			t.Fatalf("row %d: created %v updated %v", i, line.CreatedAt, line.UpdatedAt)
		}
	}
	for _, i := range []int{0, count / 2, count - 1} {
		var read cartLine
		if err := store.Get(context.Background(), metas["cart"], lines[i].ID, &read); err != nil {
			t.Fatal(err)
		}
		if read.Quantity != int64(i) {
			t.Fatalf("row %d: primary key %d holds quantity %d; keys are out of input order", i, lines[i].ID, read.Quantity)
		}
	}
}

func TestCreateManyIsAllOrNothing(t *testing.T) {
	store, metas := upsertStore(t, &ticker{now: time.Now()})
	ctx := context.Background()
	rows := []skuItem{{SKU: "A"}, {SKU: "B"}, {SKU: "much too long"}, {SKU: "C"}}
	var tooLong *db.ValueTooLongError
	if err := store.CreateMany(ctx, metas["sku"], rows); !errors.As(err, &tooLong) {
		t.Fatalf("error = %v, want *ValueTooLongError", err)
	}
	duplicates := []skuItem{{SKU: "A"}, {SKU: "B"}, {SKU: "A"}}
	if err := store.CreateMany(ctx, metas["sku"], duplicates); !db.IsUniqueConstraintViolation(err) {
		t.Fatalf("error = %v, want a unique violation", err)
	}
	var stored []skuItem
	if err := store.List(ctx, metas["sku"], db.Query{}, &stored); err != nil || len(stored) != 0 {
		t.Fatalf("%d rows stored (err %v), want none", len(stored), err)
	}
}

func TestCreateManyWithExplicitKeysAndAPointer(t *testing.T) {
	store, metas := upsertStore(t, &ticker{now: time.Now()})
	ctx := context.Background()
	rows := []counterRow{{ID: 70, Hits: 1}, {Hits: 2}}
	if err := store.CreateMany(ctx, metas["counter"], &rows); err != nil {
		t.Fatal(err)
	}
	if rows[0].ID != 70 || rows[1].ID <= 70 {
		t.Fatalf("keys %d and %d", rows[0].ID, rows[1].ID)
	}
	if err := store.CreateMany(ctx, metas["counter"], []counterRow{}); err != nil {
		t.Fatalf("an empty slice: %v", err)
	}
	if err := store.CreateMany(ctx, metas["counter"], counterRow{}); err == nil {
		t.Fatal("a struct was accepted")
	}
	if err := store.CreateMany(ctx, metas["sku"], []counterRow{{Hits: 1}}); err == nil {
		t.Fatal("mismatched struct slice was accepted")
	}
}
