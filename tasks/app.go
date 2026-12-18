package tasks

import (
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
)

// Option changes the tasks application.
type Option func(*worker)

// PollInterval sets how long an idle worker waits before looking for due
// Tasks again. The default, also for a value that is not positive, is one
// second.
func PollInterval(d time.Duration) Option {
	return func(w *worker) {
		if d > 0 {
			w.poll = d
		}
	}
}

// Concurrency sets how many Tasks one process runs at once. The default,
// also for a value that is not positive, is 4.
func Concurrency(n int) Option {
	return func(w *worker) {
		if n > 0 {
			w.concurrency = n
		}
	}
}

// New constructs the tasks application over store. It registers the
// TaskRecord model and a worker that runs, while the application serves, the
// Tasks of every kind any installed app registered with
// Registry.RegisterTaskKind.
func New(store *db.Store, opts ...Option) tango.App {
	return tango.NewApp("tasks", func(registry *tango.Registry) error {
		registry.SetStore(store)
		if err := registry.Models().Register(TaskRecord{}); err != nil {
			return err
		}
		w := &worker{store: store, registry: registry, poll: defaultPollInterval, concurrency: defaultConcurrency}
		for _, opt := range opts {
			opt(w)
		}
		if w.mail != nil {
			kind := Define(MailKind, sendMail(w.mail), w.mailOptions...)
			if err := registry.RegisterTaskKind(kind); err != nil {
				return err
			}
		}
		return registry.RegisterLifecycle(w.lifecycle())
	})
}
