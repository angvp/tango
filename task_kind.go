package tango

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

var (
	// ErrDuplicateTaskKind is returned by Registry.RegisterTaskKind when a
	// kind with the same name has already been registered.
	ErrDuplicateTaskKind = errors.New("tango: duplicate task kind")
	// ErrNilTaskKind is returned by Registry.RegisterTaskKind for a nil kind.
	ErrNilTaskKind = errors.New("tango: nil task kind")
)

// TaskKind is one sort of durable Task and the handler that carries it out,
// as tasks.Define makes it. Experimental.
type TaskKind interface {
	// TaskName is the name stored with every Task of the kind.
	TaskName() string
	// Validate reports why the kind cannot be registered, or nil.
	Validate() error
	// RunTask carries out one Task, given its payload as stored.
	RunTask(ctx context.Context, payload []byte) error
}

// RegisterTaskKind declares, from an App.Register, a kind of Task this
// application can carry out. The worker tasks.New installs runs the kinds
// every installed app declared. Experimental.
func (r *Registry) RegisterTaskKind(kind TaskKind) error {
	if kind == nil {
		return ErrNilTaskKind
	}
	if err := kind.Validate(); err != nil {
		return fmt.Errorf("tango: register task kind: %w", err)
	}
	name := kind.TaskName()
	for _, existing := range r.taskKinds {
		if existing.TaskName() == name {
			return fmt.Errorf("%w: %q", ErrDuplicateTaskKind, name)
		}
	}
	r.taskKinds = append(r.taskKinds, kind)
	return nil
}

// TaskKinds returns a copy of every registered TaskKind, in registration
// order. Experimental.
func (r *Registry) TaskKinds() []TaskKind {
	return slices.Clone(r.taskKinds)
}

// taskRecordModel is the name of the model tasks.New registers, the table
// every Task is stored in.
const taskRecordModel = "TaskRecord"

// taskChecks fails when an app declared a kind of Task but nothing installed
// tasks.New: Enqueue would then fail at run time for want of a table, and
// nothing would run the Task anyway.
func (r *Registry) taskChecks() []AppCheck {
	if len(r.taskKinds) == 0 {
		return nil
	}
	if _, ok := r.Models().Get(taskRecordModel); ok {
		return nil
	}
	names := make([]string, len(r.taskKinds))
	for i, kind := range r.taskKinds {
		names[i] = kind.TaskName()
	}
	return []AppCheck{{
		Description: "tasks are installed for the kinds apps declared",
		Err:         fmt.Errorf("task kinds %q are declared but tasks.New is not in InstalledApps, so they are never queued or run", names),
	}}
}
