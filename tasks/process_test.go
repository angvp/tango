package tasks_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/migrationtest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/tasks"
	"github.com/angvp/tango/testdb"
)

func TestConcurrencyBoundsRunningTasks(t *testing.T) {
	store := migratedStore(t)
	var mu sync.Mutex
	running, most, handled := 0, 0, 0
	kind := tasks.Define("welcome", func(context.Context, welcome) error {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		running--
		handled++
		mu.Unlock()
		return nil
	})
	for id := range int64(8) {
		enqueue(t, store, kind, id)
	}
	registry, err := build(t, tasks.New(store, tasks.PollInterval(poll), tasks.Concurrency(2)), kinds(kind))
	if err != nil {
		t.Fatalf("RunRegistration: %v", err)
	}
	worker := registry.Lifecycles()[0]
	if err := worker.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = worker.Stop(context.Background()) })

	eventually(t, "all Tasks", func() bool { mu.Lock(); defer mu.Unlock(); return handled == 8 })
	if most != 2 {
		t.Fatalf("most running at once = %d, want 2", most)
	}
}

// serveFor serves the application until the returned stop is called, with
// or without its HTTP server, and returns how many times the handler ran.
func serveFor(t *testing.T, withoutHTTP bool) (calls *attempts, stop func()) {
	t.Helper()
	sqlDB, dialect := testdb.Open(t)
	migrationtest.Apply(t, sqlDB, dialect, []model.ModelMeta{taskMeta(t)})
	store := db.NewStore(sqlDB, dialect)
	calls = &attempts{}
	kind := tasks.Define("welcome", func(context.Context, welcome) error { calls.add(); return nil })
	enqueue(t, store, kind, 1)

	opts := []tango.ServeOption{tango.WithLogger(slog.New(slog.DiscardHandler))}
	if withoutHTTP {
		opts = append(opts, tango.WithoutHTTPServer())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- tango.ServeContext(ctx, tango.Config{
			Addr:          "127.0.0.1:0",
			InstalledApps: []tango.App{tasks.New(store, tasks.PollInterval(poll)), kinds(kind)},
		}, sqlDB, dialect, opts...)
	}()
	return calls, func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("ServeContext: %v", err)
		}
	}
}

func TestEnvironmentTurnsOffTheWorkerOfAWebProcess(t *testing.T) {
	t.Setenv(tasks.EnvWorker, "off")
	calls, stop := serveFor(t, false)
	time.Sleep(20 * poll)
	stop()
	if calls.get() != 0 {
		t.Fatalf("a web process with the worker off ran %d Tasks", calls.get())
	}
}

func TestWorkerProcessRunsTasksEvenWhenTheEnvironmentTurnsTheWebWorkerOff(t *testing.T) {
	t.Setenv(tasks.EnvWorker, "off")
	calls, stop := serveFor(t, true)
	eventually(t, "the Task to run", func() bool { return calls.get() == 1 })
	stop()
}

func TestWebProcessRunsTasksByDefault(t *testing.T) {
	calls, stop := serveFor(t, false)
	eventually(t, "the Task to run", func() bool { return calls.get() == 1 })
	stop()
}
