package tasks_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angvp/tango/tasks"
)

func ids(rows []tasks.TaskRecord) []int64 {
	out := make([]int64, len(rows))
	for i, row := range rows {
		out[i] = row.ID
	}
	return out
}

func TestDeadListsOnlyGivenUpTasksNewestFirst(t *testing.T) {
	store := migratedStore(t)
	refused := tasks.Define("refused", func(context.Context, welcome) error { return tasks.Permanent(errors.New("no")) })
	later := tasks.Define("later", func(context.Context, welcome) error { return nil })
	enqueue(t, store, refused, 1)
	start(t, store, refused)
	eventually(t, "the first Task to be dead", func() bool { return len(queued(t, store)) == 1 && !queued(t, store)[0].DeadAt.IsZero() })
	enqueue(t, store, refused, 2)
	eventually(t, "two dead Tasks", func() bool {
		rows, err := tasks.Dead(context.Background(), store, 0)
		return err == nil && len(rows) == 2
	})
	if err := later.Enqueue(context.Background(), store, welcome{AccountID: 3}, tasks.After(time.Hour)); err != nil {
		t.Fatal(err)
	}

	rows, err := tasks.Dead(context.Background(), store, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID < rows[1].ID && rows[0].DeadAt.Before(rows[1].DeadAt) {
		t.Fatalf("Dead = %v, want the two dead Tasks, newest first", ids(rows))
	}
	for _, row := range rows {
		if row.Kind != "refused" || row.LastError != "no" {
			t.Errorf("row = %+v", row)
		}
	}
	one, err := tasks.Dead(context.Background(), store, 1)
	if err != nil || len(one) != 1 {
		t.Fatalf("Dead(limit 1) = %v, %v", ids(one), err)
	}
}

func TestUnhandledListsWaitingTasksOfKindsNotHandled(t *testing.T) {
	store := migratedStore(t)
	known := tasks.Define("known", func(context.Context, welcome) error { return nil })
	old := tasks.Define("retired", func(context.Context, welcome) error { return nil })
	for _, kind := range []*tasks.Kind[welcome]{known, old, old} {
		if err := kind.Enqueue(context.Background(), store, welcome{AccountID: 1}, tasks.After(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := tasks.Unhandled(context.Background(), store, []string{"known"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Kind != "retired" || rows[1].Kind != "retired" {
		t.Fatalf("Unhandled = %+v, want the two retired Tasks", rows)
	}
	all, err := tasks.Unhandled(context.Background(), store, nil, 0)
	if err != nil || len(all) != 3 {
		t.Fatalf("Unhandled(nil) = %d rows, %v; want all 3", len(all), err)
	}
}

func TestRequeueRunsADeadTaskAgainFromScratch(t *testing.T) {
	var calls atomic.Int32
	store := migratedStore(t)
	kind := tasks.Define("flaky", func(context.Context, welcome) error {
		if calls.Add(1) == 1 {
			return tasks.Permanent(errors.New("refused"))
		}
		return nil
	})
	enqueue(t, store, kind, 1)
	start(t, store, kind)
	row := dead(t, store)

	if err := tasks.Requeue(context.Background(), store, row.ID); err != nil {
		t.Fatalf("Requeue: %v", err)
	}
	eventually(t, "the requeued Task to run and be deleted", func() bool { return len(queued(t, store)) == 0 })
	if calls.Load() != 2 {
		t.Fatalf("handler ran %d times, want 2", calls.Load())
	}
}

func TestRequeueResetsWhatTheDeathLeftBehind(t *testing.T) {
	store := migratedStore(t)
	ctx := context.Background()
	kind := tasks.Define("refused", func(context.Context, welcome) error { return nil })
	enqueue(t, store, kind, 1)
	row := queued(t, store)[0]
	// A Task given up on, made by hand so no worker is there to run it again.
	row.DeadAt, row.Attempts, row.LastError = time.Now().UTC(), 10, "boom"
	row.RunAt = time.Now().Add(-time.Hour).UTC()
	if err := store.Update(ctx, taskMeta(t), &row); err != nil {
		t.Fatal(err)
	}

	before := time.Now().Add(-time.Second)
	if err := tasks.Requeue(ctx, store, row.ID); err != nil {
		t.Fatal(err)
	}
	got := queued(t, store)[0]
	if !got.DeadAt.IsZero() || got.Attempts != 0 || got.LastError != "" || got.Claim != "" || !got.LockedUntil.IsZero() {
		t.Errorf("row after Requeue = %+v, want it alive with no attempts, error or claim", got)
	}
	if got.RunAt.Before(before) {
		t.Errorf("RunAt = %s, want it due now", got.RunAt)
	}
	if err := tasks.Requeue(ctx, store, row.ID); !errors.Is(err, tasks.ErrNoSuchTask) {
		t.Errorf("a second Requeue = %v, want ErrNoSuchTask", err)
	}
}

func TestRequeueAndDeleteRefuseWhatIsNotThere(t *testing.T) {
	store := migratedStore(t)
	ctx := context.Background()
	if err := tasks.Requeue(ctx, store, 999); !errors.Is(err, tasks.ErrNoSuchTask) {
		t.Errorf("Requeue(missing) = %v", err)
	}
	if err := tasks.Delete(ctx, store, 999); !errors.Is(err, tasks.ErrNoSuchTask) {
		t.Errorf("Delete(missing) = %v", err)
	}
	waiting := tasks.Define("waiting", func(context.Context, welcome) error { return nil })
	if err := waiting.Enqueue(ctx, store, welcome{AccountID: 1}, tasks.After(time.Hour)); err != nil {
		t.Fatal(err)
	}
	row := queued(t, store)[0]
	if err := tasks.Requeue(ctx, store, row.ID); !errors.Is(err, tasks.ErrNoSuchTask) {
		t.Errorf("Requeue(a Task that is not dead) = %v, want ErrNoSuchTask", err)
	}
	if err := tasks.Delete(ctx, store, row.ID); err != nil {
		t.Errorf("Delete(waiting) = %v, want nil", err)
	}
	if got := len(queued(t, store)); got != 0 {
		t.Errorf("%d rows after Delete", got)
	}
}

func TestDeleteLeavesATaskARunningWorkerHolds(t *testing.T) {
	store := migratedStore(t)
	ctx := context.Background()
	waiting := tasks.Define("waiting", func(context.Context, welcome) error { return nil })
	if err := waiting.Enqueue(ctx, store, welcome{AccountID: 1}); err != nil {
		t.Fatal(err)
	}
	row := queued(t, store)[0]
	row.LockedUntil = time.Now().Add(time.Hour).UTC()
	row.Claim = "held"
	if err := store.Update(ctx, taskMeta(t), &row); err != nil {
		t.Fatal(err)
	}
	if err := tasks.Delete(ctx, store, row.ID); !errors.Is(err, tasks.ErrNoSuchTask) {
		t.Fatalf("Delete(held) = %v, want ErrNoSuchTask", err)
	}
	if got := len(queued(t, store)); got != 1 {
		t.Fatalf("%d rows, want the held Task to stay", got)
	}
}
