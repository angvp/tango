# Testing Tasks

**Experimental.** A Task is code that runs later, in another goroutine, with retries. A test for it needs three things: a database with the `tasks` table, the worker running, and a way to wait for the outcome without sleeping a fixed time. This page tests the program from [your first durable Task](tasks-walkthrough.md).

## Make the work replaceable

The handler in the walkthrough does its delivery through a field, `notify`, that a test replaces. The kind takes the same options as `tasks.Define`, so a test can shorten the wait between attempts:

```go
w := newWelcomes(store, tasks.Backoff(func(int) time.Duration { return 20 * time.Millisecond }))
```

Without that, a failed attempt would wait ten seconds, and a test that waits for the retry would take as long.

## Run the worker in a test

`tango.ServeContext` starts every `Lifecycle`, and the worker is one of them. A test does the same by hand: build the registry, run the registration, and start and stop the lifecycles.

```go
package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/migration"
	"github.com/angvp/tango/tasks"
	"github.com/angvp/tango/testdb"

	"welcomer/migrations"
)

// runWorker builds the application over a migrated test database and starts
// what tango.ServeContext would start: every Lifecycle, the tasks worker
// included. It stops them when the test ends.
func runWorker(t *testing.T, w *welcomes, store *db.Store) {
	t.Helper()
	registry, err := tango.BuildRegistry(tango.Config{
		InstalledApps: []tango.App{tasks.New(store, tasks.PollInterval(10*time.Millisecond)), w},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	lifecycles := registry.Lifecycles()
	for _, l := range lifecycles {
		if l.Start != nil {
			if err := l.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() {
		for i := len(lifecycles) - 1; i >= 0; i-- {
			if lifecycles[i].Stop != nil {
				_ = lifecycles[i].Stop(context.Background())
			}
		}
	})
}

func TestSignupSendsOneWelcome(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	if err := migration.ApplyPending(context.Background(), sqlDB, dialect, migrations.Migrations); err != nil {
		t.Fatal(err)
	}
	store := db.NewStore(sqlDB, dialect)
	sent := make(chan string, 4)
	w := newWelcomes(store)
	w.notify = func(to string) error { sent <- to; return nil }
	runWorker(t, w, store)
	signUp(t, w, store, "ana@example.com")

	select {
	case to := <-sent:
		if to != "ana@example.com" {
			t.Fatalf("welcomed %q", to)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no welcome was sent")
	}
}

// signUp does what the signup view does: the account and its Task, in one
// transaction. Register has run, so w.meta is set.
func signUp(t *testing.T, w *welcomes, store *db.Store, email string) {
	t.Helper()
	account := Account{Email: email}
	err := store.InTx(context.Background(), func(tx *db.Store) error {
		if err := tx.Create(context.Background(), w.meta, &account); err != nil {
			return err
		}
		return w.send.Enqueue(context.Background(), tx, welcome{AccountID: account.ID})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAFailedSendIsTriedAgain(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	if err := migration.ApplyPending(context.Background(), sqlDB, dialect, migrations.Migrations); err != nil {
		t.Fatal(err)
	}
	store := db.NewStore(sqlDB, dialect)
	// A short backoff, so the retry does not wait the default ten seconds.
	w := newWelcomes(store, tasks.Backoff(func(int) time.Duration { return 20 * time.Millisecond }))
	var attempts atomic.Int32
	sent := make(chan string, 4)
	w.notify = func(to string) error {
		if attempts.Add(1) == 1 {
			return errors.New("the mail server is down")
		}
		sent <- to
		return nil
	}
	runWorker(t, w, store)
	signUp(t, w, store, "ana@example.com")

	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatalf("the welcome was not sent again after %d attempt(s)", attempts.Load())
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
}
```

What each part is for:

- `testdb.Open` gives each test a fresh, empty database. It is SQLite in memory unless `TANGO_TEST_DSN` names PostgreSQL or MySQL (see [`testdb`](../reference.md#testdb-githubcomangvptangotestdb)). The test applies `migrations.Migrations` to it, which includes the `tasks` migration.
- `tasks.PollInterval(10*time.Millisecond)` makes an idle worker look for work often, so the test does not wait the default second.
- The test waits on a channel with a timeout, not on `time.Sleep`. A fixed sleep is either too short on a slow machine or wasted on a fast one.
- `signUp` does what the view does, in one transaction, so the test exercises the same `Enqueue` path.

## What to test

- **The handler's effect**, once: the first test.
- **A retry:** the second test makes the first attempt fail and checks that a second one succeeded, and that exactly two ran. Add `tasks.MaxAttempts(1)` to the kind's options and it fails: the first failure makes the Task dead, and nothing is sent.
- **A permanent failure:** return `tasks.Permanent(err)` and assert on `tasks.Dead(ctx, store, 10)` that one dead Task is there with your error in `LastError`.
- **Running twice:** call the handler twice with the same payload and check that the second call changes nothing. Tasks run at least once, so this is the property that matters.
- **A rollback:** make the transaction around `Enqueue` fail, and assert that no row is in `task_record` afterwards.

A handler that is only a function can also be called directly, without a worker: `w.sendWelcome(ctx, welcome{AccountID: id})`. Do that for the logic, and use the worker only for what depends on it: retries, the transaction and the queue itself.

Run the suite against the dialect you deploy on as well as SQLite, by setting `TANGO_TEST_DSN`; see [the dialect setup](sqlite-and-postgresql-setup.md).
