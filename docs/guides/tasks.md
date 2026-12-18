# Durable tasks

**Experimental.** A Task is work you ask to have done later, kept in your own database until it has succeeded. It survives a restart, unlike a [background job](background-jobs.md), which recurs on an interval and lives only in the process.

## Declare a kind

A kind is a name, a payload type and a handler:

```go
type Welcome struct{ AccountID int64 }

var SendWelcome = tasks.Define("welcome", func(ctx context.Context, p Welcome) error {
	// look up the account and send the mail
	return nil
})
```

## Install and register

Add `tasks.New(store)` to `InstalledApps`, then run `tango makemigrations` and `tango migrate`. The app that handles a kind registers it from its own `App.Register`:

```go
tango.NewApp("accounts_mail", func(r *tango.Registry) error {
	return r.RegisterTaskKind(SendWelcome)
})
```

A blank or overlong name, a missing handler or a repeated name fails registration.

## Enqueue

```go
err := store.InTx(ctx, func(tx *db.Store) error {
	if err := tx.Create(ctx, meta, &account); err != nil {
		return err
	}
	return SendWelcome.Enqueue(ctx, tx, Welcome{AccountID: account.ID})
})
```

Inside `InTx` the Task is stored only if the transaction commits. Delay it with `tasks.After(d)` or `tasks.At(t)`.

Put in the payload what is wanted (which account, what for), never a token or other secret: the payload is readable in the database. Generate those in the handler.

### One waiting Task per key

```go
err := Digest.Enqueue(ctx, store, payload, tasks.After(5*time.Minute), tasks.Unique("ana/room-7"))
if errors.Is(err, tasks.ErrAlreadyQueued) {
	// The waiting Task will cover this event too.
}
```

While a Task of the kind with that key waits for its first run, another `Enqueue` with it adds nothing and returns `tasks.ErrAlreadyQueued`. Inside `InTx` the transaction stays usable: do not return that error from the callback unless you want to roll back. Claiming a Task frees its key for good, so an event that arrives while it runs, or between its retries, creates a new Task. A due time is not moved by a later `Enqueue`; use different keys for things with different urgency.

## How they run

The worker starts with the application under `tango.ServeContext` (not `tango.Serve`, which runs no lifecycle). It runs up to four Tasks at once and looks for due ones every second (`tasks.PollInterval`). It only takes kinds registered in its own process, so during a rolling deploy an older process leaves newer kinds alone.

- **At least once.** A process can die after the work and before recording it, so a handler must be safe to run again.
- **Timeout.** A handler's context is cancelled after one minute, or `tasks.Timeout(d)`. A handler must honour its context: a Task held past its lease (the timeout plus 30 seconds) is taken by another worker.
- **Concurrency.** Four at once; `tasks.New(store, tasks.Concurrency(n))` changes it.
- **Shutdown.** The worker stops taking Tasks and waits for the running ones within the shutdown timeout, then cancels them and releases them without counting the attempt.

## Failures

An error or a panic is a failed attempt. The Task is tried again after a growing wait: by default ten seconds, doubling up to an hour, each shortened at random by up to half. `tasks.Backoff` replaces that.

After ten attempts (`tasks.MaxAttempts`) the Task is **dead**: it is no longer run and stays in the table with `DeadAt` and `LastError` until someone removes it. A handler that knows retrying is useless returns `tasks.Permanent(err)` and its Task is dead at once. So is one whose stored payload no longer decodes into the kind's type, so change a payload type only in ways old payloads still decode into.

`LastError` and the logs hold the error's text as your handler returned it. Keep tokens, passwords and message bodies out of your errors.

Each run is counted in `tango_tasks_runs_total` with the labels `kind` and `outcome` (`success`, `retry`, `dead`, `released`). A retry logs `tango.tasks.failed` and a dead Task logs `tango.tasks.dead`, with the logger given to `ServeContext`.

## A separate worker process

By default the web process runs Tasks too. To run them elsewhere, start the same binary in two roles:

- `./app -worker` serves no HTTP and runs no `Job`, only the application's lifecycles, including the worker, until it gets an interrupt or SIGTERM. It needs `tango.DispatchFlags` in `main`, as every generated project has.
- `TANGO_TASKS_WORKER=off ./app` serves HTTP and leaves Tasks to others. The variable is read by the web process only: `-worker` always runs them.

A worker process runs every lifecycle your application registered, because handlers may depend on them, but not `Job`s: those run in the web processes, as ever. Two worker processes, or a worker and web processes, can share one database.

Several instances can share one database: two workers do not hold the same Task while its lease lasts.
