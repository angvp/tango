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

## How they run

The worker starts with the application under `tango.ServeContext` (not `tango.Serve`, which runs no lifecycle). It runs up to four Tasks at once and looks for due ones every second (`tasks.PollInterval`). It only takes kinds registered in its own process, so during a rolling deploy an older process leaves newer kinds alone.

- **At least once.** A process can die after the work and before recording it, so a handler must be safe to run again.
- **Timeout.** A handler's context is cancelled after one minute, or `tasks.Timeout(d)`. A handler must honour its context: a Task held past its lease (the timeout plus 30 seconds) is taken by another worker.
- **Failure.** An error or panic is logged as `tango.tasks.failed`, and the Task runs again when its lease ends. There is no attempt limit or dead-letter yet.
- **Shutdown.** The worker stops taking Tasks and waits for the running ones within the shutdown timeout, then cancels them and releases them without counting the attempt.

Several instances can share one database: two workers do not hold the same Task while its lease lasts.
