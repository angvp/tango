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
// Experimental: a failed Task is retried when its lease ends, with no limit
// yet.
package tasks
