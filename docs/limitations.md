# Limitations

tanGO is still early. This page is the honest summary of where it stops, so you can decide whether that's fine for your project before investing in it. What each release promises not to break, and how breaking changes are announced, is in [Versioning and compatibility](compatibility.md).

## Non-goals

- **Relations are loaded explicitly, in two directions only.** A foreign key field such as `AuthorID int64 \`tango:"fk=Author"\`` is the base, and a relation field tagged `belongs_to=` or `has_many=` is loaded only when a query names it, with `Query.Preload`, `Store.Related` or `Store.RelatedMany`. A filter can go through one with `db.Has`, which chooses rows and loads nothing. See [relationships and admin foreign keys](guides/relationships-and-admin-foreign-keys.md#loading-related-rows). Those reads are the whole relation surface: no many-to-many, no has-one, no polymorphic relations, no reverse accessors (`author.Posts`), no lazy loading, no automatic joins, no ordering by a related field, no limit of children per parent, and no nested or cascading writes. Aggregates are narrow: `Store.Sum` (an integer column), `Store.SumDecimal` (a `model.Decimal` column) and `Store.GroupBy` (a row count, and optionally one sum, per value of one column) read a single model with the same `Query` as `Count` (see [sums and counts per key](guides/persistence-crud-and-raw-sql.md#sums-and-counts-per-key)). There is no average, minimum or maximum, no `HAVING`, and no grouping by more than one column. Joins, aggregates through relations and filters on a related row are written as SQL with `Store.Query`/`QueryRow` — see [where `Store` stops](guides/relationships-and-admin-foreign-keys.md#where-store-stops-and-raw-sql-begins).
- **An unset foreign key is `NULL`, not `0`.** Filtering `OwnerID = 0` never matches such a row; use `db.IsNull("OwnerID")` (see [grouped filters](guides/persistence-crud-and-raw-sql.md#grouped-filters-in-and-null)).
- **The admin's reads are fixed, with no raw-SQL escape hatch.** The changelist loads each labelled foreign-key column of a page with one related read, and a foreign-key `<select>` on a form lists every row of the related model in one read. The admin does not let a host replace these reads with a custom join or a limit, so a related model with many rows is loaded whole into its select, unless the field opts into `admin.Lookup`, which searches the related model instead. A lookup lists at most ten results with no paging and no total, and needs the related model registered with the admin; a foreign key without it keeps its select and the filter's cap of 100, and a read-only foreign key without it still loads the whole table. See [the admin's related labels](guides/relationships-and-admin-foreign-keys.md#admin-the-fk-select-and-related-labels).
- **Admin extensibility is deliberately narrow.** `admin.Widget`, the `Options` presentation fields, and `admin.WithBranding` (see [admin registration](guides/admin-registration.md)) cover per-field customization and two branding slots, and are best-effort (see [what is not covered](compatibility.md#what-is-not-covered)) — deliberately not inlines, general admin actions (the one built-in action is bulk delete), permission matrices, custom querysets, custom changelist views, or per-model admin subclassing. None of those are planned; each would be its own future milestone if ever built.
- **Admin column sort is one column at a time.** `Options.Sortable` sorts the changelist by one clicked column. There is no multi-column sort, no sorting by a foreign key's label (a foreign key is rejected, since it would sort by key) and no sorting by a synthetic `Display` column. On a narrow screen (below 768px) the changelist shows rows as cards and hides the header row, so there are no header links to click; a link that already carries `?o=` still sorts. See [column sort](guides/admin-registration.md#column-sort).
- **Text search is a plain match.** `db.Contains`, `db.StartsWith` and `db.EndsWith` do not ignore accents, rank results or use an ordinary index, and there is no full-text search. SQLite ignores case only in unaccented letters, so `garcía` does not find `GARCÍA` there. See [search for a text](guides/persistence-crud-and-raw-sql.md#search-for-a-text).
- **String order follows each engine's collation.** tanGO does not normalise text. The tables it creates on MySQL use `utf8mb4_bin`, which orders by character code, so `Zoe` comes before `ana` and `Álvaro` after both. SQLite gives the same order unless the column declares another collation. PostgreSQL follows the database's collation, so the same changelist can order accented or mixed-case values differently there. A table that tanGO did not create keeps its own collation.
- **Admin bulk delete is narrow on purpose.** `Options.BulkDelete` needs JavaScript (without it the controls stay hidden), never spans more than one page of rows, has no "select all matching", does not preview or count the rows a cascade will delete, and keeps no audit table, only one log event per delete. The confirmation exists only in the browser; the server's count and page-size checks, the CSRF token and the staff check bound a forged request, but an account holding a valid token can post a page of keys without the dialog, as it can delete rows one at a time today. A string primary key literally named `delete-selected` would collide with the route, as `new` does. See [bulk delete](guides/admin-registration.md#bulk-delete).
- **The admin's change history covers the admin only.** With `admin.WithHistory()`, a change your own code, the CLI or an admin page of your own makes leaves no record. It is a convenience for staff, not evidence: anyone who can write to the database can change it. It cannot restore an earlier version of a row, cannot be exported from the admin, and any staff account can read all of it. See [change history](guides/admin-registration.md#change-history).
- **Contributed migrations require explicit concatenation, not automatic discovery.** A reusable app can ship its own `Migrations` var, generated with a throwaway harness inside its own repo; the host project's `main.go` must explicitly concatenate it with the host's own `migrations.Migrations` before calling `DispatchFlags`/`ApplyPending`/`RollbackLast` — tanGO never scans installed apps for migrations on its own. See [reusable apps](guides/reusable-apps.md).
- **Renames must be declared, and only supported type changes are generated.** Field and model renames are supported, but only when you declare them (`tango makemigrations --rename app.Model.Field=NewField` or `--rename app.Model=NewModel`); tanGO never infers one, and an undeclared rename is refused as an unauthorised drop. A field's type can change only by a Widening type change (`integer` to `real` or `text`, `real` to `text`, `boolean` to `integer` or `text`, `varchar(n)` to `text` or to a larger `varchar`, and removing `int4` or `naive`, see [exact-schema limits](#exact-schema-limits)) or by a narrowing of a string (`text` to `varchar(n)`, or a smaller `varchar`), which checks the data first and never truncates it (and needs a table with a single primary-key column, so a table with a composite key cannot be narrowed by a migration); any other type change, a change to which field is the primary key, or to a foreign key's target, makes `tango makemigrations` refuse with an error naming each such field, and write nothing.
- **`tango shell` runs an interpreter that knows an older Go than your project.** It uses Yaegi, pinned at v0.16.3, which understands Go 1.21 and 1.22. Valid current Go can fail in it: the `min`, `max` and `clear` builtins, inferring the type arguments of some generic functions, and ranging over a function. The shell reports these with a pointer to its list and keeps the session going, and `help()` shows the list. Values of your own types are supported across its helper boundary only as plain values, maps, slices and errors. It is a local developer tool that runs code with your project's credentials, not a sandbox or a remote administration surface. See the [shell guide](guides/shell.md#what-the-interpreter-cannot-run).
- **No `tango newproject`/`newapp` interactive wizard.** Both are non-interactive, single-shot scaffolding commands; there's no guided multi-step prompt flow.

## Durable tasks

- **At least once, never exactly once.** A Task can run again after a crash, a lease that expired or a send whose reply was lost. Write handlers so a second run is harmless; `EnqueueMail` in a transaction with the marker that says what was mailed is the pattern ([the chat example](../examples/realtime-chat)).
- **A crashed worker's Task waits out its lease.** The lease is the handler's timeout plus 30 seconds, fixed, with no heartbeat: after `kill -9` the Task runs again once that time has passed (about 40 seconds with a 10 second timeout). A shutdown that outlasts the drain window releases the Task without spending an attempt.
- **A unique key holds only among waiting Tasks.** Once a Task is claimed, the same key can be queued again, so a Task that is running does not stop the next one.
- **No priorities, no cron, no results, no cancelling a Task by id.** Recurring work stays with `tango.Job` ([background jobs](guides/background-jobs.md)); a Task that must report back writes its result where your application can read it.
- **The payload is stored in the clear**, and anyone who can sign in to the admin can read it on the dead-letter page. A Task records intent, never a secret.
- **Dead Tasks stay** until someone requeues or deletes them; nothing expires them.
- **One database.** Tasks live in the database the application uses, and share its load. SQLite, PostgreSQL and MySQL are supported.
- **Choosing and operating.** [Tasks or jobs](guides/tasks-or-jobs.md) says when a Task is the wrong tool, and [Tasks in production](guides/tasks-in-production.md) says what to watch.
- **Rooms stay per process.** A chat that notifies absent members keeps who is present in memory, so the Task decides from what was read, not from presence ([multiple instances](guides/running-more-than-one-instance.md)).

## Agent tools over MCP (experimental)

The [compatibility page](compatibility.md#experimental-features) says when this ends.

- **Tools only.** No resources, prompts, progress, streaming, `stdio` transport or OAuth sign-in; a client is configured with a token you issue ([guide](guides/mcp.md)).
- **A call is two requests**, `/mcp` and the route, so global middleware runs for both.
- **Token authentication only.** Cookies are never forwarded, so a route behind a cookie session cannot be used as a tool.
- **No approval step.** The server runs any call the route allows; asking a person first is up to the client.
- **Results are held in memory**, up to 1 MiB each.

## HTML forms (experimental)

The [compatibility page](compatibility.md#experimental-features) says when this ends.

- **No sub-forms, rules across fields or custom rules in tags.** The View checks those and calls `AddError` ([guide](guides/forms.md#your-own-errors)).
- **A refused form loses its files.** They are deleted, and the visitor chooses them again.
- **One translated text per rule.** An `i18n` catalog cannot word a rule differently for each field.

## Security boundaries

- **`csrf.Protect` guards what you mount it on, not the whole app.** It is middleware, so a route outside the group it wraps is unprotected, and there is no switch that turns it on everywhere. Protect a group with `tango.WithMiddleware` and exempt the bearer routes by header ([guide](guides/csrf.md#protect-a-group-exempt-a-bearer-api)). `accounts` and the admin keep their own tokens and are not covered by it.
- **Admin has a real session-cookie login, bcrypt-hashed accounts, CSRF protection on every form, and rate-limited login attempts** — but it is still an internal-tool admin, not a full production auth system. There's no account lockout (only rate limiting), no idle timeout or "remember me" (sessions have a fixed lifetime from login), no password reset via email, and no admin-UI account management (`tango admin create/resetpassword/deactivate` is CLI-only, by design — see [admin registration](guides/admin-registration.md)). It's suitable for a trusted, low-traffic internal tool behind TLS — not a public-facing admin panel; tanGO provides no network-layer protection of its own.
- **The login rate limiter is in-memory and per-process.** It resets on restart and isn't shared across multiple server instances behind a load balancer — a real but bounded gap for a single-process admin tool. Behind a reverse proxy, name the proxy with `WithTrustedProxies`, or the platform's header with `tango.ClientIPFromHeader`, or every user shares one bucket (see [behind a reverse proxy](guides/running-more-than-one-instance.md#behind-a-reverse-proxy)). The same limiter, and the same bound, protects the optional `accounts` app's login, registration and password-reset endpoints. [Running more than one instance](guides/running-more-than-one-instance.md) covers what that means and the workarounds.
- **`accounts`' password reset and email verification are single-process and best-effort.** With `accounts.WithMail`:
  - **Queued in memory:** emails wait in an in-memory outbox. A crash loses what's queued, a full outbox drops new emails (logging `tango.accounts.mail_dropped`), and a failed send is logged, never retried. `accounts.WithTasks()` keeps them in the database and retries instead; see [the accounts guide](guides/accounts.md#durable-email).
  - **Per process:** the per-address cooldown is in-memory and per-process, like the login rate limiter.
  - **No email change:** there's no email-change flow. Whoever changes `Account.Email` must clear `EmailVerifiedAt`.
  - **Plain text:** account emails are plain text. Their subjects and bodies go through `i18n.T` under the `accounts.email.*` keys, so a host catalog can translate them.
  - **No CLI:** there's no dedicated CLI for managing accounts either; the generic admin CRUD is the whole operational story, once you've manually registered `Account` with `admin`.

  See [the accounts guide](guides/accounts.md#password-reset-and-email-verification). For more than one instance, see [running more than one instance](guides/running-more-than-one-instance.md).
- **`mail` sends one message to one recipient over SMTP.** Plain text, with an optional HTML alternative, inline images and attachments.
  - **Out of scope:** `Cc`/`Bcc` and recipient lists, streamed attachments, DKIM, queueing, retries and bounce handling.
  - **Attachments:** they live in memory, 10 MiB of raw bytes per message by default.
  - **Trusted certificates:** an SMTP server's certificate must chain to the system's trusted roots; there's no option for a private CA.

  See [the mail guide](guides/mail.md).
- **JWT access tokens are stateless and cannot be revoked before expiry.** `auth/jwt` performs no database lookup, blacklist check, or account-status check during verification. There are no refresh tokens. Choose database-backed cookie sessions when immediate logout or deactivation must invalidate credentials; otherwise keep JWT lifetimes short and treat expiry as the only containment mechanism. See [JWT authentication](guides/jwt-auth.md).
- **JWT support is HS256-only with manual, fixed-set key rotation.** There is no RS256/ES256, JWKS, external identity-provider verification, automatic rotation, or remote key loading. A deployment explicitly supplies one active signing key and any retired verification-only keys.
- **Query-string JWTs can leak through infrastructure logs.** `jwt.QueryToken` exists for transports that genuinely cannot send an `Authorization` header, but URLs may appear in browser history and server or proxy access logs. Prefer `jwt.BearerToken` whenever possible.
- **`realtime` rooms are single-process and in-memory only.** There is no distributed pub/sub and no cross-instance presence — a `Hub` behind a load balancer with more than one server process does not coordinate rooms across processes. See [running more than one instance](guides/running-more-than-one-instance.md) for routing a room to one process. There is also no persistence or replay of room state across a restart or past a room's eviction, and no automatic game rules, bot AI, or matchmaking — `Logic` is entirely host-written.
- **`realtime` presence is only as true as the connection list.** A client that vanishes without closing stays connected until the operating system gives up on the TCP connection, unless the view uses `WithPing`, which is off by default. `WithMaxConnections` counts per view and per process, so with several instances each has its own cap.
- **`realtime`'s only backpressure policy is closing the slow peer.** A peer whose outbound queue overflows is closed outright; there is no drop-oldest/drop-newest policy and no per-peer priority. Defaults — `DefaultReconnectWindow` (30s), `DefaultPeerQueue` (16), `DefaultRoomQueue` (64), and `realtime/websocket.DefaultMaxMessageSize` (32 KiB) — are all overridable, and hosts are expected to tune them for their own traffic shape. See [realtime and WebSockets](guides/realtime-websockets.md).
- **No framework-installed OS signal handling.** `tango.ServeContext` shuts down gracefully when its `ctx` is canceled, but never installs a `SIGTERM`/`SIGINT` handler itself — a host wires `signal.NotifyContext` in its own `main`, as the `main.go` that `tango newproject` generates and `examples/realtime-chat` do. `Hub.Close` (and any other component) is wired in via `Registry.RegisterLifecycle`, not a bespoke shutdown path — see [application lifecycle](guides/application-lifecycle.md).
- **No process supervisor or restart policy.** A crashed or exited process is not restarted by tanGO — that's left entirely to your process manager or container orchestrator.
- **`-tango-status` can't report whether `Lifecycle` components are running.** It runs as its own short-lived process that never starts them, so it can only truthfully report registration, database and migration state, and it does. Whether a component is running is only known inside the serving process; a live health endpoint for that is future work.
- **Graceful shutdown may take up to roughly 2x `WithShutdownTimeout`.** HTTP draining and the entire `Lifecycle.Stop` pass each get their own independent timeout budget, not one shared deadline — but within the stop phase, every `Lifecycle.Stop` call shares that one budget, not a fresh one per component. Account for this when tuning a container's overall termination grace period. If the HTTP drain itself hits its deadline, `Server.Close()` is called and the drain-timeout error is still returned (`errors.Is(err, context.DeadlineExceeded)`) even though the forced close succeeded — shutdown was not fully graceful, and in-flight requests may have been aborted. 
- **View errors are never exposed to clients.** A view returning an error always produces a generic 500 JSON body (a [body limit](guides/routing-and-reverse-lookup.md#request-body-limits)'s rejection gets `413` instead, and a malformed body returned from `ctx.Bind` gets `400`); the real error is only logged server-side. This is a deliberate boundary, not a gap — but it also means you must return your own structured error responses (via `ctx.JSON`) for anything a client legitimately needs to see.
- **`ratelimit` is single-process, in-memory only.** No distributed/shared-state quota across multiple server processes. It opportunistically forgets a key once that key's bucket has been idle long enough to have fully refilled anyway, so it doesn't retain every key ever seen forever — but this is a memory optimization, not a persistence or cross-process mechanism. No tenant-level policy engine or adaptive throttling. It is independent of, and not a replacement for, `admin`/`accounts`' existing failed-login-attempt limiter, which counts authentication failures rather than every request. See [rate limiting](guides/rate-limiting.md) and [running more than one instance](guides/running-more-than-one-instance.md).

## Dialect differences

See the [SQLite, PostgreSQL and MySQL setup guide](guides/sqlite-and-postgresql-setup.md) for the full list. In short: placeholder syntax, `ALTER TABLE` behavior (SQLite rebuilds a table to drop a column, keeping everything else about it; Postgres and MySQL alter directly), and timestamp column types differ. None of this should be visible in your model or migration code — only in what DDL actually runs, and in raw SQL you write yourself.

## Admin pages and file fields

- One file per field. `admin.File` takes a single file from a plain file input; there is no several-files field, no drag-and-drop and no upload progress.
- No signed URLs. A file's link comes from the store's `PublicURL` (a public bucket or CDN) or from `FileOptions.URL`.
- No cleanup of existing orphan objects, and no listing. A failed delete of a replaced object is logged and leaves an orphan.
- Two staff users editing one row at once is last-writer-wins on the file key; the other's object is left behind.
- A form shown again after an error does not keep the file that was picked.
- No per-page permissions: every admin page is open to any staff account, and the admin adds no `robots.txt` of its own; `seo.Robots` disallows `/admin/` for you (see [sitemap, robots.txt and structured data](guides/seo.md)).
- The local fallback store is for development: it loses files on an ephemeral disk and is per instance, so `tango check` fails while a file field uses it.

## Exact-schema limits

- An `int4` column widens only to `integer` (bigint). To reach `text` or `real`, drop a typed default if it has one, remove the `int4` tag and run `tango makemigrations`, then change the Go type and run it again.
- A foreign key and the key it references must have the same width. MySQL refuses an `INT` column referencing a `BIGINT` key (error 3780), so tango checks it for every dialect.
- A primary key that other tables reference cannot be widened from `int4` by a generated migration.
- On MySQL, a `TEXT` default is written as a parenthesized expression, and a `TEXT` column's default is changed with `MODIFY COLUMN` rather than `SET DEFAULT`.
- A `--rename` of a field or model with an explicitly named index is refused, because the rename would rename that index wrongly.
- Giving a `naive` timestamp its time zone reads the stored values as UTC.

## Created and updated limits

- Only `Store.Create` and `Store.Update` fill the fields. A raw `UPDATE` through `Store.Query` does not touch `updated`, and a raw `INSERT` gets the column's default instead.
- Adding the tags to a table that has rows sets only a default: existing `NULL` values stay `NULL`.
- The default is the database's own clock. SQLite's has millisecond precision, PostgreSQL's and MySQL's have microseconds, and a `Store` write is always microseconds.
- The default needs MySQL 8.0.13 or newer; an older server refuses the step with a message instead of a syntax error.
- A tag is only valid on a `time.Time` field. Pointer fields do not exist in tanGO models, so a nullable timestamp is a zero `time.Time`, stored as `NULL`.
- Update the tanGO CLI together with the library before running `tango makemigrations`; only a CLI of the same release is supported with these tags.

## Soft-delete limits

- A marked row keeps its unique values and its place in unique tuples, so a new row cannot reuse them until the old one is purged with `Store.HardDelete`. Partial unique indexes are not available.
- `Store.Query`, `QueryRow` and any SQL you write yourself see marked rows; only the typed reads leave them out.
- Every read adds `deleted IS NULL`. tanGO does not index the column; add `tango:"index"` on a large table.
- The cascade follows foreign keys between registered models and needs `Store.UseModels`. A referencing model without a `deleted` field makes `Delete` return `db.ErrHasDependents`.
- `Delete` and `Restore` change only the `deleted` field: they do not touch an `updated` field.
- The admin's changelist lists live rows only, and its Delete and Delete selected mark rows. Each soft-deletable model has a trash (`?trash=1`) listing the marked rows, with a Restore button per row: there is no bulk restore, bulk delete is off in the trash, and the admin cannot purge a row (`Store.HardDelete` is code only), so a marked row keeps its unique values until the host purges it. Restore brings back the rows marked by the same cascade, and is refused with a 409 while the row's parent is still in the trash. See [soft-deleted models in the admin](guides/admin-registration.md#soft-deleted-models).

## Composite-index limits

- Only plain ordered columns: no partial (`WHERE`), expression, included (`INCLUDE`) or descending parts, and no `NULLS NOT DISTINCT`.
- No query API: an index is chosen by the database's planner, and tanGO offers no hint.
- A unique tuple is not "unique with `NULL`": rows with a `NULL` member never collide, on SQLite, PostgreSQL and MySQL alike.
- MySQL limits an index key to 3072 bytes and cannot index unbounded text (a text member becomes `VARCHAR(255)`); the error says which index and columns and suggests `varchar=n`.
- On MySQL, a foreign key with no index of its own is served by a composite index that starts with its column. Dropping that composite, also to replace it or on rollback, fails (error 1553) until the foreign key has its own index. To avoid it, start the composite with another field. To get past it, add `index` to the foreign key field and apply that migration before the one that drops the composite: one migration that does both still fails, because composite indexes are dropped first. To roll back the migration that created the composite, create an index on the foreign key column by hand first.
- Dropping a field that a multi-column index holds is refused in a hand-written step; the generated migration drops the index first.

## Upserts

- On PostgreSQL and SQLite, `Store.Upsert` reads the creation time and `UpsertAdd` totals from its own statement, so it does not see what an `AFTER` trigger changes in those columns. Read the row again if you have one.

## Data migrations

- A `migration.RunData` function runs in one transaction, which holds its locks until it ends. There are no batches and it cannot resume; change a very large table with a job or a Task.
- On MySQL a schema statement inside the function commits by itself, with every change before it, so a later failure cannot undo them.
- Order follows the numbers of one app. A data migration cannot depend on another app's.

See [changing rows](guides/migrations.md#changing-rows).

## Irreversible migrations

A migration containing `DropColumn`, `DropTable` or a widening `AlterColumnType` (including an `int4` or `naive` widening) is marked irreversible; one whose only type changes are string narrowings is reversible. `tango migrate down` on one fails explicitly with a clear error rather than attempting to restore data it has no way to recover. If you need to test a rollback path, do it in a disposable database before applying the same migration to data you care about.

## Observability boundaries

- Automatic HTTP metrics and `AccessLogger` observe matched routes, including middleware short-circuits and View errors. Router-generated 404 and 405 responses are observed only under `Config.MiddlewareScope: tango.MiddlewareScopeAll`, which `tango newproject` sets. Under the default scope, they pass no global middleware and are not observed. See [middleware scope](guides/routing-and-reverse-lookup.md#middleware-scope).
- Metrics are backend-neutral only. tanGO does not ship Prometheus/OpenTelemetry exporters, dashboards, distributed tracing, DB timing, or log shipping.
- Realtime and root HTTP/scheduler recorders are configured independently to preserve the package boundary.

## Test coverage

Statement coverage is held above **90%**, tracked via Codecov (see the badge on the [README](../README.md)). CI uploads the test profile of each database. That profile cannot see the programs some tests build and run as a separate process (the scaffolded server and `tango shell`), so code only those tests reach, such as the interactive terminal in `tango shell`, shows as less covered than it is. `scripts/coverage.sh` counts those programs too, which adds about one point; it is not part of CI because instrumenting a project's whole dependency tree roughly doubled the test job for that gain.

```sh
scripts/coverage.sh                        # SQLite
TANGO_TEST_DSN=postgres://… scripts/coverage.sh   # PostgreSQL
```

A small set of lines is deliberately never exercised by a unit test, because doing so would need a live Postgres connection or a real interactive terminal rather than a meaningful behavioral test — a small set of statements (the exact count depends on which database the suite runs against, so none is quoted):

- **`db.Store.Create`'s Postgres `RETURNING`-based insert path** (`db/store.go`) — only taken when both `dialect == db.Postgres` and the model needs a backfilled default, and only actually reachable with a live Postgres connection (the SQLite-backed test suite, which is this repo's default, never exercises it). Exercised by a Postgres run of the suite (`TANGO_TEST_DSN=postgres://…`), not by the default in-memory SQLite coverage run.
- **`cmd/tango`'s entrypoint** (`cmd/tango/main.go`) — a single `os.Exit(cli.Run(...))` line; `cli.Run`'s own dispatch logic is fully covered separately in `internal/cli`.
- **The real-terminal check and Bubble Tea's own failure** (`internal/cli/tui.go`'s `isInteractiveTerminal`, and the error branch of `tea.Program.Run()` in `runDashboard`) — the first asks the operating system whether stdin and stdout are a real terminal, which needs an actual TTY; the second reports a failure inside Bubble Tea that tanGO cannot provoke. Everything that depends on them is tested: `tango tui` takes the terminal check as a parameter, and the dashboard's model, its actions and its whole event loop run under scripted keystrokes (see the [`tango tui` guide](guides/tui.md)).

The rest of what is uncovered is ordinary, lower-priority code — mostly `database/sql` driver-failure branches (`sql.Result.RowsAffected()` erroring, `sql.Rows.Scan()`/`.Columns()` erroring, `tx.Commit()` failing), SQLite introspection errors in the migration rewrites, and a few stdlib-guaranteed-safe error checks. It was deliberately not chased once the 90% target was met, per this project's own design principle against writing tests for impossible or low-value branches purely to inflate a metric.
