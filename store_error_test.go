package tango_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/migrationtest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

type storeErrShelf struct {
	ID   int64  `tango:"pk"`
	Name string `tango:"varchar=5,unique"`
}

type storeErrItem struct {
	ID      int64  `tango:"pk"`
	ShelfID int64  `tango:"fk=storeErrShelf"`
	Slot    int64  ``
	Notes   string `tango:"json"`
}

type storeErrTables struct {
	store *db.Store
	shelf model.ModelMeta
	item  model.ModelMeta
}

func openStoreErrTables(t *testing.T) storeErrTables {
	t.Helper()
	registry := model.NewRegistry()
	if err := registry.Register(storeErrShelf{}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(storeErrItem{}, model.Unique("ShelfID", "Slot")); err != nil {
		t.Fatal(err)
	}
	sqlDB, dialect := testdb.Open(t)
	migrationtest.Apply(t, sqlDB, dialect, registry.All())
	store := db.NewStore(sqlDB, dialect)
	store.UseModels(registry)
	shelf, _ := registry.Get("storeErrShelf")
	item, _ := registry.Get("storeErrItem")
	return storeErrTables{store: store, shelf: shelf, item: item}
}

// StoreError turns the Store's write errors into status errors, on every
// dialect, from errors the Store really returns.
func TestStoreErrorMapsRealStoreErrors(t *testing.T) {
	tables := openStoreErrTables(t)
	ctx := context.Background()
	if err := tables.store.Create(ctx, tables.shelf, &storeErrShelf{Name: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := tables.store.Create(ctx, tables.item, &storeErrItem{ShelfID: 1, Slot: 1, Notes: "{}"}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		write      func() error
		wantStatus int
		wantCode   string
		wantField  string
	}{
		{name: "not found", write: func() error { var s storeErrShelf; return tables.store.Get(ctx, tables.shelf, int64(99), &s) }, wantStatus: 404, wantCode: "not_found"},
		{name: "value too long", write: func() error { return tables.store.Create(ctx, tables.shelf, &storeErrShelf{Name: "toolong"}) }, wantStatus: 422, wantCode: "value_too_long", wantField: "Name"},
		{name: "invalid JSON", write: func() error {
			return tables.store.Create(ctx, tables.item, &storeErrItem{ShelfID: 1, Slot: 2, Notes: "{"})
		}, wantStatus: 422, wantCode: "invalid_json", wantField: "Notes"},
		{name: "invalid foreign key", write: func() error {
			return tables.store.Create(ctx, tables.item, &storeErrItem{ShelfID: 42, Slot: 3, Notes: "{}"})
		}, wantStatus: 422, wantCode: "invalid_foreign_key"},
		{name: "single-column unique", write: func() error { return tables.store.Create(ctx, tables.shelf, &storeErrShelf{Name: "A"}) }, wantStatus: 409, wantCode: "unique"},
		{name: "composite unique", write: func() error {
			return tables.store.Create(ctx, tables.item, &storeErrItem{ShelfID: 1, Slot: 1, Notes: "{}"})
		}, wantStatus: 409, wantCode: "unique"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storeErr := tt.write()
			if storeErr == nil {
				t.Fatal("write succeeded")
			}
			var statusErr *tango.Error
			if !errors.As(tango.StoreError(storeErr), &statusErr) {
				t.Fatalf("StoreError(%v) is not a status error", storeErr)
			}
			if statusErr.Status != tt.wantStatus || statusErr.Code != tt.wantCode {
				t.Fatalf("got %d %q, want %d %q", statusErr.Status, statusErr.Code, tt.wantStatus, tt.wantCode)
			}
			if tt.wantField == "" && len(statusErr.Fields) != 0 {
				t.Fatalf("fields = %v, want none", statusErr.Fields)
			}
			if tt.wantField != "" && statusErr.Fields[tt.wantField] == "" {
				t.Fatalf("fields = %v, want %s", statusErr.Fields, tt.wantField)
			}
			if !errors.Is(statusErr, storeErr) {
				t.Fatal("the Store's error is not the cause")
			}
		})
	}
}

func TestStoreErrorMapsSentinels(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{fmt.Errorf("delete: %w", db.ErrHasDependents), http.StatusConflict, "has_dependents"},
		{&db.DecimalRangeError{Model: "Book", Field: "Price", Precision: 5, Scale: 2, Value: "1234.5"}, http.StatusUnprocessableEntity, "decimal_out_of_range"},
	}
	for _, tt := range tests {
		var statusErr *tango.Error
		if !errors.As(tango.StoreError(tt.err), &statusErr) || statusErr.Status != tt.wantStatus || statusErr.Code != tt.wantCode {
			t.Fatalf("StoreError(%v) = %+v, want %d %s", tt.err, statusErr, tt.wantStatus, tt.wantCode)
		}
	}
}

func TestStoreErrorPassesOtherErrorsThrough(t *testing.T) {
	if tango.StoreError(nil) != nil {
		t.Fatal("StoreError(nil) != nil")
	}
	other := errors.New("connection refused")
	if got := tango.StoreError(other); got != other {
		t.Fatalf("StoreError(other) = %v, want the same error", got)
	}
}
