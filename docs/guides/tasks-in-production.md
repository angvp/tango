# Tasks in production

**Experimental.** This page is for the person who runs an application that uses [Tasks](tasks.md): where they run, how to size them, what to watch, and what to do when one is given up on. For the code, see the [tasks guide](tasks.md).

## Where they run

By default every web process also runs Tasks, as part of `tango.ServeContext`. Two settings change that:

- `./app -worker` starts the same binary with no HTTP server and no `Job`s, only the application's lifecycles, the Task worker included. It runs until it gets an interrupt or SIGTERM. It needs `tango.DispatchFlags` in `main`, as every generated project has.
- `TANGO_TASKS_WORKER=off` in a web process leaves Tasks to others. `-worker` runs them whatever the variable says.

Give Tasks their own process when a handler is slow or heavy, so that its work does not compete with requests. Keep them in the web process while the volume is small: one fewer thing to deploy. Either way, any number of processes can share one database, because two workers do not hold the same Task while its lease lasts.

A worker process does not run `Job`s: those stay in the web processes. See [running more than one instance](running-more-than-one-instance.md).

## Sizing

| Setting | Default | Where |
|---|---|---|
| Tasks one process runs at once | 4 | `tasks.New(store, tasks.Concurrency(n))` |
| How often an idle worker looks for due Tasks | 1 second | `tasks.PollInterval(d)` |
| A handler's time limit | 1 minute | `tasks.Timeout(d)` on the kind |
| Attempts before a Task is dead | 10 | `tasks.MaxAttempts(n)` on the kind |
| The wait between attempts | 10 seconds doubling to 1 hour, shortened at random by up to half | `tasks.Backoff(f)` on the kind |

Total capacity is the number of processes times their concurrency. What limits it is usually what a handler uses: the database pool, an upstream's rate limit, memory. Raise concurrency only after checking those.

An idle worker queries the database once per poll interval, in every process. With many processes, a longer `PollInterval` cuts that load, and costs latency: a Task that comes due while workers are idle waits up to one interval to be taken.

Workers compare a Task's due time with their own clock, so keep the clocks of the processes that run Tasks in sync.

## What to watch

**Metrics.** With a recorder installed (`tango.WithRecorder`, see [observability](observability.md)), each run adds 1 to `tango_tasks_runs_total` with the attributes `kind` and `outcome`. The outcomes are `success`, `retry`, `dead` and `released` (a run that shutdown cut short, which does not spend an attempt).

**Logs.** The logger given to `ServeContext` receives these events, at error level:

- `tango.tasks.failed`: an attempt failed and the Task will be tried again, with `kind`, `task`, `attempt` and `error`.
- `tango.tasks.dead`: the Task was given up on, with the same attributes.
- `tango.tasks.worker_error`: the worker could not reach the database or record an outcome.

Alert on `outcome="dead"` greater than zero, and on `tango.tasks.worker_error`. A steady trickle of `retry` is normal for an unreliable upstream; a burst of it for one `kind` is a problem with that kind.

**The queue.** There is no metric for how many Tasks are waiting, because the queue is a table you can ask. These queries use only `IS NULL`, `COUNT` and `MIN`, so they run unchanged on SQLite, PostgreSQL and MySQL:

```sql
-- Alive: waiting, delayed or running, with the oldest due time of each kind.
SELECT kind, COUNT(*), MIN(run_at) FROM task_record WHERE dead_at IS NULL GROUP BY kind;

-- Given up on, per kind.
SELECT kind, COUNT(*) FROM task_record WHERE dead_at IS NOT NULL GROUP BY kind;
```

`run_at` is in UTC. A Task that was enqueued with `tasks.After` has a `run_at` in the future, so it is the oldest `run_at` in the past that tells you work is not being done: when it is far behind now, the workers are too few, too slow or not running. A Task that has succeeded is deleted, so the table holds only what still has to happen and what was given up on.

`tasks.Unhandled(ctx, store, handled, limit)` lists the waiting Tasks whose kind no process of yours handles, which the admin page shows too.

## When a Task is dead

A Task becomes dead after its last attempt fails, when its handler returns `tasks.Permanent`, or when its payload no longer decodes into the kind's type. It is then never run again, and nothing removes it: it stays with `DeadAt` and `LastError` until you act.

1. Open the [admin page](tasks.md#in-the-admin) at `/admin/tasks/`, or call `tasks.Dead(ctx, store, 50)`. Read `LastError` and the payload.
2. Fix the cause: the handler, the upstream or the data.
3. `tasks.Requeue` the Task, which is due again at once with its attempts reset and its error cleared. Or `tasks.Delete` it, if the work is no longer wanted.

`LastError` is the error text as your handler returned it, so keep tokens, passwords and message bodies out of your errors. `EnqueueMail` Tasks keep their error with the recipient and body removed.

## Deploys and restarts

- **Shutdown.** On SIGTERM the worker stops taking Tasks and waits for the running ones for as long as the shutdown timeout (`tango.WithShutdownTimeout`, 15 seconds by default). Then it cancels them and puts them back without spending an attempt, so another worker can take them. Give your orchestrator a grace period longer than that timeout, and give a long handler a `tasks.Timeout` it can finish within.
- **A crash.** A worker that is killed, with no chance to stop, leaves its Task held. The Task is taken again once its lease is over, which is the handler's timeout plus 30 seconds: about 90 seconds for a default handler. There is no heartbeat to shorten that.
- **Rolling deploys.** A process only runs the kinds it registered. During a deploy, an older process leaves a newer kind alone, so Tasks of it wait until a newer process runs. Deploy the handler before, or with, the code that enqueues.
- **Changing a payload.** A Task is stored with the payload it had when it was enqueued. Change the payload type only in ways old payloads still decode into, such as adding a field. One that no longer decodes is dead at once.
- **Removing a kind.** Tasks of a kind that no process handles wait for ever. Delete them from the admin page's table of unhandled Tasks, or with `tasks.Delete`.
- **Restoring a backup.** Tasks live in your database, so a restore brings back Tasks that had already succeeded and been deleted since the backup. They run again. This is one more reason a handler must be safe to run twice.

## What it costs

Every Task is a row written when it is enqueued and deleted when it succeeds, in the database the application already uses. That is more write traffic on the primary, and the table is small as long as work keeps up. A payload is stored whole, so keep it to ids. Dead Tasks accumulate until someone deals with them, so look at them as often as you look at errors.

## Before you rely on it

The feature is [experimental](tasks.md#what-experimental-means): a minor release may change the API and the table, and the changelog says how. Read it before each minor upgrade, run `tango makemigrations`, and apply the migration it writes. The [limits](../limitations.md#durable-tasks-experimental) say what Tasks do not do.
