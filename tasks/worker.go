package tasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/observabilitysafe"
	"github.com/angvp/tango/internal/storeexec"
	"github.com/angvp/tango/mail"
	"github.com/angvp/tango/observability"
)

const (
	defaultConcurrency  = 4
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

const (
	// EventFailed is logged when an attempt fails and the Task will be
	// retried.
	EventFailed = "tango.tasks.failed"
	// EventDead is logged when a Task is given up on.
	EventDead = "tango.tasks.dead"
)

// The outcomes of one run, as observability.MetricTaskRuns reports them.
const (
	outcomeSuccess  = "success"
	outcomeRetry    = "retry"
	outcomeDead     = "dead"
	outcomeReleased = "released"
)

// eventWorkerError is logged when the worker cannot reach the database.
const eventWorkerError = "tango.tasks.worker_error"

type workerKind struct {
	kind   tango.TaskKind
	policy policy
}

// worker claims and runs the Tasks of the kinds the application registered.
type worker struct {
	store       *db.Store
	registry    *tango.Registry
	poll        time.Duration
	concurrency int
	mail        mail.Sender
	mailOptions []KindOption

	// Set by start, read by the goroutines it starts.
	kinds    map[string]workerKind
	names    []string
	logger   *slog.Logger
	recorder observability.Recorder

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
	if !w.enabled() {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.kinds, w.names = map[string]workerKind{}, nil
	w.logger, w.recorder = w.registry.Logger(), w.registry.Recorder()
	for _, kind := range w.registry.TaskKinds() {
		configured := defaultPolicy()
		if own, ok := kind.(interface{ policy() policy }); ok {
			configured = own.policy()
		}
		w.kinds[kind.TaskName()] = workerKind{kind: kind, policy: configured}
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
	slots := make(chan struct{}, w.concurrency)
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

// execute runs one claimed Task and records the outcome.
func (w *worker) execute(ctx context.Context, row TaskRecord) {
	limit := w.kinds[row.Kind].policy.maxAttempts
	var err error
	// A process that died on the last attempt left its lease to expire.
	if row.Attempts > limit {
		err = Permanent(errors.New("tasks: the last attempt did not finish"))
		row.Attempts = limit
	} else {
		err = w.call(ctx, row)
	}
	w.settle(ctx, row, err)
}

// settle records what one attempt came to. A cancellation by shutdown
// releases the Task without spending the attempt. It runs even when shutdown
// has cancelled ctx.
func (w *worker) settle(ctx context.Context, row TaskRecord, err error) {
	store, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()

	policy := w.kinds[row.Kind].policy
	now := time.Now().UTC().Truncate(time.Microsecond)
	var outcome, query string
	var args []any
	switch {
	case err == nil:
		outcome, query = outcomeSuccess, completeSQL
	case ctx.Err() != nil:
		outcome, query = outcomeReleased, releaseSQL
	case IsPermanent(err) || row.Attempts >= policy.maxAttempts:
		outcome, query, args = outcomeDead, burySQL, []any{now, errorText(err)}
		w.logFailure(store, EventDead, row, err)
	default:
		next := now.Add(policy.backoff(row.Attempts)).Truncate(time.Microsecond)
		outcome, query, args = outcomeRetry, retrySQL, []any{next, errorText(err)}
		w.logFailure(store, EventFailed, row, err)
	}
	if _, err := storeexec.Exec(store, w.store, query, append(args, row.ID, row.Claim)...); err != nil {
		w.log(store, eventWorkerError, slog.Int64("task", row.ID), slog.String("error", err.Error()))
		return
	}
	observabilitysafe.Call(func() {
		w.recorder.AddCounter(observability.MetricTaskRuns, 1,
			slog.String("kind", row.Kind), slog.String("outcome", outcome))
	})
}

func (w *worker) logFailure(ctx context.Context, event string, row TaskRecord, err error) {
	w.log(ctx, event, slog.String("kind", row.Kind), slog.Int64("task", row.ID),
		slog.Int("attempt", row.Attempts), slog.String("error", err.Error()))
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
	observabilitysafe.Call(func() { w.logger.LogAttrs(ctx, slog.LevelError, event, attrs...) })
}

// EnvWorker names the environment variable that turns the worker off in a web
// process when it is "off", "false", "0" or "no". A process served with
// tango.WithoutHTTPServer (the -worker flag) runs it whatever the variable says.
const EnvWorker = "TANGO_TASKS_WORKER"

// enabled reports whether this process runs Tasks.
func (w *worker) enabled() bool {
	if w.registry.WorkerProcess() {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvWorker))) {
	case "off", "false", "0", "no":
		return false
	}
	return true
}
