# Tasks or jobs

tanGO has two ways to run work outside a request. They are not alternatives for the same thing, and picking the wrong one is the usual mistake.

- A [**Job**](background-jobs.md) is a function that runs on an interval, in every process, for as long as the server is up. Nothing is stored.
- A [**Task**](tasks.md) (experimental) is one unit of work stored in your database, that a worker carries out later, once or several times, until it succeeds or is given up on.

## The difference in one table

| | Job | Task |
|---|---|---|
| Starts | on a timer | when your code calls `Enqueue`, now or at a time you choose |
| Recurs | yes, every interval | no: there is no cron, and a Task is deleted when it succeeds |
| Stored | no | yes, one row in `task_record` until it succeeds |
| After a crash or restart | the next tick runs it again; a missed tick is missed | still there, and run by the next worker that starts |
| On failure | logged; the next tick tries again | retried with a growing wait, ten attempts by default, then kept as dead for you to inspect |
| Processes | every process runs every Job | one worker holds a Task at a time; it runs at least once |
| Created inside a transaction | no | yes: `Enqueue` on the store of an `InTx` callback stores the Task only if the transaction commits |
| Needs a migration | no | yes, once, for the `tasks` table |
| Status | covered by the compatibility promise | [experimental](tasks.md#what-experimental-means) |

## Which one

Ask what the work is tied to.

- **Tied to the clock**, and the same for everybody: pruning expired sessions, refreshing a cache, a nightly reconciliation. Use a **Job**. If a tick is missed nothing is lost, because the next one does the same work.
- **Tied to something that happened**, and it must not be lost: send the welcome mail after a sign-up, call a webhook after an order, notify someone in ten minutes. Use a **Task**. The event is a row, so it survives a restart, and a failure is retried instead of dropped.
- **Both**: a nightly pass that finds the accounts that need a reminder, and mails each. Use a **Job to find and Tasks to do**, as below.

When a handler's failure would be noticed by a customer, or an effect must not be lost on a deploy, that is a Task. When it would not be noticed until the next tick, that is a Job.

## A Job that finds, Tasks that do

A Job that loops over rows and does slow or unreliable work for each has two problems: one failure stops the loop or is swallowed, and a restart in the middle loses the rest. Let the Job keep the schedule and make each row's work a Task:

```go
remind := tasks.Define("reminders.send", func(ctx context.Context, p reminder) error {
	// load the account, send the reminder: safe to run twice
	return nil
})
if err := registry.RegisterTaskKind(remind); err != nil {
	return err
}
return registry.RegisterJob(tango.Job{
	Name:     "find-reminders",
	Interval: time.Hour,
	Run: func(ctx context.Context) error {
		ids, err := dueReminders(ctx) // your query
		if err != nil {
			return err
		}
		for _, id := range ids {
			err := remind.Enqueue(ctx, store, reminder{AccountID: id}, tasks.Unique(fmt.Sprint(id)))
			if err != nil && !errors.Is(err, tasks.ErrAlreadyQueued) {
				return err
			}
		}
		return nil
	},
})
```

`tasks.Unique` matters here. Every process runs the Job, and the Job runs again an hour later. While a Task for an account is still waiting, another `Enqueue` with the same key adds nothing and returns `tasks.ErrAlreadyQueued`, which is not a failure. Once a worker has claimed the Task, the key is free again, so an account that is still due after a slow run gets a new Task.

## Moving a Job to a Task

Move work, not the schedule. A Job that does one thing for the whole application (prune, refresh) stays a Job. Move a Job's work when it handles rows one by one and a lost or failed row matters. Do it in this order:

1. **Describe one unit of work as a payload.** A small struct with ids, not the data and never a secret: the payload is stored as JSON and anyone who can read the table or sign in to the admin can read it.
2. **Move the body into a handler** with `tasks.Define`, taking the payload and a context. Load the rows again inside it instead of trusting copies in the payload, and make a second run harmless: a Task runs at least once. Return `tasks.Permanent(err)` for what a retry cannot fix, such as a row that no longer exists.
3. **Register the kind** from the app's `Register` with `registry.RegisterTaskKind`, and install `tasks.New(store)` before it in `InstalledApps`.
4. **Replace the loop's work with `Enqueue`**, inside the same `InTx` as the change that caused it where there is one, and with `tasks.Unique` where the Job runs on a timer.
5. **Run `tango makemigrations`, then `tango migrate`.** `tango check` fails while a kind is declared and `tasks.New` is not installed.
6. **Deploy the handler first.** A process only runs kinds it registered, so during a rolling deploy an older process leaves newer kinds alone, and Tasks wait. Deploy the processes that handle the kind before, or together with, those that enqueue it.
7. **Keep the Job until the old work has drained**, then shrink it to the part that finds work.

A Job that must also run once at start, or a Task that must repeat on a schedule, is not a Task: use a Job that enqueues.

## When neither fits

Tasks have no priorities, no cron, no results and no way to cancel one by id, and they never promise exactly once. A system that needs those belongs on a queue built for it. See the [limits of Tasks](../limitations.md#durable-tasks-experimental) and, for running both in several processes, [running more than one instance](running-more-than-one-instance.md).
