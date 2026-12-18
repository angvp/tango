# Agent Recipe: Durable Tasks

Use this when work must survive a restart or a crash and be retried: sending an email, notifying someone later, calling an unreliable service. For recurring in-process maintenance use `jobs.md` instead. The package is experimental.

Canonical example: `examples/realtime-chat` (`examples/realtime-chat/service.go`: a delayed, unique, grouped Task that mails what is unread). Human guides: `docs/guides/tasks.md`, with `docs/guides/tasks-walkthrough.md` (a complete program), `docs/guides/tasks-or-jobs.md` (choosing, and moving a Job), `docs/guides/tasks-in-production.md` (sizing, watching, dead Tasks) and `docs/guides/testing-tasks.md`; limits: `docs/limitations.md` ("Durable tasks").

## Build

- Declare the kind once: `tasks.Define("pkg.name", handler)` with a small typed payload. Register it from the app's `Register` with `registry.RegisterTaskKind(kind)`.
- Install `tasks.New(store, ...)` in `InstalledApps` before the apps that declare kinds. Without it `tango check` fails.
- Enqueue with `kind.Enqueue(ctx, store, payload, ...)`, or inside `store.InTx` so the Task exists only if the change commits. Use `tasks.After` or `tasks.At` to delay and `tasks.Unique(key)` to keep one waiting Task per key (`tasks.ErrAlreadyQueued` is not a failure).
- Make the handler safe to run twice. Return `tasks.Permanent(err)` for what a retry cannot fix; anything else is retried with backoff, ten attempts by default.
- Mail: `tasks.New(store, tasks.WithMail(sender))` and `tasks.EnqueueMail(ctx, tx, message)`. For `accounts`, opt in with `accounts.WithTasks()`, which needs `accounts.WithMail`.
- Give a long handler a `tasks.Timeout`: the lease is that timeout plus 30 seconds.
- To run Tasks apart from HTTP, start `./app -worker`, and set `TANGO_TASKS_WORKER=off` on the web processes. Install `tasks/taskadmin` to requeue or delete Tasks that were given up on.
- Tests: build the registry on a migrated database, call `registry.RunRegistration()`, start the `Lifecycles`, set `tasks.PollInterval` short, wait on a channel with a timeout and not a sleep, and give the kind a short `tasks.Backoff` to test a retry. `docs/guides/testing-tasks.md` has a complete test.
- A Job that loops over rows and does unreliable work per row: keep the Job to find the rows and enqueue one Task each with `tasks.Unique(key)`, treating `tasks.ErrAlreadyQueued` as success (`docs/guides/tasks-or-jobs.md`).

## Don't

- Do not put a secret, a token or a password in a payload or a queued mail: the database and the admin page show it. Build the link when the Task runs, as `accounts` does.
- Do not write `TaskRecord` rows with `Store.Update` in production code (it clears the unique key); use the functions in `tasks`.
- Do not use `EnqueueMail` in a process where no `tasks.WithMail` runs: the Task waits and shows as unhandled.
- Do not promise exactly-once delivery, priorities, cron or results.
- Do not call the feature stable: it is experimental until the compatibility page says otherwise.
