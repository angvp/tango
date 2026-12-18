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
	// characters, and a nil Definition.
	ErrInvalidKind = errors.New("tasks: invalid kind")
	// ErrDuplicateKind refuses two definitions of one kind name in New.
	ErrDuplicateKind = errors.New("tasks: duplicate kind")
	// ErrNoHandler refuses a kind installed with New without a handler.
	ErrNoHandler = errors.New("tasks: kind has no handler")
)

// Kind is one sort of Task whose payload is a T. Define makes it.
type Kind[T any] struct {
	name    string
	handler func(context.Context, T) error
}

// Define declares a kind of Task: its name, which is stored with every Task
// of the kind, and the handler that carries one out. A handler must be safe
// to run again for the same Task. The payload is stored as JSON.
func Define[T any](name string, handler func(context.Context, T) error) *Kind[T] {
	return &Kind[T]{name: name, handler: handler}
}

// Definition is a kind of any payload type, as New takes them. Only Define
// makes one.
type Definition interface {
	kindName() string
	hasHandler() bool
}

func (k *Kind[T]) kindName() string { return k.name }

func (k *Kind[T]) hasHandler() bool { return k.handler != nil }

// EnqueueOption changes one Enqueue.
type EnqueueOption func(*TaskRecord)

// At makes the Task due at t.
func At(t time.Time) EnqueueOption {
	return func(q *TaskRecord) { q.RunAt = t }
}

// After makes the Task due d from now.
func After(d time.Duration) EnqueueOption {
	return func(q *TaskRecord) { q.RunAt = time.Now().Add(d) }
}

// Enqueue stores a Task of this kind with payload, due now unless an option
// says otherwise. Given the Store of an InTx callback, the Task is stored
// only if that transaction commits.
func (k *Kind[T]) Enqueue(ctx context.Context, store *db.Store, payload T, opts ...EnqueueOption) error {
	if err := validateKindName(k.name); err != nil {
		return err
	}
	if store == nil {
		return fmt.Errorf("tasks: enqueue %q: nil Store", k.name)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("tasks: enqueue %q: encode payload: %w", k.name, err)
	}

	row := TaskRecord{Kind: k.name, Payload: string(data), RunAt: time.Now()}
	for _, opt := range opts {
		opt(&row)
	}
	row.RunAt = row.RunAt.UTC().Truncate(time.Microsecond)

	if err := store.Create(ctx, taskRecordMeta(), &row); err != nil {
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
