package tango

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angvp/tango/testdb"
)

// workerProcessApp registers a lifecycle and a job, and reports what ran.
func workerProcessApp(started, stopped, jobRan *atomic.Bool, sawWorkerProcess *atomic.Bool) App {
	return NewApp("probe", func(r *Registry) error {
		if err := r.RegisterLifecycle(Lifecycle{
			Name: "probe",
			Start: func(context.Context) error {
				started.Store(true)
				sawWorkerProcess.Store(r.WorkerProcess())
				return nil
			},
			Stop: func(context.Context) error { stopped.Store(true); return nil },
		}); err != nil {
			return err
		}
		return r.RegisterJob(Job{Name: "probe", Interval: time.Millisecond, Run: func(context.Context) error {
			jobRan.Store(true)
			return nil
		}})
	})
}

func TestServeContextWithoutHTTPServerRunsLifecyclesOnly(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	var started, stopped, jobRan, sawWorkerProcess atomic.Bool
	// An address nothing can listen on proves no listener is opened.
	config := Config{Addr: "not an address", InstalledApps: []App{workerProcessApp(&started, &stopped, &jobRan, &sawWorkerProcess)}}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeContext(ctx, config, sqlDB, dialect, WithoutHTTPServer()) }()

	deadline := time.Now().Add(5 * time.Second)
	for !started.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the lifecycle never started")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ServeContext: %v", err)
	}
	if !stopped.Load() || jobRan.Load() || !sawWorkerProcess.Load() {
		t.Fatalf("stopped = %v, jobRan = %v, WorkerProcess = %v; want true, false, true",
			stopped.Load(), jobRan.Load(), sawWorkerProcess.Load())
	}
}

func TestWorkerProcessIsFalseForAWebProcess(t *testing.T) {
	if NewRegistry().WorkerProcess() {
		t.Fatal("WorkerProcess = true before serving")
	}
}

func TestDispatchFlagsWorkerRunsUntilTheContextEnds(t *testing.T) {
	withArgs(t, "-worker")
	sqlDB, dialect := testdb.Open(t)
	var started, stopped, jobRan, sawWorkerProcess atomic.Bool
	config := Config{InstalledApps: []App{workerProcessApp(&started, &stopped, &jobRan, &sawWorkerProcess)}}

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		handled bool
		err     error
	}
	done := make(chan result, 1)
	go func() {
		handled, err := dispatchFlags(ctx, config, sqlDB, dialect, nil)
		done <- result{handled, err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !started.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the worker never started")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if got := <-done; !got.handled || got.err != nil {
		t.Fatalf("handled, err = %v, %v; want true, nil", got.handled, got.err)
	}
	if !stopped.Load() {
		t.Fatal("the lifecycle was not stopped")
	}
}
