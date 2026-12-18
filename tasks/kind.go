package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/angvp/tango/db"
)

var (
	// ErrInvalidKind refuses a kind name that is blank or longer than 100
	// characters.
	ErrInvalidKind = errors.New("tasks: invalid kind")
	// ErrAlreadyQueued is returned by Enqueue with Unique when a Task of the
	// kind with that key is still waiting. Nothing was added, and the
	// transaction it ran in is still usable.
	ErrAlreadyQueued = errors.New("tasks: already queued")
	// ErrInvalidKey refuses an empty Unique key.
	ErrInvalidKey = errors.New("tasks: invalid unique key")
	// ErrNoHandler refuses registering a kind without a handler.
	ErrNoHandler = errors.New("tasks: kind has no handler")
)

// defaultTimeout is how long a handler may run unless Timeout says otherwise.
const defaultTimeout = time.Minute

// Kind is one sort of Task whose payload is a T. Define makes it, and it is a
// tango.TaskKind.
type Kind[T any] struct {
	name    string
	handler func(context.Context, T) error
	config  kindConfig
}

// KindOption changes one kind.
type KindOption func(*kindConfig)

type kindConfig struct {
	timeout     time.Duration
	maxAttempts int
	backoff     func(attempt int) time.Duration
}

// Timeout sets how long the kind's handler may run before its context is
// cancelled. The default, also for a value that is not positive, is one
// minute.
func Timeout(d time.Duration) KindOption {
	return func(c *kindConfig) { c.timeout = d }
}

// Define declares a kind of Task: its name, which is stored with every Task
// of the kind, and the handler that carries one out. A handler must be safe
// to run again for the same Task. The payload is stored as JSON.
//
// An app that handles the kind registers it from its App.Register with
// Registry.RegisterTaskKind; a process that only enqueues need not.
func Define[T any](name string, handler func(context.Context, T) error, opts ...KindOption) *Kind[T] {
	cfg := kindConfig{timeout: defaultTimeout, maxAttempts: defaultMaxAttempts, backoff: DefaultBackoff}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.timeout <= 0 {
		cfg.timeout = defaultTimeout
	}
	if cfg.maxAttempts <= 0 {
		cfg.maxAttempts = defaultMaxAttempts
	}
	if cfg.backoff == nil {
		cfg.backoff = DefaultBackoff
	}
	return &Kind[T]{name: name, handler: handler, config: cfg}
}

// TaskName is the kind's name.
func (k *Kind[T]) TaskName() string { return k.name }

// Validate refuses a kind that cannot be registered.
func (k *Kind[T]) Validate() error {
	if k == nil {
		return fmt.Errorf("%w: nil", ErrInvalidKind)
	}
	if err := validateKindName(k.name); err != nil {
		return err
	}
	if k.handler == nil {
		return fmt.Errorf("%w: %q", ErrNoHandler, k.name)
	}
	return nil
}

// RunTask decodes payload and calls the handler, under the kind's timeout.
func (k *Kind[T]) RunTask(ctx context.Context, payload []byte) error {
	var value T
	if err := json.Unmarshal(payload, &value); err != nil {
		// The stored payload will not change, so trying again cannot help.
		return Permanent(fmt.Errorf("tasks: %q: decode payload: %w", k.name, err))
	}
	ctx, cancel := context.WithTimeout(ctx, k.config.timeout)
	defer cancel()
	return k.handler(ctx, value)
}

func (k *Kind[T]) policy() policy {
	return policy{lease: k.config.timeout + leaseMargin, maxAttempts: k.config.maxAttempts, backoff: k.config.backoff}
}

// EnqueueOption changes one Enqueue.
type EnqueueOption func(*enqueueConfig)

type enqueueConfig struct {
	runAt  time.Time
	key    string
	unique bool
}

// At makes the Task due at t.
func At(t time.Time) EnqueueOption {
	return func(c *enqueueConfig) { c.runAt = t }
}

// After makes the Task due d from now.
func After(d time.Duration) EnqueueOption {
	return func(c *enqueueConfig) { c.runAt = time.Now().Add(d) }
}

// Unique adds the Task only if no Task of its kind with this key is waiting.
// The key is freed for good when a worker claims the Task, so an event that
// arrives while it runs adds a new one. Keys are compared byte for byte.
func Unique(key string) EnqueueOption {
	return func(c *enqueueConfig) { c.key, c.unique = key, true }
}

// Enqueue stores a Task of this kind with payload, due now unless an option
// says otherwise. Given the Store of an InTx callback, the Task is stored
// only if that transaction commits.
func (k *Kind[T]) Enqueue(ctx context.Context, store *db.Store, payload T, opts ...EnqueueOption) error {
	if k == nil {
		return fmt.Errorf("%w: nil", ErrInvalidKind)
	}
	if err := validateKindName(k.name); err != nil {
		return err
	}
	if store == nil {
		return fmt.Errorf("tasks: enqueue %q: nil Store", k.name)
	}
	var cfg enqueueConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.unique && cfg.key == "" {
		return fmt.Errorf("%w: kind %q", ErrInvalidKey, k.name)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("tasks: enqueue %q: encode payload: %w", k.name, err)
	}
	if err := insert(ctx, store, k.name, data, cfg); err != nil {
		return fmt.Errorf("tasks: enqueue %q: %w", k.name, err)
	}
	return nil
}

func validateKindName(name string) error {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > maxKindLength {
		return fmt.Errorf("%w: %q", ErrInvalidKind, name)
	}
	return nil
}
