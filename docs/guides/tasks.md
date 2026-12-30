# Durable tasks

**Experimental.** A Task is work you ask to have done later, kept in your own database until it has succeeded. It survives a restart, unlike a [background job](background-jobs.md), which recurs on an interval and lives only in the process.

New to Tasks? Build one in [your first durable Task](tasks-walkthrough.md). Not sure a Task is what you want? See [Tasks or jobs](tasks-or-jobs.md). Running them for real: [Tasks in production](tasks-in-production.md). Testing them: [testing Tasks](testing-tasks.md).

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

## Tasks that were given up on

A Task that fails for good stays in the table, marked dead, with its last error. You can list, requeue and delete them in Go:

```go
dead, err := tasks.Dead(ctx, store, 50)          // newest first; limit 0 means 100
err = tasks.Requeue(ctx, store, dead[0].ID)      // due now, no attempts spent, error cleared
err = tasks.Delete(ctx, store, dead[1].ID)
stuck, err := tasks.Unhandled(ctx, store, handled, 50) // waiting Tasks whose kind is not in handled
```

`Requeue` works on dead Tasks only. `Delete` removes a dead Task or a waiting one that no worker holds; a Task being run is left alone. Both return `tasks.ErrNoSuchTask` for a Task that is not there or cannot be changed. They are raw SQL on purpose: a Task row must not be written with `Store.Update`, which would blank its unique key.

### In the admin

```go
import "github.com/angvp/tango/tasks/taskadmin"

taskadmin.Register(registry, store) // before admin.New, after the apps that declare kinds
```

This adds a staff-only page at `/admin/tasks/` (or under the path given to `admin.WithPath`), listed in the sidebar. It shows the dead Tasks with their kind, attempts, time of death, last error and payload, and a Requeue and a Delete button for each. A second table lists the waiting Tasks whose kind this application does not declare, such as the Tasks of a kind you removed: another process may run them, and if none does they wait for ever, so the page lets you delete them. Every form needs the admin's CSRF token; each table shows at most 100 rows; payloads, errors and kinds are escaped, and a payload longer than 1000 bytes is cut.

The payload is stored as it was enqueued, so staff see what the Task holds: for `accounts.WithTasks` that is an address (a reset) or an account id (a verification), never a token. Anyone who can sign in to the admin can read it, so register the page only where they may.

## Mail that survives a restart

```go
tasks.New(store, tasks.WithMail(sender))   // in InstalledApps

err := tasks.EnqueueMail(ctx, tx, mail.Message{From: from, To: to, Subject: "Your order shipped", Text: body})
```

The worker sends the stored message through `sender`. A failure `mail.Temporary` calls temporary (a dropped connection, a timeout, an SMTP 4xx reply) is retried like any other. Anything else goes to dead-letter at once: an SMTP 5xx refusal, an invalid message and any error `Temporary` cannot classify. A `Sender` of your own should return errors that say which they are; see [retrying a failed send](mail.md#retrying-a-failed-send). The error kept with a dead Task has the recipient and the body removed.

`EnqueueMail` without `tasks.WithMail` in some process that runs Tasks stores a Task nobody claims: it waits, and shows under the admin page's unhandled Tasks.

The whole message, body and attachments, sits in your database, so queue only mail without a secret: a password-reset link is made by a kind of your own when it runs, as `accounts` does. `tasks.WithMail` takes the same options as `tasks.Define` (`Timeout`, `MaxAttempts`, `Backoff`).

## What experimental means

The [compatibility promise](../compatibility.md#what-is-not-covered) does not cover Tasks: a minor release may change the `tasks` API, `Registry.RegisterTaskKind` and `tango.TaskKind`, and the model that stores them, without a deprecation window. It is tested on SQLite, PostgreSQL and MySQL, and the first release to carry it is v0.13.0.

In practice:

- **A change to the table arrives as a migration.** Read the changelog before each minor upgrade, run `tango makemigrations`, and apply what it writes, as for any model you own.
- **Your payloads are yours.** The JSON of your own payload types is stored as you defined it; only the way tanGO stores and runs it can change.
- **Keep the use in one place.** Call `tasks.Define` and `Enqueue` from a small set of functions of your own, so an API change is an edit in one file. Write rows only through the package's functions, never with `Store.Update` on `TaskRecord`, and treat the column names in your own monitoring queries as something that can change.
- **Plan for the limits.** At least once, no priorities, no cron, no results and no cancelling by id: see the [limitations](../limitations.md#durable-tasks-experimental). If you need those, Tasks are not the tool yet.

The page does not say when Tasks stop being experimental, because that has not been decided. When it is, the changelog and [compatibility](../compatibility.md) will say so.

## Runnable references

[Your first durable Task](tasks-walkthrough.md) is a complete program, small enough to read in a minute and verified to run. [`examples/realtime-chat`](../../examples/realtime-chat) is the larger one: it mails a member what they missed in a room: one waiting Task per member and room (`tasks.Unique`), a short delay for mentions and direct messages and a longer one for everything else (`tasks.After`), and a handler that works out what is still unread when it runs and queues the mail and its marker in one transaction. The same design runs with real accounts, a separate worker process and a killed worker in the dogfood chat described in the [limitations](../limitations.md#durable-tasks-experimental).

## A separate worker process

By default the web process runs Tasks too. To run them elsewhere, start the same binary in two roles:

- `./app -worker` serves no HTTP and runs no `Job`, only the application's lifecycles, including the worker, until it gets an interrupt or SIGTERM. It needs `tango.DispatchFlags` in `main`, as every generated project has.
- `TANGO_TASKS_WORKER=off ./app` serves HTTP and leaves Tasks to others. The variable is read by the web process only: `-worker` always runs them.

A worker process runs every lifecycle your application registered, because handlers may depend on them, but not `Job`s: those run in the web processes, as ever. Two worker processes, or a worker and web processes, can share one database.

Several instances can share one database: two workers do not hold the same Task while its lease lasts.
