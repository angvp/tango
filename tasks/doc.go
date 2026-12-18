// Package tasks is a durable queue of work kept in the application's own
// database: a Task is a kind and a JSON payload that a host asks to have
// done later.
//
// Declare each kind once with Define, enqueue with the value it returns, and
// install New in the application with every kind it has a handler for. The
// package's model is migrated like any other app's.
//
// Experimental: Tasks are stored but no release runs them yet.
package tasks
