package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

type stampedMeta struct{ meta model.ModelMeta }

type stamped struct {
	ID        int `tango:"pk"`
	Title     string
	CreatedAt time.Time `tango:"created"`
	UpdatedAt time.Time `tango:"updated"`
}

// ticker is a clock a test advances by hand.
type ticker struct{ now time.Time }

func (c *ticker) read() time.Time { return c.now }

func newStampedStore(t *testing.T, clock *ticker) (*db.Store, stampedMeta) {
	t.Helper()
	sqlDB, dialect, registry := openTables(t, stamped{})
	store := db.NewStore(sqlDB, dialect)
	store.UseClock(clock.read)
	return store, stampedMeta{meta: metaFor(t, registry, stamped{})}
}

func TestCreateFillsBothTimestampsWithOneInstant(t *testing.T) {
	clock := &ticker{now: time.Date(2026, 12, 6, 10, 30, 15, 123456789, time.FixedZone("x", 3600))}
	store, m := newStampedStore(t, clock)
	ctx := context.Background()

	row := stamped{Title: "hello"}
	if err := store.Create(ctx, m.meta, &row); err != nil {
		t.Fatalf("Create error = %v", err)
	}

	want := time.Date(2026, 12, 6, 9, 30, 15, 123456000, time.UTC)
	if !row.CreatedAt.Equal(want) || !row.UpdatedAt.Equal(want) {
		t.Fatalf("dest = created %v updated %v, want both %v (UTC, microseconds)", row.CreatedAt, row.UpdatedAt, want)
	}
	if row.CreatedAt.Location() != time.UTC {
		t.Errorf("created location = %v, want UTC", row.CreatedAt.Location())
	}

	var read stamped
	if err := store.Get(ctx, m.meta, row.ID, &read); err != nil {
		t.Fatalf("Get error = %v", err)
	}
	if !read.CreatedAt.Equal(want) || !read.UpdatedAt.Equal(want) {
		t.Errorf("stored created %v updated %v, want both %v", read.CreatedAt, read.UpdatedAt, want)
	}
}

func TestCreateKeepsHostSuppliedTimestamps(t *testing.T) {
	clock := &ticker{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	store, m := newStampedStore(t, clock)
	ctx := context.Background()

	imported := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	row := stamped{Title: "imported", CreatedAt: imported}
	if err := store.Create(ctx, m.meta, &row); err != nil {
		t.Fatalf("Create error = %v", err)
	}
	if !row.CreatedAt.Equal(imported) {
		t.Errorf("created = %v, want the host's %v", row.CreatedAt, imported)
	}
	if !row.UpdatedAt.Equal(clock.now) {
		t.Errorf("updated = %v, want the clock's %v", row.UpdatedAt, clock.now)
	}

	updatedAt := time.Date(2021, 5, 6, 7, 8, 9, 0, time.UTC)
	both := stamped{Title: "both", CreatedAt: imported, UpdatedAt: updatedAt}
	if err := store.Create(ctx, m.meta, &both); err != nil {
		t.Fatalf("Create error = %v", err)
	}
	if !both.CreatedAt.Equal(imported) || !both.UpdatedAt.Equal(updatedAt) {
		t.Errorf("dest = %v / %v, want the host's %v / %v", both.CreatedAt, both.UpdatedAt, imported, updatedAt)
	}
}

func TestUpdateChangesOnlyUpdatedAndNeverWritesCreated(t *testing.T) {
	clock := &ticker{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	store, m := newStampedStore(t, clock)
	ctx := context.Background()

	row := stamped{Title: "first"}
	if err := store.Create(ctx, m.meta, &row); err != nil {
		t.Fatalf("Create error = %v", err)
	}
	created := row.CreatedAt

	clock.now = clock.now.Add(time.Hour)
	// A struct built from scratch: CreatedAt is the Go zero.
	fresh := stamped{ID: row.ID, Title: "second"}
	if err := store.Update(ctx, m.meta, &fresh); err != nil {
		t.Fatalf("Update error = %v", err)
	}
	if !fresh.UpdatedAt.Equal(clock.now) {
		t.Errorf("dest updated = %v, want %v", fresh.UpdatedAt, clock.now)
	}

	var read stamped
	if err := store.Get(ctx, m.meta, row.ID, &read); err != nil {
		t.Fatalf("Get error = %v", err)
	}
	if !read.CreatedAt.Equal(created) {
		t.Errorf("created = %v after Update, want it untouched at %v", read.CreatedAt, created)
	}
	if !read.UpdatedAt.Equal(clock.now) || read.Title != "second" {
		t.Errorf("row = %+v, want updated %v and title second", read, clock.now)
	}
}

func TestUpdateOverwritesAHostSuppliedUpdated(t *testing.T) {
	clock := &ticker{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	store, m := newStampedStore(t, clock)
	ctx := context.Background()

	row := stamped{Title: "x"}
	if err := store.Create(ctx, m.meta, &row); err != nil {
		t.Fatalf("Create error = %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	row.UpdatedAt = time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := store.Update(ctx, m.meta, &row); err != nil {
		t.Fatalf("Update error = %v", err)
	}
	if !row.UpdatedAt.Equal(clock.now) {
		t.Errorf("updated = %v, want the clock's %v", row.UpdatedAt, clock.now)
	}
}

func TestTimestampsHoldInsideATransaction(t *testing.T) {
	clock := &ticker{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	store, m := newStampedStore(t, clock)
	ctx := context.Background()

	var row stamped
	err := store.InTx(ctx, func(tx *db.Store) error {
		row = stamped{Title: "in tx"}
		return tx.Create(ctx, m.meta, &row)
	})
	if err != nil {
		t.Fatalf("InTx error = %v", err)
	}
	if !row.CreatedAt.Equal(clock.now) {
		t.Errorf("created = %v, want the injected clock %v inside InTx", row.CreatedAt, clock.now)
	}
}

func TestDefaultClockIsRecentUTC(t *testing.T) {
	sqlDB, dialect, registry := openTables(t, stamped{})
	store := db.NewStore(sqlDB, dialect)
	meta := metaFor(t, registry, stamped{})

	before := time.Now().UTC().Add(-time.Second)
	row := stamped{Title: "now"}
	if err := store.Create(context.Background(), meta, &row); err != nil {
		t.Fatalf("Create error = %v", err)
	}
	if row.CreatedAt.Before(before) || row.CreatedAt.After(time.Now().UTC().Add(time.Second)) {
		t.Errorf("created = %v, want about now", row.CreatedAt)
	}
}
