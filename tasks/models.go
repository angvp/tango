package tasks

import (
	"fmt"
	"sync"
	"time"

	"github.com/angvp/tango/model"
)

// maxKindLength is the longest kind name, in characters.
const maxKindLength = 100

// TaskRecord is one Task waiting in the database. A host does not write it
// directly: Enqueue does.
type TaskRecord struct {
	ID   int64  `tango:"pk"`
	Kind string `tango:"varchar=100"`
	// Payload is the Task's data as JSON.
	Payload string `tango:"json"`
	// RunAt is the earliest instant the Task may run, in UTC.
	RunAt    time.Time `tango:"index"`
	Attempts int
	// LockedUntil is when the current claim's lease ends; zero when no
	// worker holds the Task.
	LockedUntil time.Time
	// Claim names the claim that holds the Task, so a worker whose lease
	// expired cannot settle another's.
	Claim string `tango:"varchar=32"`
	// DeadAt is when the Task was given up on; zero while it may still run.
	DeadAt time.Time
	// LastError is why the latest attempt failed.
	LastError string
	// UniqueKey is set while a Task given Unique is waiting for its first
	// claim: a digest of its kind and key.
	UniqueKey string    `tango:"varchar=64,unique"`
	CreatedAt time.Time `tango:"created"`
}

// taskRecordMeta is the model's metadata, independent of the host's model
// registry, so Enqueue works on any Store.
var taskRecordMeta = sync.OnceValue(func() model.ModelMeta {
	registry := model.NewRegistry()
	if err := registry.Register(TaskRecord{}); err != nil {
		panic(fmt.Sprintf("tasks: built-in model is invalid: %v", err))
	}
	meta, ok := registry.Get("TaskRecord")
	if !ok {
		panic("tasks: built-in model didn't register")
	}
	return meta
})
