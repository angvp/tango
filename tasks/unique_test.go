package tasks_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/tasks"
)

func TestUniqueKeyHoldsAmongUnclaimedTasksOfOneKind(t *testing.T) {
	store := migratedStore(t)
	ctx := context.Background()
	digest, other := tasks.Define("digest", noop), tasks.Define("other", noop)
	add := func(kind *tasks.Kind[welcome], key string) error {
		return kind.Enqueue(ctx, store, welcome{}, tasks.Unique(key))
	}

	if err := add(digest, "ana/room"); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := add(digest, "ana/room"); !errors.Is(err, tasks.ErrAlreadyQueued) {
		t.Fatalf("second = %v, want ErrAlreadyQueued", err)
	}
	// Another key, the same key on another kind, a different case and no key
	// are all different Tasks.
	for name, err := range map[string]error{
		"other key":  add(digest, "bea/room"),
		"other kind": add(other, "ana/room"),
		"other case": add(digest, "Ana/room"),
		"no key":     digest.Enqueue(ctx, store, welcome{}),
		"no key too": digest.Enqueue(ctx, store, welcome{}),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := len(queued(t, store)); got != 6 {
		t.Fatalf("rows = %d, want 6", got)
	}
	if err := add(digest, ""); !errors.Is(err, tasks.ErrInvalidKey) {
		t.Errorf("empty key = %v, want ErrInvalidKey", err)
	}
}

func TestDuplicateKeyDoesNotAbortTheHostsTransaction(t *testing.T) {
	store := migratedStore(t)
	ctx := context.Background()
	kind := tasks.Define("digest", noop)
	if err := kind.Enqueue(ctx, store, welcome{}, tasks.Unique("k")); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	err := store.InTx(ctx, func(tx *db.Store) error {
		if err := kind.Enqueue(ctx, tx, welcome{}, tasks.Unique("k")); !errors.Is(err, tasks.ErrAlreadyQueued) {
			return err
		}
		return kind.Enqueue(ctx, tx, welcome{AccountID: 2})
	})
	if err != nil {
		t.Fatalf("InTx: %v", err)
	}
	if got := len(queued(t, store)); got != 2 {
		t.Fatalf("rows = %d, want 2", got)
	}
}

func TestClaimingATaskFreesItsKey(t *testing.T) {
	store := migratedStore(t)
	ctx := context.Background()
	running, release := make(chan struct{}, 2), make(chan struct{})
	kind := tasks.Define("digest", func(context.Context, welcome) error {
		running <- struct{}{}
		<-release
		return errors.New("fails, so the first Task stays")
	})
	enqueueKey := func() error { return kind.Enqueue(ctx, store, welcome{}, tasks.Unique("k")) }
	if err := enqueueKey(); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	start(t, store, kind)
	<-running

	if err := enqueueKey(); err != nil {
		t.Fatalf("Enqueue while the first runs = %v, want a new Task", err)
	}
	close(release)
	eventually(t, "both to have failed once", func() bool {
		rows := queued(t, store)
		return len(rows) == 2 && rows[0].LastError != "" && rows[1].LastError != ""
	})
}

func TestConcurrentEnqueuesOfOneKeyLeaveOneTask(t *testing.T) {
	store := migratedStore(t)
	kind := tasks.Define("digest", noop)
	const callers = 20
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- kind.Enqueue(context.Background(), store, welcome{}, tasks.Unique("k"))
		}()
	}
	wg.Wait()
	close(errs)

	added := 0
	for err := range errs {
		switch {
		case err == nil:
			added++
		case !errors.Is(err, tasks.ErrAlreadyQueued):
			t.Errorf("Enqueue: %v", err)
		}
	}
	if got := len(queued(t, store)); added != 1 || got != 1 {
		t.Fatalf("added = %d, rows = %d, want 1 and 1", added, got)
	}
}
