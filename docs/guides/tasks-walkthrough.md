# Your first durable Task

**Experimental.** This builds one small program, runs it, and shows the one thing a Task does that a [background job](background-jobs.md) does not: it waits in your database until something has done it. The program is a sign-up that sends a welcome message. The sign-up and the Task are stored in one transaction, so there is never an account without its welcome, or a welcome for an account that was not saved.

The complete reference is the [tasks guide](tasks.md). This page is the shortest path through it.

## The program

Start from an empty Go module that has a `migrations/migrations.go` holding `var Migrations = []migration.Migration{}`, or from a project made by `tango newproject`, whose `main.go` you replace. Put this in `main.go`, with your module's name in place of `welcomer` in the import:

```go
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/tasks"

	"welcomer/migrations"

	_ "modernc.org/sqlite"
)

type Account struct {
	ID    int64  `tango:"pk"`
	Email string `tango:"unique"`
}

// welcome is the payload: which account, never a secret.
type welcome struct{ AccountID int64 }

type signupRequest struct {
	Email string `json:"email"`
}

type welcomes struct {
	store *db.Store
	meta  model.ModelMeta
	send  *tasks.Kind[welcome]
	// notify delivers the welcome. A test replaces it.
	notify func(to string) error
}

func newWelcomes(store *db.Store, opts ...tasks.KindOption) *welcomes {
	w := &welcomes{store: store, notify: func(to string) error {
		slog.Info("welcome sent", "to", to)
		return nil
	}}
	w.send = tasks.Define("welcomes.send", w.sendWelcome, opts...)
	return w
}

func (w *welcomes) Name() string { return "welcomes" }

func (w *welcomes) Register(registry *tango.Registry) error {
	if err := registry.Models().Register(Account{}); err != nil {
		return err
	}
	meta, ok := registry.Models().Get("Account")
	if !ok {
		return errors.New("Account is not registered")
	}
	w.meta = meta
	if err := registry.RegisterTaskKind(w.send); err != nil {
		return err
	}
	return registry.Routes().Include("/", tango.URLs{
		tango.Path("POST", "/signup", w.signup, tango.Name("signup")),
	})
}

// signup creates the account and the Task in one transaction: either both
// exist or neither does.
func (w *welcomes) signup(ctx *tango.Context) error {
	var req signupRequest
	if err := ctx.Bind(&req); err != nil {
		return err
	}
	account := Account{Email: req.Email}
	err := w.store.InTx(ctx.Context(), func(tx *db.Store) error {
		if err := tx.Create(ctx.Context(), w.meta, &account); err != nil {
			return err
		}
		return w.send.Enqueue(ctx.Context(), tx, welcome{AccountID: account.ID})
	})
	if err != nil {
		return err
	}
	return ctx.JSON(201, account)
}

// sendWelcome may run twice for one account, so it must be harmless then.
func (w *welcomes) sendWelcome(ctx context.Context, p welcome) error {
	var account Account
	if err := w.store.Get(ctx, w.meta, p.AccountID, &account); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return tasks.Permanent(err) // the account is gone: retrying cannot help
		}
		return err // a database error: try again later
	}
	return w.notify(account.Email) // an error is retried with backoff
}

func config(store *db.Store) tango.Config {
	cfg := tango.LoadConfigFromEnv(tango.WithPortFromEnv())
	cfg.InstalledApps = []tango.App{
		tasks.New(store),
		newWelcomes(store),
	}
	return cfg
}

func run() error {
	dsn, err := tango.LoadDBConfigFromEnv()
	if err != nil {
		return err
	}
	sqlDB, err := sql.Open(dsn.Driver, dsn.Source)
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	cfg := config(db.NewStore(sqlDB, dsn.Dialect))
	// -check, -migrate and -worker are tanGO's flags.
	if handled, err := tango.DispatchFlags(cfg, sqlDB, dsn.Dialect, migrations.Migrations); handled || err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return tango.ServeContext(ctx, cfg, sqlDB, dsn.Dialect)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

Read it in four parts:

- `welcome` is the payload: the id of the account, never a token or a password. The payload is stored as JSON and is readable in the database.
- `tasks.Define("welcomes.send", w.sendWelcome)` names the kind and its handler. The name is stored with every Task, so keep it stable.
- `signup` creates the account and calls `Enqueue` on the transaction's store. If the transaction fails, the Task is never stored.
- `sendWelcome` loads the account again instead of trusting a copy in the payload. It returns `tasks.Permanent` for an account that no longer exists, because retrying cannot fix that; any other error is retried with a growing wait.

`tasks.New(store)` comes first in `InstalledApps`, before the app that declares the kind.

## Create the table and run it

`tasks.New` adds a table to your schema. Generate and apply the migration like any other:

```sh
tango makemigrations
tango migrate
go run . -check
go run .
```

`makemigrations` writes one file for `tasks` and one for your own `Account`. In another terminal:

```sh
curl -s -X POST -H 'Content-Type: application/json' -d '{"email":"ana@example.com"}' http://localhost:8000/signup
```

The server log shows `welcome sent to=ana@example.com` within a second: the worker looks for due Tasks every second.

## See it survive

Stop the server, then start it again with the worker turned off in the web process:

```sh
TANGO_TASKS_WORKER=off go run .
```

Sign up again. The response comes back at once, and nothing is sent: the Task is waiting in the table.

```sh
sqlite3 app.db "SELECT kind, attempts FROM task_record"
# welcomes.send|0
```

(`app.db` is the default SQLite database; use your own client for PostgreSQL or MySQL.) Stop the server and start it normally, with `go run .`. The log now shows the welcome, and the table is empty: a Task that succeeds is deleted.

That is the difference from a `Job`. Had the process died between the sign-up and the send, the welcome would still have been sent by the next process that ran Tasks.

## Next

- Make it fail on purpose, and test that it is tried again: [testing Tasks](testing-tasks.md).
- Replace a `Job` that does work for each row: [Tasks or jobs](tasks-or-jobs.md#moving-a-job-to-a-task).
- Run it for real: [Tasks in production](tasks-in-production.md).
