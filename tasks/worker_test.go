package tasks_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/tasks"
)

const poll = 10 * time.Millisecond

// start runs one application's worker over store and returns its stop
// function, which the test's cleanup also calls.
func start(t *testing.T, store *db.Store, kind ...tango.TaskKind) func(context.Context) error {
	t.Helper()
	registry, err := build(t, tasks.New(store, tasks.PollInterval(poll)), kinds(kind...))
	if err != nil {
		t.Fatalf("RunRegistration: %v", err)
	}
	worker := registry.Lifecycles()[0]
	if err := worker.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	var once sync.Once
	var stopErr error
	stop := func(ctx context.Context) error {
		once.Do(func() { stopErr = worker.Stop(ctx) })
		return stopErr
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = stop(ctx)
	})
	return stop
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(poll)
	}
}

func enqueue(t *testing.T, store *db.Store, kind *tasks.Kind[welcome], id int64, opts ...tasks.EnqueueOption) {
	t.Helper()
	if err := kind.Enqueue(context.Background(), store, welcome{AccountID: id}, opts...); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
}

// recorder counts the payloads a handler received.
type recorder struct {
	mu   sync.Mutex
	seen map[int64]int
}

func (r *recorder) handle(_ context.Context, p welcome) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = map[int64]int{}
	}
	r.seen[p.AccountID]++
	return nil
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.seen)
}

func TestWorkerRunsDueTasksAndDeletesThem(t *testing.T) {
	store := migratedStore(t)
	got := &recorder{}
	kind := tasks.Define("welcome", got.handle)
	other := tasks.Define("unknown", noop)
	enqueue(t, store, kind, 1)
	enqueue(t, store, kind, 2, tasks.After(time.Hour))
	enqueue(t, store, other, 3)

	start(t, store, kind)
	eventually(t, "the due Task to be deleted", func() bool { return len(queued(t, store)) == 2 })
	time.Sleep(10 * poll)

	if got.count() != 1 || got.seen[1] != 1 {
		t.Fatalf("handled = %v, want only account 1, once", got.seen)
	}
	for _, row := range queued(t, store) {
		if row.Attempts != 0 || !row.LockedUntil.IsZero() {
			t.Errorf("a Task that is delayed or of an unknown kind was claimed: %+v", row)
		}
	}
}

func TestTwoWorkersNeverRunTheSameTask(t *testing.T) {
	store := migratedStore(t)
	got := &recorder{}
	kind := tasks.Define("welcome", got.handle)
	const total = 40
	for id := range int64(total) {
		enqueue(t, store, kind, id)
	}

	start(t, store, kind)
	start(t, store, kind)
	eventually(t, "every Task to finish", func() bool { return len(queued(t, store)) == 0 })

	for id, times := range got.seen {
		if times != 1 {
			t.Errorf("account %d handled %d times", id, times)
		}
	}
	if got.count() != total {
		t.Fatalf("handled %d Tasks, want %d", got.count(), total)
	}
}

func TestExpiredLeaseIsClaimedAgain(t *testing.T) {
	store := migratedStore(t)
	got := &recorder{}
	kind := tasks.Define("welcome", got.handle)
	enqueue(t, store, kind, 1)
	row := queued(t, store)[0]
	row.Attempts, row.Claim, row.LockedUntil = 1, "gone", time.Now().Add(time.Hour).UTC()
	if err := store.Update(context.Background(), taskMeta(t), &row); err != nil {
		t.Fatalf("Update: %v", err)
	}
	start(t, store, kind)
	time.Sleep(10 * poll)
	if got.count() != 0 {
		t.Fatal("a leased Task was run")
	}

	row.LockedUntil = time.Now().Add(-time.Second).UTC()
	if err := store.Update(context.Background(), taskMeta(t), &row); err != nil {
		t.Fatalf("Update: %v", err)
	}
	eventually(t, "the Task to run", func() bool { return got.count() == 1 && len(queued(t, store)) == 0 })
}

func TestHandlerOverItsTimeoutIsCancelled(t *testing.T) {
	store := migratedStore(t)
	cancelled := make(chan error, 1)
	kind := tasks.Define("welcome", func(ctx context.Context, _ welcome) error {
		<-ctx.Done()
		cancelled <- ctx.Err()
		return ctx.Err()
	}, tasks.Timeout(20*time.Millisecond))
	enqueue(t, store, kind, 1)
	start(t, store, kind)

	select {
	case err := <-cancelled:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ctx.Err() = %v, want DeadlineExceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the handler was never cancelled")
	}
}

func TestStopWaitsForARunningTask(t *testing.T) {
	store := migratedStore(t)
	running, release := make(chan struct{}), make(chan struct{})
	kind := tasks.Define("welcome", func(context.Context, welcome) error {
		close(running)
		<-release
		return nil
	})
	enqueue(t, store, kind, 1)
	stop := start(t, store, kind)
	<-running
	time.AfterFunc(50*time.Millisecond, func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if rows := queued(t, store); len(rows) != 0 {
		t.Fatalf("rows = %+v, want the finished Task deleted", rows)
	}
}

func TestStopCancelsAndReleasesWithoutSpendingAnAttempt(t *testing.T) {
	store := migratedStore(t)
	running := make(chan struct{})
	kind := tasks.Define("welcome", func(ctx context.Context, _ welcome) error {
		close(running)
		<-ctx.Done()
		return ctx.Err()
	})
	enqueue(t, store, kind, 1)
	stop := start(t, store, kind)
	<-running

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop = %v, want DeadlineExceeded", err)
	}
	row := queued(t, store)[0]
	if row.Attempts != 0 || !row.LockedUntil.IsZero() || row.Claim != "" {
		t.Fatalf("row = %+v, want released with no attempt spent", row)
	}
}

// startApp runs a worker over store configured with opts alone, for kinds
// that tasks.New itself registers.
func startApp(t *testing.T, store *db.Store, opts ...tasks.Option) {
	t.Helper()
	registry, err := build(t, tasks.New(store, append([]tasks.Option{tasks.PollInterval(poll)}, opts...)...))
	if err != nil {
		t.Fatalf("RunRegistration: %v", err)
	}
	worker := registry.Lifecycles()[0]
	if err := worker.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = worker.Stop(ctx)
	})
}
