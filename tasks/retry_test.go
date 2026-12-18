package tasks_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/tasks"
)

// attempts counts handler calls.
type attempts struct {
	mu sync.Mutex
	n  int
}

func (a *attempts) add()     { a.mu.Lock(); defer a.mu.Unlock(); a.n++ }
func (a *attempts) get() int { a.mu.Lock(); defer a.mu.Unlock(); return a.n }

// failing runs one Task of a kind whose handler returns fail's result, until
// the Task is dead or gone.
func failing(t *testing.T, fail func() error, opts ...tasks.KindOption) (*db.Store, *attempts) {
	t.Helper()
	store := migratedStore(t)
	calls := &attempts{}
	opts = append([]tasks.KindOption{tasks.Backoff(func(int) time.Duration { return 0 })}, opts...)
	kind := tasks.Define("welcome", func(context.Context, welcome) error {
		calls.add()
		return fail()
	}, opts...)
	enqueue(t, store, kind, 1)
	start(t, store, kind)
	return store, calls
}

func dead(t *testing.T, store *db.Store) tasks.TaskRecord {
	t.Helper()
	var row tasks.TaskRecord
	eventually(t, "the Task to be dead", func() bool {
		rows := queued(t, store)
		if len(rows) != 1 || rows[0].DeadAt.IsZero() {
			return false
		}
		row = rows[0]
		return true
	})
	return row
}

func TestFailedTaskIsRetriedUntilItsAttemptsAreSpent(t *testing.T) {
	cases := map[string]struct {
		fail func() error
		opts []tasks.KindOption
		want int
		text string
	}{
		"default limit": {fail: func() error { return errors.New("no") }, want: 10, text: "no"},
		"own limit":     {fail: func() error { return errors.New("no") }, opts: []tasks.KindOption{tasks.MaxAttempts(3)}, want: 3, text: "no"},
		"panic":         {fail: func() error { panic("boom") }, opts: []tasks.KindOption{tasks.MaxAttempts(2)}, want: 2, text: "tasks: handler panicked: boom"},
		"permanent":     {fail: func() error { return tasks.Permanent(errors.New("refused")) }, want: 1, text: "refused"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store, calls := failing(t, tc.fail, tc.opts...)
			row := dead(t, store)
			time.Sleep(10 * poll)
			if calls.get() != tc.want || row.Attempts != tc.want || row.LastError != tc.text {
				t.Fatalf("calls = %d, attempts = %d, error = %q; want %d, %d, %q",
					calls.get(), row.Attempts, row.LastError, tc.want, tc.want, tc.text)
			}
			if row.Claim != "" || !row.LockedUntil.IsZero() {
				t.Errorf("dead Task still claimed: %+v", row)
			}
		})
	}
}

func TestFailedTaskWaitsForItsBackoff(t *testing.T) {
	asked := make(chan int, 1)
	store := migratedStore(t)
	kind := tasks.Define("welcome", func(context.Context, welcome) error { return errors.New("no") },
		tasks.Backoff(func(attempt int) time.Duration { asked <- attempt; return time.Hour }))
	enqueue(t, store, kind, 1)
	start(t, store, kind)

	if got := <-asked; got != 1 {
		t.Fatalf("backoff asked for attempt %d, want 1", got)
	}
	eventually(t, "the retry to be scheduled", func() bool { return queued(t, store)[0].Claim == "" })
	row := queued(t, store)[0]
	if row.LastError != "no" || !row.DeadAt.IsZero() || row.RunAt.Before(time.Now().Add(59*time.Minute)) {
		t.Fatalf("row = %+v, want a retry in an hour", row)
	}
}

func TestDefaultBackoffGrowsWithJitterUpToAnHour(t *testing.T) {
	for attempt, full := range map[int]time.Duration{1: 10 * time.Second, 2: 20 * time.Second, 5: 160 * time.Second, 30: time.Hour, 200: time.Hour} {
		for range 50 {
			if got := tasks.DefaultBackoff(attempt); got < full/2 || got > full {
				t.Fatalf("DefaultBackoff(%d) = %v, want within %v..%v", attempt, got, full/2, full)
			}
		}
	}
}

func TestPermanent(t *testing.T) {
	cause := errors.New("no")
	if tasks.Permanent(nil) != nil {
		t.Error("Permanent(nil) must stay nil")
	}
	wrapped := errors.Join(errors.New("context"), tasks.Permanent(cause))
	if !tasks.IsPermanent(wrapped) || !errors.Is(wrapped, cause) || tasks.IsPermanent(cause) {
		t.Errorf("IsPermanent/Is on %v", wrapped)
	}
}

func TestUndecodablePayloadGoesStraightToDeadLetter(t *testing.T) {
	store := migratedStore(t)
	enqueue(t, store, tasks.Define("welcome", noop), 1)
	calls := &attempts{}
	kind := tasks.Define("welcome", func(context.Context, []int) error { calls.add(); return nil })
	start(t, store, kind)

	if row := dead(t, store); row.Attempts != 1 || calls.get() != 0 {
		t.Fatalf("attempts = %d, calls = %d; want 1 and 0", row.Attempts, calls.get())
	}
}

func TestLeaseExpiredAfterTheLastAttemptIsNotRunAgain(t *testing.T) {
	store := migratedStore(t)
	calls := &attempts{}
	kind := tasks.Define("welcome", func(context.Context, welcome) error { calls.add(); return nil }, tasks.MaxAttempts(2))
	enqueue(t, store, kind, 1)
	row := queued(t, store)[0]
	row.Attempts, row.LockedUntil = 2, time.Now().Add(-time.Second).UTC()
	if err := store.Update(context.Background(), taskMeta(t), &row); err != nil {
		t.Fatalf("Update: %v", err)
	}
	start(t, store, kind)

	if got := dead(t, store); got.LastError == "" || calls.get() != 0 {
		t.Fatalf("error = %q, calls = %d; want a reason and no call", got.LastError, calls.get())
	}
}
