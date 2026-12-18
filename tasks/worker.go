package tasks

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/observabilitysafe"
	"github.com/angvp/tango/internal/storeexec"
)

const (
	// concurrency is how many Tasks one worker runs at once.
	concurrency         = 4
	defaultPollInterval = time.Second
	// leaseMargin is how much longer a lease lasts than the handler's
	// timeout, so a handler that stops on time settles its own Task.
	leaseMargin = 30 * time.Second
	// settleTimeout bounds recording one Task's outcome.
	settleTimeout = 5 * time.Second
	// abandonAfter is how long Stop waits for a handler to return once its
	// context is cancelled.
	abandonAfter = 5 * time.Second
)

// EventFailed is logged when a Task's handler returns an error or panics.
const EventFailed = "tango.tasks.failed"

// eventWorkerError is logged when the worker cannot reach the database.
const eventWorkerError = "tango.tasks.worker_error"

type workerKind struct {
	kind  tango.TaskKind
	lease time.Duration
}

// worker claims and runs the Tasks of the kinds the application registered.
type worker struct {
	store    *db.Store
	registry *tango.Registry
	poll     time.Duration

	// Set by start, read by the goroutines it starts.
	kinds map[string]workerKind
	names []string

	mu     sync.Mutex
	stop   chan struct{}      // closed by shutdown
	done   chan struct{}      // closed when nothing is running
	cancel context.CancelFunc // ends the handlers' contexts
}

func (w *worker) lifecycle() tango.Lifecycle {
	return tango.Lifecycle{Name: "tasks.worker", Start: w.start, Stop: w.shutdown}
}

// start runs after every App.Register, so every kind is known by now.
func (w *worker) start(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.kinds, w.names = map[string]workerKind{}, nil
	for _, kind := range w.registry.TaskKinds() {
		lease := defaultTimeout + leaseMargin
		if leased, ok := kind.(interface{ lease() time.Duration }); ok {
			lease = leased.lease()
		}
		w.kinds[kind.TaskName()] = workerKind{kind: kind, lease: lease}
		w.names = append(w.names, kind.TaskName())
	}
	if len(w.names) == 0 {
		return nil
	}
	// The application context ends when shutdown begins; handlers keep
	// theirs until Stop's deadline.
	handlers, cancel := context.WithCancel(context.WithoutCancel(ctx))
	w.stop, w.done, w.cancel = make(chan struct{}), make(chan struct{}), cancel
	go w.run(handlers, w.stop, w.done)
	return nil
}

// run claims one Task for each free slot until stop, then waits for the
// running ones.
func (w *worker) run(ctx context.Context, stop <-chan struct{}, done chan<- struct{}) {
	var running sync.WaitGroup
	defer func() {
		running.Wait()
		close(done)
	}()
	slots := make(chan struct{}, concurrency)
	for {
		select {
		case <-stop:
			return
		case slots <- struct{}{}:
		}
		select {
		case <-stop:
			return
		default:
		}
		row, ok, err := w.claim(ctx)
		if err != nil {
			w.log(ctx, eventWorkerError, slog.String("error", err.Error()))
		}
		if !ok {
			<-slots
			select {
			case <-stop:
				return
			case <-time.After(w.poll):
			}
			continue
		}
		running.Add(1)
		go func() {
			defer running.Done()
			defer func() { <-slots }()
			w.execute(ctx, row)
		}()
	}
}

// execute runs one claimed Task. Success deletes it; a failure leaves it
// claimed, so it runs again when the lease ends; a cancellation by shutdown
// releases it without spending the attempt.
func (w *worker) execute(ctx context.Context, row TaskRecord) {
	err := w.call(ctx, row)
	// The outcome is recorded even when shutdown has cancelled ctx.
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()

	var settleSQL string
	switch {
	case err == nil:
		settleSQL = completeSQL
	case ctx.Err() != nil:
		settleSQL = releaseSQL
	default:
		w.log(settle, EventFailed, slog.String("kind", row.Kind), slog.Int64("task", row.ID),
			slog.Int("attempt", row.Attempts), slog.String("error", err.Error()))
		return
	}
	if _, err := storeexec.Exec(settle, w.store, settleSQL, row.ID, row.Claim); err != nil {
		w.log(settle, eventWorkerError, slog.Int64("task", row.ID), slog.String("error", err.Error()))
	}
}

// call runs the handler, turning a panic into an error.
func (w *worker) call(ctx context.Context, row TaskRecord) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("tasks: handler panicked: %v", recovered)
		}
	}()
	return w.kinds[row.Kind].kind.RunTask(ctx, []byte(row.Payload))
}

// shutdown stops claiming and waits for the running Tasks until ctx's
// deadline, then cancels them. It returns ctx's error when the deadline came
// first.
func (w *worker) shutdown(ctx context.Context) error {
	w.mu.Lock()
	stop, done, cancel := w.stop, w.done, w.cancel
	w.stop, w.done, w.cancel = nil, nil, nil
	w.mu.Unlock()
	if stop == nil {
		return nil
	}
	defer cancel()
	close(stop)
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}
	cancel()
	select {
	case <-done:
	case <-time.After(abandonAfter):
		// A handler that ignores its context keeps its lease until it ends.
	}
	return ctx.Err()
}

func (w *worker) log(ctx context.Context, event string, attrs ...slog.Attr) {
	observabilitysafe.Call(func() { slog.Default().LogAttrs(ctx, slog.LevelError, event, attrs...) })
}
