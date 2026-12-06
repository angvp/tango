package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/angvp/tango/db"
)

func TestForeignKeyToASoftDeletedParentIsRefused(t *testing.T) {
	l := newLibrary(t, true)
	ctx := context.Background()
	live := sdShelf{Name: "live"}
	gone := sdShelf{Name: "gone"}
	l.create(t, l.shelf, &live)
	l.create(t, l.shelf, &gone)
	if err := l.store.Delete(ctx, l.shelf, gone.ID); err != nil {
		t.Fatalf("Delete shelf: %v", err)
	}

	ok := sdBook{ShelfID: live.ID, Title: "fine"}
	if err := l.store.Create(ctx, l.book, &ok); err != nil {
		t.Fatalf("Create under a live parent error = %v", err)
	}
	bad := sdBook{ShelfID: gone.ID, Title: "orphan"}
	if err := l.store.Create(ctx, l.book, &bad); !errors.Is(err, db.ErrInvalidForeignKey) {
		t.Fatalf("Create under a deleted parent error = %v, want ErrInvalidForeignKey", err)
	}
	ok.ShelfID = gone.ID
	if err := l.store.Update(ctx, l.book, &ok); !errors.Is(err, db.ErrInvalidForeignKey) {
		t.Fatalf("Update to a deleted parent error = %v, want ErrInvalidForeignKey", err)
	}
}

func TestRestoreOfAChildWhoseParentIsStillDeletedIsRefused(t *testing.T) {
	l := newLibrary(t, true)
	ctx := context.Background()
	s := sdShelf{Name: "fiction"}
	l.create(t, l.shelf, &s)
	b := sdBook{ShelfID: s.ID, Title: "child"}
	l.create(t, l.book, &b)

	l.clock.now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := l.store.Delete(ctx, l.book, b.ID); err != nil {
		t.Fatalf("Delete book: %v", err)
	}
	l.clock.now = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	if err := l.store.Delete(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Delete shelf: %v", err)
	}

	if err := l.store.Restore(ctx, l.book, b.ID); !errors.Is(err, db.ErrInvalidForeignKey) {
		t.Fatalf("Restore under a deleted parent error = %v, want ErrInvalidForeignKey", err)
	}
	var live []sdBook
	l.live(t, l.book, db.ExcludeDeleted, &live)
	if len(live) != 0 {
		t.Fatalf("live books after the refused Restore = %v, want none", live)
	}

	if err := l.store.Restore(ctx, l.shelf, s.ID); err != nil {
		t.Fatalf("Restore shelf: %v", err)
	}
	if err := l.store.Restore(ctx, l.book, b.ID); err != nil {
		t.Fatalf("Restore book after its parent error = %v", err)
	}
	l.live(t, l.book, db.ExcludeDeleted, &live)
	if len(live) != 1 {
		t.Errorf("live books = %v, want the book back", live)
	}
}
