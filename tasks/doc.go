// Package tasks is a durable queue of work kept in the application's own
// database: a Task is a kind and a JSON payload that a host asks to have
// done later.
//
// Declare each kind once with Define, enqueue with the value it returns,
// register the kind from the app that handles it with
// Registry.RegisterTaskKind, and install New. The package's model is migrated
// like any other app's.
//
// A Task runs at least once: a handler must be safe to run again.
//
// A failed Task is retried with backoff until it is given up on, when it is
// dead: kept, and no longer run.
//
// Experimental.
package tasks
