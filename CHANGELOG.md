# Changelog

All notable changes to tanGO are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and what each version number promises is described in [Versioning and compatibility](docs/compatibility.md).

## [Unreleased]

## [0.16.0] - 2027-01-01

### Added

- **The admin can be served at another path: `admin.WithPath("/back-office/")`.** Every page, form, static file, cookie and redirect moves, with pages added by `RegisterPage` and the Tasks page, and `/admin/` becomes an ordinary 404. An empty path keeps `/admin/`, so an optional environment variable can be passed as it is. `tango check` fails on an unusable path and on another app's route under it, and warns of an empty one. `admin.URL` builds addresses for your own pages and widgets. Without the option nothing changes. See [serving the admin at another path](docs/guides/admin-registration.md#serving-the-admin-at-another-path).
- **Filter by a related row: `db.Has`.** `db.Has("Author", db.Cond("Active", db.OpEq, true))` in a `Query.Filter` keeps the rows with such a related row, and `db.Not(db.Has("Comments"))` the rows with none. It goes through a declared `belongs_to` or `has_many` field, never repeats a row, and works in `List`, `First`, `Count`, `Exists`, `RelatedMany` and the sums. See [filter by a related row](docs/guides/relationships-and-admin-foreign-keys.md#dbhas-filter-by-a-related-row).
- **Search for a text as it was typed: `db.Contains`, `db.StartsWith` and `db.EndsWith`**, with `db.OpContains`, `db.OpStartsWith` and `db.OpEndsWith` for `Where` and `Any`. `%` and `_` match themselves and case is ignored, so one search gives the same rows on SQLite, PostgreSQL and MySQL. Only accented letters differ: SQLite does not ignore their case. `db.OpLike` is unchanged. See [search for a text](docs/guides/persistence-crud-and-raw-sql.md#search-for-a-text).
- **HTML forms (experimental): the new `forms` package.** `forms.Define` declares a form from a struct with `form` tags and the `check` rules of typed routes. `Read` fills the struct and keeps an error for each field, and `Input` and `Textarea` write each control with its value, its limits and its error state. The messages can be changed by rule, by field and rule, or in the `i18n` catalogs. A form can carry files, whose token is checked before they are read, and which are deleted when another field is refused. See [HTML forms](docs/guides/forms.md).
- **`Query.PreloadQuery` narrows and orders the children `Preload` loads**, such as only the approved comments, newest first. See [`Query.PreloadQuery`](docs/guides/relationships-and-admin-foreign-keys.md#querypreloadquery).
- **`tango.ClientIPFromHeader("X-Real-IP")` counts per visitor on a platform that does not publish its proxies' networks.** One middleware serves the limits of the admin and `accounts` and `ratelimit.RemoteIPKey`. It is off unless installed, and it believes the header: read [when it is safe](docs/guides/running-more-than-one-instance.md#a-platform-that-does-not-publish-its-networks).
- **`accounts.WithRegistrationLimit(n, window)`** sets how many accounts one client may create.

### Changed

- **`WithHSTS` works behind a proxy that ends TLS.** The header is now sent when `X-Forwarded-Proto` or `Forwarded` say `https`, and not only when the application itself has the TLS connection. See [upgrading](docs/upgrading.md#withhsts-sends-its-header-behind-a-proxy).
- **An IPv6 client is counted by its /64 network** in every limit, `ratelimit.RemoteIPKey` included. Before, a client could change address for each attempt.
- **A `429` from the admin and `accounts` says how long to wait**, instead of always 60 seconds.
- **Durable tasks are covered by the compatibility promise.** They are no longer experimental: a break in `tasks`, `tasks/taskadmin`, the worker process or `accounts.WithTasks` now needs a deprecation, and a change to the table arrives as a migration that loses no data. See [the Covered API](docs/compatibility.md#the-covered-api).
- **`taskadmin.New(store)` replaces `taskadmin.Register(registry, store)`**, which is gone. It returns an app, so it goes in `InstalledApps` before `admin.New`. See [upgrading](docs/upgrading.md#taskadminnew-replaces-taskadminregister).
- **Every experimental feature now has a written condition** for becoming covered. See [experimental features](docs/compatibility.md#experimental-features).
- **The admin finds the text as it was typed.** The changelist search and the foreign key lookup ignore case on PostgreSQL and MySQL too, so a search there may return more rows than before: `guin` now finds "Le Guin". `%` and `_` are no longer wildcards on any database: `50%` finds only rows that contain "50%". See [admin registration](docs/guides/admin-registration.md#foreign-keys-chosen-by-search).

### Fixed

- **Another site could sign a visitor out of `accounts`.** A form posted from another site to `/accounts/logout/` arrives without the session cookie, but the answer cleared it anyway. Logout now clears only a cookie the request carried, and logout forms need no change. If you copied the logout view of the [application auth guide](docs/guides/application-auth.md#logout), make the same change there.
- **A file that arrived incomplete could be stored as whole.** `storage.Upload` and `storage.ReadForm` accepted a multipart body with no closing boundary, and a `Put` took a source that failed within its first 512 bytes as a finished file. Both are refused now, and nothing stays stored. A connection that closed halfway was already refused.
- **A mail sender's error could show the recipient or a reset link.** The text kept of a failed send hides them whatever their case, but not when it also held a letter such as `İ`, whose lower case is longer. They are now hidden there too.

### Security

- **Admin: a login refusal takes the same time whether or not the username exists.** An unknown or deactivated username was refused without comparing a password, so the faster answer told which usernames were real. A password is now compared in every case, as `accounts` already did.
- **One client can create 10 accounts an hour.** Registration limited only failed attempts, so accounts, and the mail each one sends, had no limit. It covers the HTML form and the JSON endpoint, and `accounts.WithRegistrationLimit` changes it. See [upgrading](docs/upgrading.md#one-client-can-create-10-accounts-an-hour).
- **Attempts that arrive together no longer pass a limit together.** The logins of the admin and `accounts`, and registration, counted a failure only after checking it, so simultaneous requests could try more passwords than the limit allows.

## [0.15.0] - 2026-12-28

### Added

- **OpenAPI: a `doc:"..."` struct tag describes a field.** It becomes the `description` of a body or response field, or of a query parameter. A document whose types have no such tag is unchanged. See [how Go types become schemas](docs/guides/openapi.md#how-go-types-become-schemas).
- **Routes as tools for AI agents (experimental).** The new module `github.com/angvp/tango/mcp` serves, over the Model Context Protocol, every route whose `tango.RouteDoc` sets the new field `Tool`. A tool call goes through the app's own router, so the route's middleware, authentication, validation and errors apply to it. Nothing is exposed unless a route names itself and `mcp.New` is installed, and the core gains no dependency. Each call logs its tool, its status or why it was refused, and the request IDs that tie its lines together. See the [guide](docs/guides/mcp.md) and [`examples/mcp`](examples/mcp).
- **Typed path and query values.** A field of a `tango.JSONPath` input tagged `path:"name"` or `query:"name"` is read from the request, and the rest from the body. `ctx.BindParams` does the same in any View. A path value that does not parse answers `404`, a query parameter `400` with its name. OpenAPI and agent tools describe the same struct. See [typed path and query values](docs/guides/context-and-binding.md#typed-path-and-query-values).
- **Checks in tags.** `check:"required,max=500"` on an input field refuses the request with `422` and every failing field. The rules are `required`, `min`, `max`, `oneof` and `email`. See [checks](docs/guides/context-and-binding.md#checks).
- **Data migrations.** `tango makemigrations --data app.name` writes a migration for a change to rows, such as merging duplicates before a unique key. Its `migration.RunData` function and the record that it ran commit in one transaction on all three databases, so a failure is rolled back. On MySQL a schema statement inside the function commits by itself and breaks that. A `tango` CLI older than this release refuses a project that has one. See [changing rows](docs/guides/migrations.md#changing-rows).
- **`tango.Guard`, `tango.Bearer` and `jwt.RequireToken`** put a guard on a typed route.

### Changed

- **A `path`, `query` or `check` tag on a `JSONPath` or `JSONView` input now has a meaning.** Before, the tags did nothing there and the field came from the body. A field with both a `json` name and a `path` or `query` tag now panics when the route is declared, so the change is not silent; a field with only the `query` tag is read from the query. A `path` or `query` tag deeper in the input, where it would do nothing, is refused in the same way, so an input struct that holds a query struct as one of its body fields must drop the tags from that copy.
- **`Store.Upsert` reads the creation time and `UpsertAdd` totals from its own statement on PostgreSQL and SQLite.** It saves a query, and concurrent callers each get their own total. A change an `AFTER` trigger makes to those columns is no longer seen. MySQL is unchanged.

## [0.14.0] - 2026-12-22

### Added

- **Admin: a history of the changes made from it (experimental).** `admin.New(store, admin.WithHistory())` records who created, edited, deleted or restored a row, when and which fields changed, in the transaction of the change, with one record for each row a cascade takes along. Each row gets a **History** page, and a **Change history** page lists every change, filtered by model and account. `Options.HistoryValues` keeps the values of the fields it names, `Options.NoHistory` leaves a model out, and `admin.PurgeHistory` deletes old records. It adds the `AdminChangeRecord` model: run `tango makemigrations` and `tango migrate` when you turn it on, because until its table exists no change can be saved. An application that does not turn it on is unchanged. See [change history](docs/guides/admin-registration.md#change-history).
- **Documentation for Tasks:** [your first durable Task](docs/guides/tasks-walkthrough.md), a complete program that was built and run; [Tasks or jobs](docs/guides/tasks-or-jobs.md), with the steps to move a Job's work to Tasks; [Tasks in production](docs/guides/tasks-in-production.md), on sizing, what to watch and dead Tasks; [testing Tasks](docs/guides/testing-tasks.md); and what [experimental](docs/guides/tasks.md#upgrades) means for a host. No code changed.

### Changed

- **A `GET` route answers `HEAD`.** It was refused with a `405`, or answered as an Unmatched request, unless the host registered the route again for `HEAD`. Now the `GET` View runs, with its middleware, and the response has the same status and headers and no body. A `HEAD` route the host registers still wins, `Allow` names `HEAD` beside `GET`, and logs and metrics report the `GET` route. The admin's and `accounts`' pages answer it too. **Check any View registered for both `GET` and `POST`:** it now also receives `HEAD`, which `csrf.Protect` passes without a token, so it must act on `POST` and not on every method but `GET`. See [HEAD requests](docs/guides/routing-and-reverse-lookup.md#head-requests).
- **`csrf` and `seo` are part of the [Covered API](docs/compatibility.md#the-covered-api).** Both were public and documented, but the page did not name them.
- **Dependencies are at their latest versions.** `coder/websocket` 1.8.17, `golang.org/x/crypto` 0.62.0, `x/net` 0.65.0, `x/sys` 0.51.0 and `x/term` 0.49.0. The embedded Swagger UI goes from 5.17.14 to 5.36.0, which adds about 0.4 MB to a binary that imports `openapi/swaggerui`.

## [0.13.1] - 2026-12-18

### Fixed

- **`examples/realtime-chat`: a test no longer depends on the order two connections are handled.** `TestWhatWasReadLiveIsNotMailedWhenAnEarlierNoticeComesDue` could fail on PostgreSQL when a member joined before the room had handled a message sent just before. The framework is unchanged.

## [0.13.0] - 2026-12-18

### Added

- **`realtime/websocket`: `ViewContext`, `WithPing` and `WithMaxConnections`, and a 1001 close on shutdown.** `ViewContext` authenticates a socket with the request's `*tango.Context`, for an `accounts` session; `View` is unchanged. `WithPing(interval, timeout)` pings each connection and closes the ones that stop answering, so a client that vanished is no longer counted as connected; it is off by default. `WithMaxConnections(n)` refuses the connection past `n` with 503 and `Retry-After` before the upgrade. A `realtime.Peer` that implements the new optional `realtime.GoingAwayer` is closed through it when `Hub.Close` shuts the rooms down, and the WebSocket adapter closes with code 1001. See the [realtime guide](docs/guides/realtime-websockets.md).
- **`tasks` (experimental): durable work kept in the application's database.** `tasks.Define` declares a kind with a typed payload and `Enqueue` stores it, also inside `db.Store.InTx`. An app registers the kinds it handles with `Registry.RegisterTaskKind`, and `tasks.New` installs the model and a worker that runs them at least once under `ServeContext`. A failed Task is retried with backoff and, after ten attempts or a `tasks.Permanent` error, kept as dead. `tasks.Unique` keeps one waiting Task per key. `tasks.Dead`, `Unhandled`, `Requeue` and `Delete`, and the `tasks/taskadmin` admin page, manage Tasks that were given up on. `accounts.WithTasks` keeps reset and verification emails in the database and retries them. `tango check` fails when a task kind is declared and `tasks.New` is not installed. `tasks.EnqueueMail` and `tasks.WithMail` queue a `mail.Message` and send it from the worker, retrying what `mail.Temporary` accepts. `tasks.Concurrency` sizes the worker, `-worker` runs it alone without HTTP or jobs (`tango.WithoutHTTPServer`), and `TANGO_TASKS_WORKER=off` turns it off in a web process. `Registry.Logger` and `Registry.Recorder` are new. `examples/realtime-chat` now keeps its messages in a database and mails members what they missed, through Tasks. Installing `tasks.New` adds a table: run `tango makemigrations`, then apply the migration; an application that does not install it is unchanged. See the [tasks guide](docs/guides/tasks.md).

## [0.12.2] - 2026-12-16

### Fixed

- **SQLite: `AddColumn` with a `"now"` default works on a table that already exists.** SQLite refuses a non-constant default in `ALTER TABLE ADD COLUMN` ("Cannot add a column with non-constant default"), so the step now rebuilds the table with the new column, and existing rows get the current instant. A migration that adds `updated_at` to a model's existing table with the `updated` tag no longer fails.

## [0.12.1] - 2026-12-14

### Changed

- **Admin: a row's primary key has one text form, and only that form names the row.** The admin writes a key as the database reports it (`7`, `abc`), and every place that reads a key back now accepts exactly that text and nothing else. `/admin/products/007/` and `/admin/products/+7/` used to open row 7 and now answer 404; a foreign key filter or lookup value spelled `007` is ignored instead of applied; the lookup search no longer matches a row by key when the text typed is `007` (the search fields still apply); a key outside the width of its field type (`128` for an `int8`) is refused, and so is the empty string for a string key. The admin never writes any of those spellings, so only a URL or bookmark typed by hand is affected. Four separate readers of a key, each with its own rules, became one.

### Fixed

- **SQLite: a second `AlterColumnDefault` with `"now"` on the same table no longer fails with `near "(": syntax error`.** Every step that rebuilds a SQLite table (`AlterColumnDefault`, `AlterColumnNotNull`, `AlterColumnType`, `DropColumn`, the decimal alter) reads each column back from `PRAGMA table_info`, which reports an expression default such as `strftime('%Y-%m-%d %H:%M:%f','now')` without the parentheses it was declared with. The rebuild wrote that text back after `DEFAULT` as it was, which `CREATE TABLE` rejects, so the first rebuild kept the default and the next one on the same table failed and left the earlier step applied. A rebuild now puts parentheses back around any default that is not a literal or keyword, so the `created_at` and `updated_at` defaults a model gets from `tango:"created"` and `tango:"updated"` migrate in one file. PostgreSQL and MySQL were not affected.

## [0.12.0] - 2026-12-09

### Added

- **`AppCheck.Level` and the production audit of `tango check`.** A check can now be a `tango.Warning`: printed, exit status unchanged. The zero value stays a failure. When `Environment` is `production`, `tango check` warns about a missing `SecretKey` and a loopback `Addr`, and fails on a `SecretKey` under 32 bytes, without ever printing the key.

- **Signed pre-session CSRF cookies from `Config.SecretKey`, and `csrf.WithMasterKey`.** With a key set, the cookies behind the `accounts` and `admin` login, register and password-reset forms are signed, each under a subkey derived for its purpose; a cookie another page of the site planted is refused. `csrf.WithMasterKey(config.SecretKey)` does the same for `csrf.Protect` and is a no-op without a key. An unsigned cookie already in a browser is replaced on the user's next page load, so a form left open across the first deploy with a key needs one reload.

- **`Config.Environment` and `Config.SecretKey`, read from `TANGO_ENV` and `TANGO_SECRET_KEY`.** The environment is a free string (`tango.Production`, `Development` and `Staging` are constants, not a closed set); the key is a `tango.Secret` that prints as `[REDACTED]` through every `fmt` verb, `slog` and JSON. `tango check` now prints the tier it read, through the new `tango.CheckTo`. Nothing uses them yet: signed cookies and the production audit build on them.

- **The Origin check for `accounts` and `admin`: `accounts.WithOriginCheck` and `admin.WithOriginCheck`.** The check `csrf.WithOriginCheck` offers, for the two surfaces that keep their own tokens. Opt-in. In `accounts` it covers the HTML forms and leaves the bearer-only JSON endpoints alone; in `admin` it covers every route, host pages included. A cross-site post is refused with a `403` before the view runs and before the token is read; `GET` is never checked, so a link from another site still loads. A malformed trusted origin fails registering the app.

- **An Origin and `Sec-Fetch-Site` check in `csrf`: `csrf.WithOriginCheck(trusted...)`.** Opt-in, on every unsafe request before the token. A request the browser marks `cross-site` or `same-site`, or whose `Origin` is neither the site's own nor listed (`null` included), gets a `403` with `code: invalid_origin`; a request with neither header (curl, a server-to-server client) passes and still needs the token. Listed origins (`scheme://host[:port]`) are how a single-page app on another subdomain, or a site's public origin behind a proxy, gets in; a malformed entry panics when the middleware is built. See [check where the request came from](docs/guides/csrf.md#check-where-the-request-came-from).

- **A bcrypt cost option and rehash on login: `accounts.WithPasswordCost`, `auth.HashPasswordCost`, `auth.PasswordNeedsRehash`.** A host raises the cost and every active account follows at its next login: after a successful verification a hash made below the configured cost is rewritten, and a failed write is logged without failing the login. `accounts` hashes new passwords at the configured cost, and an unknown email is checked at it too so it still takes as long as a wrong password. A cost outside bcrypt's range is refused (`auth.ErrInvalidPasswordCost`, or a failed registration for the option) rather than quietly replaced by bcrypt's default. The default stays `bcrypt.DefaultCost`, so no existing host changes.

- **Listable and revocable sessions: `auth.ListSessions`, `RevokeSession`, `RevokeOtherSessions`, and the same on `accounts`.** A host builds a "your sessions" or "sign out other devices" page: the listing gives each live session a `Key` (its row ID) with `ExpiresAt`, `CreatedAt` when the model has it, and `Current` for the caller's own; it never returns the session cookie. Revoking checks the owner: a key that is not the user's gives `ErrSessionNotFound`, the same answer as a key that does not exist. `accounts.ListSessions`, `RevokeSession` and `RevokeOtherSessions` take the request's context, the store and the cookie name, like `CurrentAccount`. See [your sessions](docs/guides/accounts.md#your-sessions-list-and-sign-out).

- **Static asset manifest: `tango.Assets`.** `tango.NewAssets(fsys, opts...)` walks an `fs.FS` once at startup to compute SHA-256 content hashes and SRI digests (`sha256-...`), with `tango.AssetBaseURL` for local prefixes or CDN/object-store origins and `tango.AssetMount` for where the handler is mounted (a CDN `BaseURL` does not stop it serving locally). `Assets.Handler()` / `Assets.View()` serves hashed paths with `Cache-Control: public, max-age=31536000, immutable` and original paths without `immutable`, returning `404` for unknown paths. `Assets.FuncMap()` provides `asset_url` and `asset_integrity`, failing template rendering on an unknown asset name.

- **Template URL helper: `tango.URLFunc`.** Returns a `template.FuncMap` with `url` backed by `Reverser.Reverse` (`{{url "route:name" "param" .ID}}`), formatting parameter values with `fmt.Sprint` and failing template rendering on an unknown route name, odd argument count, non-string key, or missing parameter.

- **Public pagination helper: `tango.Paginate`.** Pure `tango.Paginate(page, perPage, total int) Page` computing `Page`, `TotalPages`, `Offset`, `Limit`, `HasPrev`, `HasNext`, `PrevPage`, `NextPage`, and a compact `Links` window (`siblings = 2` with `Ellipsis` markers), clamping out-of-range pages to `[1, TotalPages]` (`total <= 0` gives `TotalPages = 1`, `perPage <= 0` panics).

- **`db.UpsertAdd` for `Store.Upsert`.** Variadic `opts ...UpsertOption` on `Store.Upsert` with `db.UpsertAdd(fields...)` increments numeric columns atomically in SQL on conflict (`col = table.col + excluded.col`, or `+ tango_new.col` on MySQL) and reads the updated values back into `dest`. Unknown, non-numeric, primary-key, `Created`, `Updated`, or conflict fields fail with `db.ErrUpsertTarget` before SQL. See [insert or update with Upsert](docs/guides/persistence-crud-and-raw-sql.md#insert-or-update-with-upsert).

- **Shared layouts and per-request data for `tango.ErrorPages`.** Additive `TemplateSet *template.Template` and `Data func(*http.Request, ErrorPageData) any` on `tango.ErrorPages`. Lookup takes the most specific name from either source (`<status>.html`, then `4xx.html` or `5xx.html`, `TemplateSet` first at each name), while the built-in fallback page always receives `ErrorPageData`. See [error pages for browsers](docs/guides/context-and-binding.md#error-pages-for-browsers).

- **`Store.CreateMany`.** Inserts a slice of rows in one transaction, all or nothing, validated and timestamped like `Create`, with primary keys filled in input order. SQLite and PostgreSQL use multi-row statements sized to the parameter limit; MySQL inserts row by row. See [CRUD](docs/guides/persistence-crud-and-raw-sql.md#crud).

- **`Store.Upsert`.** Inserts a row or updates the one holding the same values in the primary key or a declared unique key, in one statement, on SQLite, PostgreSQL and MySQL. The update keeps the `created` time and sets `updated`; values are validated like `Create`. A target that is not a declared key fails with `db.ErrUpsertTarget` before any SQL, as does, on MySQL, a model with a second unique key. See [insert or update with Upsert](docs/guides/persistence-crud-and-raw-sql.md#insert-or-update-with-upsert).

- **`tangotest`, a test client for HTML forms.** `tangotest.NewClient(t, handler)` keeps cookies, returns redirects instead of following them, and copies the csrf cookie's token into `PostForm`, so a test posts a protected form without handling the token. `tangotest.ReadErrorBody` decodes an Error body. See [forms, cookies and redirects](docs/tutorial/10-testing-and-deployment.md#forms-cookies-and-redirects).

- **Opt-in response compression: `tango.Compress()`.** A route option that gzips text, JSON, JavaScript, XML and SVG responses of at least 1 KiB for clients that accept it. It passes through HEAD, Range requests, 204, 206, 304, event streams and responses already encoded, weakens a strong `ETag` when it encodes, drops `Content-Length`, and sends `Vary: Accept-Encoding` on every response. `tango.CompressLevel(n)` sets gzip's level and `tango.Encoders(...)` adds encodings from adapter modules: the new `compress/brotli` module (its own `go.mod`, level 4 by default) adds `br`, preferred over gzip on a tie. A route option, so it cannot be turned on for the whole project by accident. See [compression](docs/guides/compression.md).

- **`mail.Temporary(err)`.** Says whether sending again later can help: true for a refused or dropped connection, a timeout and an SMTP 4xx reply; false for a 5xx reply, an invalid message, missing configuration and any error it cannot classify. A `Temporary() bool` method decides for a host's own `Sender`. tanGO still does not retry; the mail guide shows a retry loop. See [retrying a failed send](docs/guides/mail.md#retrying-a-failed-send).

- **HTML error pages, opt-in: `Config.ErrorPages`.** With it set, a View's error answers an HTML page when the request's `Accept` takes `text/html` and does not prefer `application/json`, and the Error body otherwise, so one route serves browsers and API clients. Pages come from the host's `<status>.html`, `4xx.html` or `5xx.html`, or a minimal built-in page with no script or style that the strict CSP allows. A page receives `tango.ErrorPageData` (status, message, code, fields and the CSP nonce), never the cause. Templates are parsed at start-up. The same negotiation answers an Unmatched `404` or `405`, the `csrf` `403` and the `ratelimit` `429` when the host has not set its own handler, the `MaxBodySize` `413` and the `Recoverer` `500`, and `tango.WriteError` lets other middleware answer the same way. Without `ErrorPages`, nothing changes. See [error pages for browsers](docs/guides/context-and-binding.md#error-pages-for-browsers).

- **`tango.StoreError`.** Turns the `Store` errors a client can cause into status errors: not found is 404 `not_found`; a value too long, invalid JSON or an out-of-range decimal is 422 with the field; an invalid foreign key is 422; a unique violation is 409 `unique`; a row with dependents is 409 `has_dependents`. Every other error comes back unchanged and still answers 500. Verified on SQLite, PostgreSQL and MySQL. See [Store errors](docs/guides/context-and-binding.md#store-errors).

- **Typed JSON routes: `tango.JSONPath` and `tango.JSONView`.** A function `func(*tango.Context, In) (Out, error)` becomes a JSON route: the body is bound into `In` (not read for `struct{}`), `Out` is written with 200 or `tango.SuccessStatus(n)` (204 writes no body), and an error is answered like any View error, so a `tango.Error` picks the status. `tango.Strict()` answers `400` with code `invalid_body` to an unknown member. `JSONPath` fills the OpenAPI request and response from `In` and `Out` unless the route's `Doc` sets them; `JSONView` is the bare View, for wrapping. See [typed JSON routes](docs/guides/context-and-binding.md#typed-json-routes).

- **`tango.Error`, a status error.** A View that returns a `*tango.Error` (anywhere in its error chain; the outermost wins) answers its `Status` with the Error body `{"error", "code"?, "fields"?}`: `Message`, or the status text when empty, then `Code` and `Fields` when set. `Err` is the cause: logged, never sent. A status outside 400-599 answers 500, and any other error keeps the generic `500` byte for byte. The View-error log gains a `status` attribute and logs a client error (below 500) at info instead of error. See [answering with a status](docs/guides/context-and-binding.md#answering-with-a-status).

- **`admin.Options.Sortable`, a clickable column sort for the changelist.** Each named `ListDisplay` column gets a header link: a click sorts ascending (`?o=Title`), a second click on the active header sorts descending (`?o=-Title`), and the active header carries `aria-sort`. The order is that sort, then `Options.Ordering` without the sorted field, then the primary key. Registration rejects a foreign key, a JSON field, a synthetic `Display` column, a duplicate, and a name that is not in `ListDisplay`. It needs no JavaScript and sorts one column at a time.

- **`model.Decimal`, an exact fixed-point type for money.** A `model.Decimal` field takes `tango:"decimal=precision:scale"` (for example `decimal=10:2`, up to 18 digits) and is a `NUMERIC(p,s)` column on SQLite and PostgreSQL and `DECIMAL(p,s)` on MySQL. It holds an `int64` of digits and a scale, never a float. `ParseDecimal`, `MustDecimal`, `NewDecimal`, `Add`, `Sub`, `MulInt`, `Rescale` (exact), `Round` (half away from zero), `Cmp` and `Equal` are exact or return `ErrInvalidDecimal`. Create and Update refuse a value the column cannot hold with `db.ErrDecimalOutOfRange`; `Where` compares and `OrderBy` sorts by value; `Store.SumDecimal` and `Group.DecimalSum` add a column exactly. JSON is a string, the admin shows a text input and refuses a blank amount instead of saving 0, the OpenAPI schema is a patterned string, and the shell takes a string. `default=` takes a whole number, and a Decimal cannot be a primary key. Changing the tag's size generates an `AlterColumnType` step: a widening keeps every value, and a narrowing checks every row first and refuses, naming one, if a value would lose a digit. Migration files with a decimal column use step kinds ending in `Decimal` (`CreateTableDecimal`, `AddColumnDecimal`, `AlterColumnTypeDecimal`), which an older reader refuses by name, and an app with a decimal field answers `-tango-dump-models` only to a CLI that sends the `tango-decimal-v1` token, so an older CLI cannot write the column as text. SQLite keeps a NUMERIC value as a float, exact to 15 digits, so on SQLite a migration refuses a decimal column wider than 15 digits (`db.MaxSQLiteDecimalPrecision`) and Create and Update refuse a value with more digits; `SumDecimal` and `GroupBy` add the values as whole units, exactly, and every typed read returns a decimal at its column's scale (`0.10`, not `0.1`) on every dialect. See [money and exact decimals](docs/guides/models-and-tags.md#money-and-exact-decimals).

- **`Store.Sum` and `Store.GroupBy`.** `Sum(ctx, meta, field, query)` adds a stored integer field over the rows a `Query` matches (0 when none), and `GroupBy(ctx, meta, groupField, sumField, query)` returns a `[]db.Group{Key, Count, Sum}` per distinct value in ascending key order, with an empty `sumField` meaning count only. Both use the same `Where`, `Any`, `Filter` and `Deleted` as `Count`, so soft-deleted rows are excluded by default; a float or non-column field is `ErrInvalidQuery`. Verified on SQLite, PostgreSQL and MySQL. Joins and other aggregates stay `Store.Query`. See [sums and counts per key](docs/guides/persistence-crud-and-raw-sql.md#sums-and-counts-per-key).

- **`seo` package.** `seo.Sitemap(origin, source)` serves `sitemap.xml` from a host function, with absolute URLs, `lastmod` only when set, hreflang alternates, and a sitemap index (`?page=N`) past 50,000 URLs; `/admin` and `/accounts` paths and paths with a `#fragment` are skipped, and a failing source is logged (`seo.WithLogger`, `slog.Default` otherwise) while the client gets a bare 500. `seo.Robots(origin)` serves a `robots.txt` that disallows them and names the sitemap. `seo.JSONLD(value, WithNonce(...))` builds a `<script type="application/ld+json">` whose content cannot end the element, with the request nonce when given. The package owns no routes and scans none. Page metadata stays template work. See [sitemap, robots.txt and structured data](docs/guides/seo.md).

- **`i18n.N` and `i18n.PluralForm`**, a two-form plural helper. `N(ctx, key, n, one, other, args...)` looks up `key.one` or `key.other` and falls back to the inline English form, with the form chosen by the locale's language (exactly 1 for most, 0 or 1 for French and Portuguese, always "other" for Chinese, Japanese, Korean, Vietnamese, Thai, Indonesian and Malay). Missing forms are reported like any missing key. Dates, numbers and currency stay your code; the guide shows the catalog-and-stdlib pattern. See [plurals](docs/guides/i18n.md#plurals).

- **HTML mail with inline images.** `mail.Message.HTML` is sent as a `multipart/alternative` after `Text` (which is then required), and `mail.Attachment.ContentID` makes an attachment an inline image the HTML refers to as `cid:ID`, carried in a `multipart/related` with the HTML. Regular attachments wrap the lot in `multipart/mixed`. A `ContentID` with a space, angle bracket or control character, or without an HTML body, is `ErrInvalidAttachment`. Plain-text messages are byte-for-byte as before. A message still has one recipient; send to several in a loop. See [HTML and inline images](docs/guides/mail.md#html-and-inline-images).

- **`csrf` package for host-owned forms.** `csrf.Protect` is a middleware that issues a random token in a `tango_csrf` cookie (`HttpOnly`, `SameSite=Lax`, `Secure` over TLS, 12 hours) on safe requests and refuses an unsafe request whose `csrf_token` field or `X-CSRF-Token` header does not match it, with a constant-time compare and a `403`. `csrf.Token(ctx)` gives the template its token, `WithSecret` signs the token so a planted cookie is refused, `Exempt` skips webhooks, `OnFailure` replaces the response, and `csrf.Checker` plugs into `storage.ReadForm`'s `CheckToken` for multipart forms. It needs no login. `accounts` and the admin keep their own tokens. See [CSRF protection for your own forms](docs/guides/csrf.md).

- **`tango.CSP.FrameSrc`**, rendered as `frame-src` between `connect-src` and `form-action`, so a host can allow one embedded third-party frame (a bot check, a map, a payment form) without widening `default-src`. `StrictCSP()` leaves it empty, so no existing header changes, and `UnsafeInlineStyle` is refused in it like in every directive but `style-src`. `child-src`, `media-src`, `worker-src` and `manifest-src` are not added, and the admin policy is unchanged. See [embedding a third-party frame](docs/guides/content-security-policy.md#embedding-a-third-party-frame).

- **The admin soft-deletes models that carry a `tango:"deleted"` field.** Delete and bulk delete mark the rows instead of removing them, the changelist leaves them out and links to a trash (`?trash=1`) that lists only marked rows, each with a Restore button (`POST {pk}/restore/`, session CSRF checked, 404 for a live row, 409 when the parent is still marked). A delete the store refuses with `ErrHasDependents` shows the same refusal page as a foreign key violation. Foreign key selects and lookups already skip marked rows through the store. A model without the tag is unchanged. New catalog keys: `admin.outcome.restored`, `admin.list.trash`, `admin.list.back_to_list`, `admin.list.trash_empty`, `admin.list.restore_row`, `admin.button.restore`, `admin.restore.title`, `admin.restore.refused`, `admin.error.bulk_dependents`.

- **`tango:"deleted"` and soft delete in `db.Store`.** On a model with a `time.Time` field tagged `deleted`, `Store.Delete` sets the field to the `Store` clock's instant instead of removing the row, and `Get`, `List`, `First`, `Exists`, `Count`, `Related`, `RelatedMany` and `Preload` leave marked rows out. `Query.Deleted` takes `db.ExcludeDeleted` (the zero value), `db.IncludeDeleted` or `db.OnlyDeleted`. `Store.Restore` unmarks a row and `Store.HardDelete` removes it for good. With `UseModels`, `Delete` marks the live rows that reference the row, recursively and with the same instant, and returns `db.ErrHasDependents` without changing anything when a referencing model has no `deleted` field; `Restore` unmarks the row and the rows marked with its instant; `HardDelete` cascades physically. `Update` never writes the `deleted` field and returns `db.ErrNotFound` for a marked row, so a copy loaded before the delete cannot bring the row back. `Create` and `Update` treat a marked parent as missing, and `Restore` refuses a row whose parent is still marked, both with `db.ErrInvalidForeignKey`. A model without the tag behaves as before, and the tag generates no migration. `Register` refuses the tag on another type, a second `deleted` field, `notnull`, `default=`, `pk` and `created` or `updated` on the same field. See [soft delete](docs/guides/models-and-tags.md#soft-delete).

- **`tango:"created"` and `tango:"updated"`**, two tags for a `time.Time` field that tanGO fills. `Store.Create` sets both to one instant, keeping a non-zero value the host set; `Store.Update` sets `updated` every time and never writes the `created` column; both are written back into the struct, in UTC truncated to microseconds. `Store.UseClock` replaces the clock for tests. The admin shows the fields read-only and leaves them out of the create form. The columns default to the current UTC time in the database, so a raw `INSERT` is stamped too, and adding a tag to a migrated model makes `tango makemigrations` write one reversible `AlterColumnDefault` step per field and nothing on the next run; rows that already exist keep their `NULL`. `Register` refuses a tag on any other type, a second `created` or `updated` in a model, both tags on one field, a primary key, and `default=` beside a tag. The default needs MySQL 8.0.13 or newer. `FieldMeta` gains `Created`, `Updated` and `Deleted` (the last is reserved for a following change). See [created and updated timestamps](docs/guides/models-and-tags.md#created-and-updated-timestamps).

- **The admin answers HTMX requests without swapping in the login or an error page.** Behind the admin's sign-in, a request carrying `HX-Request: true` gets `401` with `HX-Redirect` to the login page when there is no session, its `next` taken from the page the browser shows (`HX-Current-URL`, when it is a same-host admin path), and `403` with `HX-Refresh: true` for a non-staff account or an Admin page POST without a valid token. Requests without the header are answered as before, and the header never grants access. tanGO ships no HTMX. See [admin pages](docs/guides/admin-registration.md#admin-pages) and the recipe for [enhancing an Admin page with HTMX and Alpine](docs/guides/admin-registration.md#enhancing-an-admin-page-with-htmx-and-alpine).

### Changed

- **The admin changelist's pager is `tango.Paginate`'s.** The page clamp, the offset and the previous and next links now come from `tango.Paginate`, so the admin and a host's public lists follow one rule. The numbered window changes shape: the first and last page and two pages either side of the current one, with an ellipsis for each gap, instead of two at each end and three either side. A last page that is exactly full no longer fetches an extra row to find out there is no next page.

- **`admin.ContentSecurityPolicy()` allows the response's nonce for scripts and styles.** `script-src` and `style-src` are now `'self'` plus `tango.NonceSource()`, so an Admin page can carry a small inline `<script>` or `<style>` block, such as htmx configuration, with the value of `tango.CSPNonce`. Every other directive is unchanged, the admin's own pages use no nonce, and a nonce never allows an inline `style` attribute or event handler. A host that composes the policy now sends one nonce per response. See [the admin](docs/guides/content-security-policy.md#the-admin).

### Fixed

- **The admin's sign-in page no longer shows the sidebar.** The sidebar, its phone backdrop and the menu button are rendered only inside a staff session, so the sign-in page and a non-staff account's 403 page show no empty "Models" navigation. The sign-in card's heading now reads the `WithBranding` name, which it ignored before, and falls back to `admin.login.title`.

- **Changelist pages are stable.** The changelist now always ends its order with the model's primary key: after `Options.Ordering` when that does not already name it, and on its own when a model sets no `Ordering`. Before, a model without `Ordering` was paged with no order at all, and rows that tied on a non-unique `Ordering` came back in whatever order the database chose, so a row could appear on two pages or on none. A model without `Ordering` now lists its rows by primary key.

- **Switching the admin theme on a changelist keeps the page.** The theme switch returned to the bare list, dropping the search, filters, page and Column sort. On a changelist it now returns to the same page with its validated state, as the row density switch already did; other pages still return to their path.

## [0.11.1] - 2026-12-04

### Added

- **`tango.NewLogger`**, an opt-in logger for platforms that infer severity from the stream a line is written to or read a JSON `level` key. `slog.SetDefault(tango.NewLogger())` makes everything that falls back to `slog.Default()` write one JSON object per line to standard output, with a `time`, a lowercase `level` and a `message`. `TANGO_LOG_FORMAT` (`json` or `text`), `TANGO_LOG_STREAM` (`stdout` or `stderr`) and `TANGO_LOG_LEVEL` (`debug`, `info`, `warn` or `error`) set its defaults, and `WithLogFormat`, `WithLogLevel` and `WithLogWriter` override them. It never fails: a value it does not recognise falls back to its default and one `tango.logger.invalid_setting` warning names each, whatever the level. tanGO does not call `slog.SetDefault` itself, so an application that does not call `NewLogger` logs as before. It does not write a `severity` key, which Google Cloud Logging reads instead of `level`. See [logging in production](docs/guides/observability.md#logging-in-production).

## [0.11.0] - 2026-11-29

### Added

- **`admin.Lookup`**, an admin widget for a foreign key whose related model is too large to list in a `<select>`. Declared per field in `Options.Widgets` (`admin.LookupOptions{Search}`, else the related model's `Options.Search`, with its `Label` for the text), it replaces the select with an editable combobox that searches as the staff user types: ten results with a "more results" note, Up, Down, Enter and Escape, a **Remove** button for a field that is not `notnull`, and a message that leaves the value alone when a search fails. Without JavaScript the field is a text input holding the related key with the row's label beside it. The form reads the one row the field points at, by primary key, and no longer lists the related model, on create, edit, a refused save and a read-only field (which shows `label (key)`). Each lookup field adds one staff-only route, `GET /admin/<model>/_lookup/<Field>/?q=`, answered with JSON of at most ten `{value, text}` pairs and `Cache-Control: no-store`, from one limited query that returns only the key and the label. Matching is the changelist search's `LIKE '%text%'` plus an exact match on an integer primary key, so `%` and `_` are wildcards and case follows the database. A foreign key that is also in `Options.Filters` uses the same combobox in the changelist filter, past the select's 100-row cap. `Register` fails with `admin.ErrInvalidLookup` for a field that is not a foreign key, a related model not registered with the admin, or missing or non-string search fields. `FieldContext` gains `RelatedLabel`, `LookupURL` and `Required`, and `admin.LookupWidget` is the optional interface. New translation keys: `admin.lookup.remove`, `.results`, `.none`, `.more`, `.error`, `.chosen`, `.cleared` and `.current`. A foreign key without `admin.Lookup` renders and queries as before. The `api-with-admin` example uses it for `Post.AuthorID`. See [foreign keys chosen by search](docs/guides/admin-registration.md#foreign-keys-chosen-by-search).
- **`lifecycletest.Start(t, registry)`** runs the `Start` hooks of the lifecycles a host registered, in registration order, against a test database, the way `ServeContext` does before it listens, so a startup seed or warm-up can be tested without serving. It stops at the first error after stopping the lifecycles that already started, runs the `Stop` hooks in reverse when the test finishes, and never starts the internal scheduler lifecycle. The application-lifecycle guide and agent recipe gain a "Seed rows on first start" section: one transaction, `Count` then `Create`, idempotent, and why it is not a migration.
- **`admin.File`**, an admin widget for a `string` field that holds an uploaded file. The staff user picks a file in the create or edit form; it goes to a `storage.Store` and the field holds its generated key. No new file keeps the current one, a new file replaces it and the **Remove** checkbox clears it. The old object is deleted only after the row is saved, a failed save deletes the new object and keeps the old key, and a failed delete is logged without failing the save. `admin.FileOptions` sets `Put` (`MaxSize` is required and positive), an optional `Store`, and an optional `URL` function for the link beside the field; without one the store's `storage.PublicURLer` is used, and without that the key is shown unlinked. A file past its limit or of a type the field does not allow shows beside the field in plain words, keeps what was typed, and stores nothing; any other store error is logged and shown as a generic message. The form is `multipart/form-data` only when a field has a file widget (the optional `admin.FileWidget` interface), and every other widget still reads its values through `FieldValues`. The store is the field's `FileOptions.Store`, else `Registry.SetStorage`, else a local `./storage` directory (or `TANGO_STORAGE_DIR`) that logs `tango.admin.storage_local_fallback` at startup and fails `tango check` so a deployed site does not rely on it. A file field on a non-string field, with no size limit, or with an unusable fallback directory fails at startup naming the field (`admin.ErrInvalidFile`). A form shown again with an error does not keep a file picked for the refused save: the new object is deleted and the file must be chosen again. A field listed in `Options.ReadOnly` shows its file and takes no upload.
- **`Registry.SetStorage` and `Registry.Storage`** hold the one object store the framework's own features use. A second `SetStorage` fails with `tango.ErrStorageAlreadySet` and keeps the first, and a nil store is refused.
- **`storage.PublicURLer`**, an optional capability of a `Store`: `PublicURL(key) (string, bool)` returns where an object is served publicly, for a preview or a link. The `storage/s3` and `storage/gcs` adapters implement it from a new optional `Config.PublicURL` (an R2 public bucket, a CDN host) joined with `Prefix` and the key, and report false when it is not set. `storage/local` and the memory store do not implement it. The adapters' own `PublicURL` field is validated at `New` as an absolute http(s) URL with no credentials, query or fragment.
- **`storage.ReadForm`** reads a `multipart/form-data` request that holds text fields and files, and stores each declared file with its own `PutOptions` (`FormOptions.Files`). It returns the text fields in `Form.Values` and the stored files in `Form.Files`, and a field where no file was chosen is simply absent. With `FormOptions.TokenField` and `CheckToken`, the first part must be that field with an accepted value, and it is verified before any other part is read, so a forged request stores nothing (`storage.ErrFormToken`). A file in an undeclared field is `storage.ErrUnexpectedFile`, a second file in one field is `ErrMultipleFiles`, and a text field or the text fields together past their bounds is `storage.ErrFieldTooLarge`. Any failure deletes every object the call stored, even when the request's context is done. A store's refusal of a file (`storage.ErrFileRefused`, wrapping `ErrTooLarge` or `ErrTypeNotAllowed`) does not stop the read: the text fields and the reasons come back in `Form.Values` and `Form.Refused`, so a form can be shown again with what was typed. `FormOptions.Stores` gives a file field its own store. `storage.Upload` is unchanged.
- **Staff-only admin pages.** `admin.RegisterPage(registry, admin.Page{Path, Title, View, Nav})` serves a host's own page at `/admin/<path>/` behind the admin's session gate: a visitor who is not signed in is sent to the login and brought back, and an account without staff access gets the admin's 403 page. A reusable app registers a page from its own registration function, as it registers a model, and registers it before the admin is installed. `Nav: true` lists the page in the sidebar after the models. Inside the View, `admin.CurrentUser(ctx)` returns the signed-in username, `admin.CSRFToken(ctx)` the token a form posts as `csrf_token`, and `admin.RenderPage(ctx, title, body)` wraps the body in the admin layout. A POST to a page needs that token, as the admin's own forms do. A path that is empty, not one lowercase segment, reserved by the admin, repeated, or also a model's admin path is refused with `admin.ErrInvalidPage`, `admin.ErrReservedPagePath` or `admin.ErrDuplicatePage`.
- **Composite indexes and unique tuples.** `model.Index(fields...)` and `model.Unique(fields...)` (each with `.Named(name)`) are extra arguments to `Register`: an index or unique constraint over two or more fields, in the order given, by Go field name. `ModelMeta.Indexes` lists them as `IndexMeta`, and `model.ErrInvalidIndex` is the refusal for fewer than two fields, a repeated, unknown, relation or primary-key field, a bad or colliding name, a derived name over 63 bytes, a tuple declared twice, or an ordinary index over a tuple that is already unique. `tango makemigrations` writes the new steps `CreateCompositeIndex`, `DropCompositeIndex` and `RenameCompositeIndex`, drops an index before a field it uses, renames a derived name after table and field renames, and writes nothing when only the order of the declarations changed. A new unique tuple is checked against existing rows before any DDL, on apply and on rollback, reporting the number of repeated groups and one primary key and never the values; rows with a `NULL` member never collide on any database. A hand-written `DropColumn` on a column a multi-column index holds is refused. When MySQL refuses to drop a composite index that a foreign key needs (error 1553), the error names the index and column and says how to get past it. A registration with no options, and every existing migration, behave as before; nothing needs to be migrated. See [composite indexes](docs/guides/models-and-tags.md#composite-indexes-and-unique-tuples) and the [limits](docs/limitations.md#composite-index-limits). The `board` example indexes a comment's post and creation time.
- **`tango check` reports a page registered after the admin was installed**, as it does for a model. The check's description now reads "admin lists every model and page registered with it".
- `admin.Lookup`, `admin.File` and admin pages (`admin.RegisterPage` and its helpers) are best-effort, like `admin.Widget`: a minor release may change them. Their translation keys follow the covered translatable-text rule. See [what is not covered](docs/compatibility.md#what-is-not-covered).

### Changed

- **`model.Registry.Register` is variadic** (`Register(value any, opts ...RegisterOption) error`) to take `model.Index` and `model.Unique`. Calls compile unchanged; code that stores the method as a `func(any) error` or requires the old signature through an interface needs a one-line adjustment. See [upgrading](docs/upgrading.md#v010x-to-v0110).
- **`tango shell` runs Yaegi v0.16.3, up from v0.16.2.** What the interpreter cannot run is unchanged, and `help()` and the shell guide name the new version.
- **The admin's message for an integer field** (`admin.error.not_whole_number`) now reads "Enter a number without decimals." instead of "Enter a whole number.". The key does not change, so a catalog that translates it keeps working.
- **Dependencies:** `github.com/go-sql-driver/mysql` v1.10.2, `github.com/jackc/pgx/v5` v5.13.0, `github.com/traefik/yaegi` v0.16.3, `golang.org/x/crypto` v0.59.0, `golang.org/x/net` v0.63.0, `golang.org/x/sys` v0.50.0, `golang.org/x/term` v0.48.0 and `modernc.org/sqlite` v1.63.0 in the root module; `google.golang.org/api` v0.317.0 and `cloud.google.com/go/storage` v1.71.0 in `storage/gcs`; `aws-sdk-go-v2` v1.48.0 and its `config` v1.33.21 in `storage/s3`; and `go-redis` v9.24.0 in `cache/redis`.

### Fixed

- **Saving an empty `notnull` foreign key, time or date in the admin no longer answers `500`.** The form shows "This field is required." (`admin.error.required`) beside the field and writes nothing, also for a `ReadOnly` one left empty on create. A `notnull` foreign key's select now reads "Choose …" (`admin.fk.choose`) while no row is chosen and has no empty choice once one is selected; a custom widget receives the same `SelectOptions`. A host catalog should add both keys.

## [0.10.0] - 2026-11-14

### Added

- **Exact-schema tag options.** `int4` (a 4-byte integer, `SERIAL` for a PostgreSQL key), `naive` (`timestamp without time zone`), `notnull`, `default=v` (a string, boolean or integer) and `unique=name` / `index=name` (explicit index names) let a migration describe an existing database exactly. They are opt-in: a model that uses none generates what it did before. A tag that uses any of them is parsed strictly. See [exact schema](docs/guides/models-and-tags.md#exact-schema).
- **Migration steps** `AlterColumnNotNull`, `AlterColumnDefault` and `RenameIndex`, an optional `Name` on `CreateIndex`, `DropIndex` and `AlterColumnUnique`, and width, time-zone and typed-default fields on `AlterColumnType`. `tango makemigrations` generates them for changes to the options above instead of refusing, including an irreversible `int4` to bigint widening (which also moves a PostgreSQL sequence to `bigint`) and a `naive` to time-zone widening (values read as UTC). Setting `NOT NULL` checks for `NULL` rows before any DDL. See [exact-schema changes](docs/guides/migrations.md#exact-schema-changes).
- **`migration.ValidateModels`**, run by `tango.Check` and `tango.DumpModels`, refuses a foreign key whose width differs from the key it references (MySQL rejects the mix) and an index name used twice in the schema.
- **A handshake between `tango makemigrations` and the app.** The CLI passes `tango-exact-schema-v1` after `-tango-dump-models`; an app whose models use the new options refuses to dump without it, so an older CLI cannot drop them silently. `makemigrations` also warns when the app's `go.mod` requires tango below v0.10.0.

### Changed

- **Migration files that use an exact-schema attribute are written under `V2` step kinds**, which a reader older than v0.10.0 refuses by name. Files that use none are written as before.
- **`makemigrations` refuses a `--rename` of a field or model with an explicitly named index,** and a new `notnull` field with no default on an existing table.

## [0.9.0] - 2026-11-10

### Added

- **`model.Date`**, a calendar date with no time of day and no zone. It is a model field with the `unique` and `index` tags (`pk` is rejected), stored as `DATE` on SQLite, PostgreSQL and MySQL. It has `NewDate`, `MustDate`, `ParseDate`, `DateOf`, `In`, `AddDays`, `Compare` and the usual accessors, and it marshals as a `null` or `"YYYY-MM-DD"` JSON value. Its zero value means no date, and several zero dates are several `NULL` values under a unique constraint.
- **Date support across tanGO.** The admin shows a date input and parses it strictly, the shell prints and accepts `YYYY-MM-DD`, migrations generate a `date` column, and OpenAPI describes a `model.Date` body value as a `date` string that also allows `null` (a zero date marshals as `null`), and a query parameter as a non-nullable `date` string. Date supports `=`, `!=`, the range operators, `IN`, `IS NULL` and `IS NOT NULL`.
- **`admin.error.not_date`** is the message a Date field shows for a value that is not `YYYY-MM-DD` (English fallback "Enter a date as YYYY-MM-DD.").
- **`migration.Validate` rejects conflicting migration numbers.** The registry is invalid when one app registers the same `(App, Name)` twice, or two names in one app share a leading four-digit number. The same number in two apps is valid. `Validate` returns `migration.ErrConflictingMigrations`, wrapped with one deterministic error that lists every conflict. The check reads the registry, not the database, and has no bypass. See the [migration numbers and conflicts](docs/guides/migrations.md#migration-numbers-and-conflicts) section of the migrations guide.
- **`ProjectStatus.MigrationError`** (JSON `migrationError`) carries a registry conflict. Status and `tango tui` report it without failing, and the TUI does not offer to apply migrations while it is set.
- **Relation loading.** `Query.Preload` loads relation fields onto the rows `List` and `First` return. A relation is a field tagged `tango:"belongs_to=Field"` (a pointer to a named struct) or `tango:"has_many=Field"` (a slice of named structs), where `Field` is the foreign key it uses. A dotted name such as `"Comments.Author"` loads nested levels, at most three segments deep and twenty distinct reads per query. `Store.Related` and `Store.RelatedMany` are the batch reads underneath, usable on any store, and each writes into a caller-owned map. A relation field is not a column: no migration is generated, and `Create` and `Update` ignore it. A nested read runs in one read-only REPEATABLE READ transaction; on SQLite it blocks writers for its duration. See [loading related rows](docs/guides/relationships-and-admin-foreign-keys.md#loading-related-rows).
- **`model.ModelMeta.Relations`**, **`model.RelationMeta`**, **`model.ErrInvalidRelation`** and **`Registry.ValidateRelations`** describe and check the relation fields. `Config.Check` runs `ValidateRelations` beside `ValidateForeignKeys`, so a relation whose key does not name a foreign key to its model, or whose key type differs from the primary key type, fails the check.

### Changed

- **A zero `time.Time` is stored as `NULL` on SQLite and PostgreSQL, as it already was on MySQL.** Before this change SQLite and PostgreSQL wrote year 0001. Only future writes change. A year-0001 row written earlier still reads as the zero `time.Time`. Before this change an unset time sorted first on SQLite and PostgreSQL. Now NULL ordering is native to each dialect: in ascending order an unset time sorts first on SQLite and MySQL and last on PostgreSQL. See the upgrade notes for the optional cleanup.
- **`Store.Query` and `Store.QueryRow` reject a zero `time.Time` or zero `model.Date` argument** with `ErrInvalidQuery`, before any SQL runs. Bind `nil` for NULL.
- **A zero `time.Time` or zero `model.Date` is rejected as a query value.** `=`, `!=`, `>`, `>=`, `<`, `<=` and every `IN` element return `ErrInvalidQuery` before any SQL runs, and the message names `db.IsNull` and `db.IsNotNull`. Code that compared against a zero time to find unset rows must use `IsNull`.
- **The admin changelist loads each labelled foreign-key column with one related read per page.** Before, it looked up each cell's label on its own, up to 26 reads per foreign-key column on a page. A failed label read is still logged and the column shows the raw keys.
- **`-migrate` and `migration.ApplyPending` refuse a conflicting registry before any database access.** No `tango_migrations` table is created, and nothing is read or applied. A registry that applied before may now be refused until one migration is renumbered. See [upgrading](docs/upgrading.md#duplicate-migration-numbers-are-refused).
- **`tango check` reports migration conflicts with configuration failures**, in the same `check failed: ...` error.
- **`tango makemigrations` refuses a conflicting registry**, exits 1 with `tango makemigrations: ...`, and writes no files.
- **`-tango-dump-models` refuses a conflicting registry** with `check failed: ...`, whatever other flag is given, and prints no models. `-migrate -down` is the exception: it is the recovery path, is not subject to this check, and on a fresh database may create the tracking table before it reports that there is nothing to roll back.
- **`tango shell` runs Yaegi v0.16.2, up from v0.16.1, and now runs a range over an integer (`for i := range 3`).** A range over a function still fails, and stays on the shell's list of Go it cannot run.
- **Dependencies:** `github.com/jackc/pgx/v5` v5.12.0, `modernc.org/sqlite` v1.61.1 and `golang.org/x/net` v0.62.0 in the root module; `google.golang.org/api` v0.310.0 in `storage/gcs`.

### Fixed

- **The admin's phone drawer no longer slides shut when a page loads.** A page styled before `nav.js` ran animated the drawer from open to closed on load. The drawer now takes its closed place without a transition, and opening and closing animate as before.
- **`RollbackLast` fails before any `Down` on an unorderable tie, and never guesses.** When rows sharing the latest `applied_at` cannot be ordered, it returns `migration.ErrUnorderableTie` where it used to roll back the row with the greatest name. A target registered more than once returns `migration.ErrAmbiguousRollbackTarget`. A tie that can be ordered rolls back as before.

## [0.8.1] - 2026-11-03

### Added

- **`tango.ErrInvalidBody`** matches, with `errors.Is`, every error `Context.Bind` returns for a malformed request body. The decoder's error stays reachable through `errors.As`.

### Changed

- **The default database pool keeps up to 256 idle connections, up from 32.** With 32, a server handling more than 32 queries at once closed each connection it released and opened a new one for the next request; on PostgreSQL every new connection starts a server process. Measured on a 36-CPU host, single-pet reads at 128 concurrent clients opened about 1,360 PostgreSQL sessions per second and served half the requests per second of 64 clients. The number of open connections is unchanged (unlimited), and a pool bounded with `SetMaxOpenConns` or set with `tango.WithDBPool` is left as it was. A server that briefly handles up to 256 concurrent queries now keeps that many PostgreSQL connections open afterwards; pass `tango.WithDBPool` with `MaxIdle` or `MaxIdleTime` to hold fewer.

### Fixed

- **A malformed request body bound with `Context.Bind` answers `400`, not `500`.** A View that returns the `Bind` error unhandled now gets `400 {"error":"invalid request body"}` and no View-error log. A JSON syntax or type error, or an end-of-input error (`io.EOF`, `io.ErrUnexpectedEOF`), counts as malformed wherever it comes from: the decoder, a custom `UnmarshalJSON`, or the body reader when a client disconnects mid-body. Other `Bind` failures, a body over a `MaxBodySize` limit included, keep their answers (`500`, and `413` respectively).

## [0.8.0] - 2026-10-31

Host upgrade notes for v0.8.0, upgrading from v0.7.0, are in [docs/upgrading.md](docs/upgrading.md).

### Added

- **Security headers and a typed Content-Security-Policy.** `tango.SecurityHeaders` is opt-in middleware that sets a Content-Security-Policy and the companion headers `X-Content-Type-Options`, `Referrer-Policy` and `X-Frame-Options`, and sets `Strict-Transport-Security` over TLS when `tango.WithHSTS` is given. Installed with no options it applies the strict baseline, `tango.StrictCSP()`. A policy is a `tango.CSP` built from `tango.Source` values (`Self`, `None`, `Host`, `Scheme`, `Data`, `Blob`, `NonceSource`, and `UnsafeInlineStyle` for `style-src`), so there is no raw-string policy. Installs at several tiers (global, group, route, admin) compose as the guide describes: the innermost install's policy is the one sent. `tango.CSPNonce` and `tango.NonceAttr` give a template the request's nonce. `admin.ContentSecurityPolicy()` is the policy the admin's pages satisfy, composed with `admin.WithMiddleware`. `swaggerui.WithContentSecurityPolicy` serves the Swagger UI page under an application's policy, and `swaggerui.New` takes these options, so a call with no arguments is unchanged. The new API has no effect until an application installs it. See the [content security policy guide](docs/guides/content-security-policy.md).

### Changed

- **The strict baseline restricts form submissions to the application's own origin.** `tango.StrictCSP()` now includes `form-action 'self'`, so the Content-Security-Policy sent when no policy option is given gains that directive. The browser refuses a form that posts to another origin under the baseline. An application that posts a form to another origin supplies a policy whose `FormAction` lists that origin.

- **`tango.UnsafeInlineStyle()` is valid only in `style-src`.** `tango.WithContentSecurityPolicy` panics, when the middleware is built, with a message that names the directive, if the source appears in `default-src`, `script-src` or any other directive. Before this change the policy rendered `'unsafe-inline'` in that directive. **Upgrade note:** a policy that names `UnsafeInlineStyle()` outside `StyleSrc` now panics when the middleware is built. Move the source into `StyleSrc`.

- **The admin phone drawer opens and closes without animation when the operating system asks for reduced motion.** The drawer's slide is replaced by an immediate change under `prefers-reduced-motion: reduce`.

- **The admin changelist row checkboxes are larger click targets.** Each row checkbox sits in a label at least 24 CSS pixels square, so a touch on a phone selects the row rather than missing it.

- **The admin's breadcrumb links and the labels beside form checkboxes are at least 24 CSS pixels tall.** Both were 20 pixels tall on a phone, below the size a touch reliably hits.

- **The admin's list, form, delete, bulk outcome, sign-in, dashboard and error pages each have their own browser tab title.** The title starts with the page's heading, such as "Crud products · tanGO Admin", and the sign-in page reads "Sign in · tanGO Admin". The bulk delete outcome page is titled with its action, "Delete selected".

- **The admin's create and edit forms explain a failed save.** A save with more than one problem shows a summary above the first field, headed with the count ("Fix 2 problems to save this book.") and listing each problem as a link to its field. Each link is the field's label followed by its message. Focus moves to the summary when the page renders; a save with one field problem moves focus to that field instead, and the summary is shown for one problem only when it is not tied to a field. Built-in widgets print each field's help text between its label and its control. A host widget keeps the help text beneath its control, unless its own markup prints it. The empty foreign key choice reads "No author selected", the add button beside a foreign key names the target in visible text ("Add new author") after a "+" that is hidden from assistive technology, and Cancel names the list it returns to.

- **Admin outcomes appear in a status region on every page.** After a create, save, delete or bulk delete, the next admin page shows the outcome in one `role="status"` region above the content, with a Dismiss control. The outcome is carried in a cookie signed with a key derived from the admin session, so it cannot be forged and is shown only to the session that set it. The page that shows the outcome expires the cookie in the browser; the server also stops accepting a copy of it 300 seconds after it was set. A copy taken before that time is still accepted until then. The bulk delete redirect no longer carries a `deleted` query parameter. **Upgrade note:** a host that read that parameter must read the status region's outcome instead.

- **Admin save errors name the field and keep what you typed.** A value that is not a number, a date or valid JSON shows a plain message beside its field, and the other values in the form stay as submitted. A duplicate unique value returns 422 with a message beside the field, where it returned a server error before. **Upgrade note:** a programmatic caller that treated a duplicate-value save as a 500 must expect 422. A foreign key that no longer exists, and a delete the database refuses because other rows still use the row, show a plain message instead of a server error. The raw parser and database text is never shown. Messages come from `admin.*` keys with English fallbacks, so a host catalog overrides one key at a time. The sidebar, headings, breadcrumbs and messages name a model with its display noun (`admin.Options` `SingularName` and `PluralName`), not its Go type name. The style guide is `admin/MESSAGE_STYLE.md`.

- **The JSON and Markdown widgets show their editors without script, and hide what is empty.** Without JavaScript the Formatted panel of the JSON field and the Preview panel of a Markdown field are visible, stacked under the editor. The Formatted box and the Preview frame stay hidden until they have content, so the editor is the only visible control. With the script, the tabs show and the inactive panel is hidden as before.

- **The dark header is distinct from the sidebar.** The admin header has its own surface token: in the dark theme it is a lighter navy than the sidebar and the page, so the bands read apart. In the light theme the header is opaque white, where it was translucent and blurred before.

- **The widget tabs have a selection edge and a focus ring.** The selected tab is marked with a navy edge in the light theme and a cyan edge in the dark theme, and a focused tab shows a ring with an offset. Tab targets are at least 36px tall.

- **On a phone, the form's Save and Cancel buttons are full width.** Below 640px each takes the full width of the form, one above the other, with Cancel's text wrapping rather than overflowing.

- **The invalid JSON message is one sentence in the status line.** The Formatted view of an invalid document shows the sentence in the field error style, and its box stays empty.

- **The bulk delete bar states its selection, and the dialog names the count.** The bar is visible once the script runs. With no row picked, its count slot shows the reason "Select rows to delete them." and Delete selected is disabled and described by that reason; with a row picked, the count shows the selection and the button is enabled. The table's select-all is hidden on a phone, where a "Select all on this page" control in the bar takes its place. The dialog title names the count with singular and plural copy, and lists up to ten names followed by "and N more". The rejected bulk-delete page shows the section's plural name as its heading, the plain reason beneath it, and a "Back to" link. Its breadcrumb current item is "Delete selected".

- **`admin.Options` names a model's rows for messages.** The new `SingularName` and `PluralName` fields give the noun used in headings, empty states, bulk outcomes and field messages. Unset, the humanized Go name is used.

- **The admin widget script no longer uses the `{error}` message placeholder.** No message the widgets show carries it, so a translation need not keep it. The `{count}` and `{max}` placeholders are unchanged.

- **The `data-activity` and `data-markdown-status` attributes are gone from admin markup.** No script or stylesheet in tanGO reads them. Admin HTML is outside the covered API, but a host that styled or selected those attributes needs another selector.

- **The admin serves a precompiled stylesheet and no longer loads Tailwind from a CDN.** The admin's stylesheet is generated by `scripts/admin-css.sh` and served from a content-hashed URL. The admin's pages no longer contain inline script, inline style or `onclick` handlers: navigation is a hashed script bound with event listeners. The admin's colour tokens and its light and dark selection are unchanged. **Upgrade note:** host widgets can rely only on the token utilities (`text-`, `bg-`, `border-` and `ring-` for the admin's token names), including their opacity variants such as `text-ink/60`, which the stylesheet styles at Tailwind's default opacity steps. Other Tailwind utilities need the host's own stylesheet: the admin's stylesheet contains them only because the admin's own templates use them, and a release may remove them. A host widget or template that needs other classes, or relied on Tailwind loading at runtime, ships its own stylesheet from a content-hashed URL. Under `admin.ContentSecurityPolicy()` a host widget's inline `style` attribute or inline event handler is blocked.

- **The admin shell is lighter and easier to use with a keyboard and on a phone.** The sidebar takes a light tinted ground in the light theme (the card surface in dark) and lists models as soft pills, the current one marked with `aria-current`. Every page starts with a skip link to the main content. Edit, delete, new and rejected bulk-delete pages show breadcrumbs. On a phone the menu opens a drawer with a Close button, Escape and the backdrop close it, focus moves into it and back, and the page behind it is inert while it is open; the drawer applies only when the admin's script runs, so a phone without script keeps the model list in the page. A new `scrim` colour token dims the page behind the drawer and the bulk delete dialog in both themes.

- **Admin error pages are HTML, and a server failure shows a short request reference.** Access denied, an expired form, a missing row, a throttled sign-in and a server failure now render an HTML page in the admin's layout, with a title, one sentence and a next step, where they returned a JSON or plain-text body. Programmatic callers of these routes that read the JSON error body now receive the HTML page. A server failure shows the first eight characters of the request's reference when the host runs `tango.RequestID` (a non-hexadecimal ID shows up to sixteen characters), and nothing technical. The full error is logged on the same line as `reference=`, so a support report can be matched to the log line. Without `tango.RequestID` the page shows no reference. A method an admin page does not handle gets the HTML page with an `Allow` header listing the methods it does handle. The access page and any failure before the account is known show no model names. A request the router refuses for an unmatched path is still answered by the router. The Markdown preview route keeps its JSON responses, and so do the 400 responses to an invalid density or theme value, which a browser form sends only when its value was edited by hand.

- **The admin changelist is denser on a desktop and reads as cards on a phone.** The table sits in one white card with a sticky header, and its numeric columns are right-aligned with tabular figures. A row's Edit and Delete links name the row for assistive technology (for example "Edit Notes on Type"). Below 768px each row becomes a card with its values labelled and its actions at the foot, so the changelist no longer scrolls sideways on a phone. A Row density control switches between comfortable (the default) and compact; it posts to `/admin/density/` with the session's CSRF token and stores the choice in the `tango_admin_density` cookie, which the server reads when it renders the page. Without script the control works as a form. **Upgrade note:** the changelist's markup and class names are not covered by the compatibility promise, and a host must not restyle the table through them. A host that needs different table styling ships its own stylesheet.

- **The admin changelist states its range and offers a clear action for its search and filters.** The search field is a `type="search"` input, with a Clear search link while a query is set. The applied filters are named above the table with a Clear filters link, which keeps the search. The result line reads "Showing 1 to 25 of 60 books", or "3 books" when every row fits on one page, using the model's display noun, and a filter with no choices shows no label without its control. Pagination links show a focus ring. The filter query keys and the pagination routes are unchanged.
- **`admin.Widget` takes the request context (best-effort API change; host custom widgets must adapt).** `Render` and `Parse` now receive the request's `context.Context` as their first argument, so a widget translates its own text with `i18n.T(ctx, key, fallback)` and a host catalog can word it. The built-in JSON and Markdown widgets now localise their text through the same request context, and the English-only widget limit is removed. `admin.Widget` is best-effort (see [what is not covered](docs/compatibility.md#what-is-not-covered)), so this is a minor-release change, not a compatibility break.

  **Migration (before and after):**

  ```go
  // before
  func (w myWidget) Render(f admin.FieldContext) template.HTML
  func (w myWidget) Parse(f admin.FieldContext, form admin.FieldValues, dest reflect.Value) error

  // after
  func (w myWidget) Render(ctx context.Context, f admin.FieldContext) template.HTML
  func (w myWidget) Parse(ctx context.Context, f admin.FieldContext, form admin.FieldValues, dest reflect.Value) error
  ```

  Use `_ context.Context` where the widget has no message to translate. Add `"context"` to the file's imports.

  **Compile breaks a host sees:** (1) a type stored as an `admin.Widget`, in `Options.Widgets` or returned from a function that returns `admin.Widget`, fails with "wrong type for method Render/Parse"; (2) a direct call `w.Render(f)` or `w.Parse(f, form, dest)` on any widget, including `admin.JSON()`, `admin.Markdown(...)` and `admin.Textarea()`, in host code or host tests, fails with "not enough arguments"; (3) a decorator that wraps an inner widget fails in its own methods and in the call to the inner widget; (4) a host interface that embeds `admin.Widget` or declares the two methods fails where a value is assigned to it; (5) a file that declares the new methods fails until it imports `context`. **Silent break:** a type assertion to an interface that still has the old method shape, such as `interface{ Render(admin.FieldContext) template.HTML }`, compiles and then reports false at run time; search for such assertions. `admin.PreviewWidget` and its `Preview(ctx, source)` method are unchanged.

- **Empty states name the model and say what to do next, and badges and alerts carry their state in words.** A changelist with no rows reads "No books yet." with one sentence and one "+ Add book" action. A search with no match reads "No books match “lemon”." with a Clear search action, and a filter with no match reads "No books match the selected filters." with a Clear filters action; neither says the model has no rows. The dashboard's database state and pending migrations are text badges, and an unavailable or unconfigured status or activity card shows a warning or neutral alert. Colour is never the only signal. Badges use the `badge-success`, `badge-danger`, `badge-warning` and `badge-neutral` classes; `badge-true` and `badge-false` keep their names.

- **The accounts error message takes its colour from a stylesheet.** The error paragraph on the account pages uses a class that a hashed accounts stylesheet defines (`red`, as before), instead of an inline `style` attribute. No setting changes.

- **`storage.Serve` sends a sandbox Content-Security-Policy on every object response.** Each GET and HEAD response for a stored object, including ranged and conditional responses, now carries `Content-Security-Policy: sandbox; default-src 'none'`. A browser that shows the object inline then runs it in an opaque origin with no script and no subresources, so an uploaded file cannot run script in your application's origin. Error responses from `Serve` (a missing key, a method other than GET or HEAD) carry no policy. **Upgrade note:** existing served objects now send this header, which changes how a browser displays an inline object, most visibly a PDF. Set `storage.ServeOptions{SkipSandboxPolicy: true}` on a route that must keep the previous behavior. Nothing else in the response changes. See the [uploads guide](docs/guides/uploads.md#delivering-a-file).

### Fixed

- **A foreign key field is labelled with a capitalized name when its target model has a lowercase Go type name.** The admin form and its failed-save summary showed the target's name with a lowercase first word, such as "capture Book"; it now reads "Capture Book".

- **A rejected bulk delete is titled with its outcome, and the admin's model index has a page title.** The rejection page's browser tab title reads "Nothing was deleted · tanGO Admin" instead of "Delete selected · tanGO Admin". The empty model index at `/admin/` reads "Models · tanGO Admin".

- **Dismissing the admin status notice leaves keyboard focus in the page content.** Enter on the notice's Dismiss control reloads the page, and focus previously fell to the page body. The reloaded page now focuses its content region.

### Catalog impact

This table lists every `admin.*` message key that this release renames, replaces or removes, against v0.7.0. A host catalog keeps working: a key that is removed is no longer read, and a renamed or replaced key's text falls back to English until the host translates the new key. A catalog value whose format verbs no longer match the English fallback is ignored in the same way. The admin's name is still the `admin.layout.title` key, and `admin.bulk.rejected_title` keeps its key and wording from v0.7.0. Keys and placeholders are covered API; the English wording is not.

| Old key (v0.7.0) | New key(s) | Change |
|------|------|------|
| `admin.bulk.back` | `admin.bulk.back_to` | Renamed; the placeholder is the plural noun |
| `admin.bulk.deleted_one` | `admin.bulk.outcome_one` | Renamed; the placeholder is the singular noun |
| `admin.bulk.deleted_many` | `admin.bulk.outcome_many` | Renamed; the placeholders are the count and the plural noun |
| `admin.bulk.modal_title` | `admin.bulk.title_one`, `admin.bulk.title_many` | Replaced by a singular and a plural title |
| `admin.button.confirm_delete` | `admin.delete.confirm_button`, `admin.bulk.confirm_one`, `admin.bulk.confirm_many` | Removed; each use has its own key |
| `admin.error.bulk_missing` | `admin.error.bulk_selected_missing` | Renamed; takes the singular noun |
| `admin.error.json_syntax` | `admin.error.json_position` | Renamed; the placeholder is the character position only |
| `admin.error.too_long` | `admin.error.max_length` | Renamed; the placeholders are the limit and the length. The admin no longer reads `admin.error.too_long`, so a host value for it has no effect |
| `admin.fk.add_related` | `admin.fk.add_new` | Renamed; the placeholder is the target model's singular noun |
| `admin.fk.none` | `admin.fk.none_selected` | Renamed; the placeholder is the singular noun |
| `admin.list.empty_body` | `admin.list.empty_first` | Renamed |
| `admin.list.empty_search` | `admin.list.empty_no_match` | Renamed; the plural noun, then the search text |
| `admin.list.empty_filtered` | `admin.list.empty_no_filter_match` | Renamed; the plural noun |

Removed with no replacement; the key is no longer read:

| Old key (v0.7.0) | Change |
|------|------|
| `admin.json.view_invalid` | Removed |
| `admin.json.status_invalid` | Removed |
| `admin.list.result_singular` | Removed |
| `admin.list.result_plural` | Removed |
| `admin.list.for_query` | Removed |

Keys that are new in this release, with no v0.7.0 key to replace, are listed below. Their total is 74: the `admin.*` literals in the non-test Go files of `admin/` that do not appear in the non-test `admin/` files at v0.7.0. Renamed keys also appear in the table above, under their new names.

| New key | English fallback | Arguments |
|------|------|------|
| `admin.bulk.back_to` | "Back to %s" | the plural noun |
| `admin.bulk.confirm_many` | "Delete {count} %s" | the plural noun |
| `admin.bulk.confirm_one` | "Delete 1 %s" | the singular noun |
| `admin.bulk.more_many` | "and {count} more" | the count |
| `admin.bulk.more_one` | "and 1 more" | none |
| `admin.bulk.outcome_many` | "%d %s deleted" | the count and the plural noun |
| `admin.bulk.outcome_one` | "1 %s deleted" | the singular noun |
| `admin.bulk.select_first` | "Select rows to delete them." | none |
| `admin.bulk.select_page` | "Select all on this page" | none |
| `admin.bulk.title_many` | "Delete {count} %s?" | the plural noun |
| `admin.bulk.title_one` | "Delete 1 %s?" | the singular noun |
| `admin.dashboard.status.pending_many` | "%d pending migrations" | the count |
| `admin.dashboard.status.pending_one` | "1 pending migration" | none |
| `admin.delete.confirm_button` | "Delete %s" | the singular noun |
| `admin.delete.refused` | "This %s cannot be deleted because other rows still use it. Remove or change those rows first." | the singular noun |
| `admin.density.comfortable` | "Comfortable" | none |
| `admin.density.compact` | "Compact" | none |
| `admin.density.label` | "Row density" | none |
| `admin.error.back_to_page` | "Back to the page" | none |
| `admin.error.bulk_selected_missing` | "Nothing was deleted. One selected %s no longer exists." | the singular noun |
| `admin.error.csrf_next` | "Reload the page and submit the form again." | none |
| `admin.error.csrf_title` | "Your form expired" | none |
| `admin.error.foreign_key` | "The item you chose no longer exists. Choose another and save again." | none |
| `admin.error.home` | "Back to the admin home" | none |
| `admin.error.invalid_density` | "invalid density" | none |
| `admin.error.json_position` | "This is not valid JSON at character %d. Check that commas, quotes and brackets are in place." | the character position |
| `admin.error.max_length` | "Use at most %d characters. You entered %d." | the limit and the length |
| `admin.error.method_not_allowed_next` | "Go back and use the button on the page instead." | none |
| `admin.error.method_not_allowed_title` | "That action is not available" | none |
| `admin.error.not_date_time` | "Enter a date and time." | none |
| `admin.error.not_found_next` | "Go back to the admin home and find it there." | none |
| `admin.error.not_found_title` | "We could not find that page" | none |
| `admin.error.not_number` | "Enter a number." | none |
| `admin.error.not_staff_next` | "Ask an administrator to give you staff access." | none |
| `admin.error.not_staff_title` | "You do not have access" | none |
| `admin.error.not_whole_number` | "Enter a whole number." | none |
| `admin.error.reference` | "Reference: %s" | the reference |
| `admin.error.server_load` | "This page could not be loaded." | none |
| `admin.error.server_next` | "Try again in a few minutes. If it keeps happening, give the reference below to the site administrator." | none |
| `admin.error.server_save` | "Your changes were not saved." | none |
| `admin.error.server_title` | "Something went wrong" | none |
| `admin.error.sign_in` | "Sign in" | none |
| `admin.error.too_many_login_attempts_next` | "Wait a minute, then sign in again." | none |
| `admin.error.too_many_login_attempts_title` | "Too many sign-in attempts" | none |
| `admin.error.unique_field` | "Another %s already uses this value." | the singular noun |
| `admin.error.unique_form` | "Another %s already uses one of these values." | the singular noun |
| `admin.fk.add_new` | "Add new %s" | the target model's singular noun |
| `admin.fk.none_selected` | "No %s selected" | the singular noun |
| `admin.form.cancel_to` | "Cancel and return to %s" | the plural noun |
| `admin.form.problem_item` | "%s: %s" | the field label and its message |
| `admin.form.problem_one` | "Fix 1 problem to save this %s." | the singular noun |
| `admin.form.problems` | "Fix %d problems to save this %s." | the count and the singular noun |
| `admin.index.title` | "Models" | none |
| `admin.layout.breadcrumb` | "Breadcrumb" | none |
| `admin.layout.close_menu` | "Close menu" | none |
| `admin.layout.skip` | "Skip to content" | none |
| `admin.list.clear_filters` | "Clear filters" | none |
| `admin.list.clear_search` | "Clear search" | none |
| `admin.list.count_many` | "%d %s" | the count and the plural noun |
| `admin.list.count_one` | "%d %s" | the count and the singular noun |
| `admin.list.delete_row` | "Delete %s" | the row's identity |
| `admin.list.edit_row` | "Edit %s" | the row's identity |
| `admin.list.empty_first` | "Add the first %s to see it here." | the singular noun |
| `admin.list.empty_no_filter_match` | "No %s match the selected filters." | the plural noun |
| `admin.list.empty_no_match` | "No %s match “%s”." | the plural noun and the search text |
| `admin.list.empty_no_match_filtered` | "No %s match “%s” and the selected filters." | the plural noun and the search text |
| `admin.list.filter_pair` | "%s: %s" | the filter label and its value |
| `admin.list.filters_applied` | "Filters applied:" | none |
| `admin.list.showing` | "Showing %d to %d of %d %s" | the first row, the last row, the total and the plural noun |
| `admin.login.page_title` | "Sign in" | none |
| `admin.outcome.created` | "The %s was added." | the singular noun |
| `admin.outcome.deleted` | "The %s was deleted." | the singular noun |
| `admin.outcome.saved` | "The %s was saved." | the singular noun |
| `admin.status.dismiss` | "Dismiss" | none |

Same key, English wording or argument changed (placeholders unchanged unless stated):

| Key | Change |
|------|------|
| `admin.button.add_model` | "+ Add %s"; the argument is now the singular noun, not the Go type name |
| `admin.list.search_placeholder` | "Search %s…"; the argument is now the plural noun |
| `admin.create.title` | "New %s"; the argument is now the singular noun |
| `admin.edit.title` | "Edit %s"; the argument is now the singular noun |
| `admin.delete.title` | "Delete this %s"; the argument is now the singular noun |
| `admin.list.empty_title` | "No %s yet." (was "No %s rows yet"); the argument is the plural noun |
| `admin.error.invalid_json` | "This is not valid JSON. Check that commas, quotes and brackets are in place." (was "Not valid JSON.") |
| `admin.error.json_invalid` | "This is not valid JSON. Check that commas, quotes and brackets are in place." (was "Invalid JSON") |
| `admin.error.bulk_invalid` | "Nothing was deleted. The selection is not valid." (was "the selection is not valid; nothing was deleted") |
| `admin.error.csrf` | Keeps its key and placeholders; now one sentence for the page, not the one-line error |
| `admin.error.not_found` | Keeps its key and placeholders; now one sentence for the page, not the one-line error |
| `admin.error.method_not_allowed` | Keeps its key and placeholders; now one sentence for the page, not the one-line error |
| `admin.error.not_staff` | Keeps its key and placeholders; now one sentence for the page, not the one-line error |
| `admin.error.too_many_login_attempts` | Keeps its key and placeholders; now one sentence for the page, not the one-line error |

## [0.7.0] - 2026-10-25

### Added

- **Sequenced realtime frames.** A `Logic` that also implements `realtime.Framer` frames every payload admitted to each member of its room with a per-connection sequence: 1 for the join snapshot, then 2, 3 and so on, restarting at 1 on reconnect. The host owns the wire format. `Join` fails with `realtime.ErrEmptyFrame` (or the wrapped `Frame` error) when the framed snapshot is empty or fails, and the failure does not close the existing connection or admit the new peer. Admitted sends from `Snapshot` keep their sequence and are not rolled back; a send whose `Frame` errors or overflows the queue closes the existing connection, which stays closed. A `Logic` that does not implement `Framer` is unchanged. See the [realtime guide](docs/guides/realtime-websockets.md#sequenced-frames).

- **Google Cloud Storage adapter (experimental, separate module).** `storage/gcs` is a `storage.Store` on Google Cloud Storage, in its own Go module so no cloud SDK reaches a project that does not import it. `gcs.New` authenticates with application-default credentials, workload identity or explicit credentials, and `gcs.NewFromClient` takes a client the host built. Writes are create-only and atomic, and a retried write that already committed is confirmed by a per-write token, checksum and size rather than reported as a collision. Experimental: tested against an in-process emulator, not yet against a real bucket. The module is versioned and tagged separately as `storage/gcs/vA.B.C`, after the root `v0.7.0` tag it requires. See the [uploads guide](docs/guides/uploads.md#google-cloud-storage-experimental).

- **Admin bulk delete.** `admin.Options.BulkDelete` lets a staff account delete the checked rows of one changelist page after a confirmation dialog. The delete is one all-or-nothing transaction that cascades like a single-row delete, an invalid selection (empty, over a page, a wrong `count`, a repeated or non-canonical key) is rejected whole, and each committed delete logs one `admin.EventBulkDelete` (`tango.admin.bulk_delete`) event with `model`, `selected_count` (the rows selected, not the database rows a cascade deleted) and `username`. It is off by default, needs JavaScript and never spans more than a page. See [admin registration](docs/guides/admin-registration.md#bulk-delete).

- **Grouped filters.** `Query.Filter` is an optional boolean tree ANDed with `Where` and `Any`, built with `db.Cond`, `db.And`, `db.Or` and `db.Not` (the `Expr` and `ExprOp` types). A `Query` without a `Filter` produces exactly the SQL it did before. A filter holds at most `MaxFilterNodes` (100) nodes and `MaxFilterDepth` (8) levels.

- **`IN`, `IS NULL` and `IS NOT NULL`.** `OpIn` with `db.In(field, slice)` (a nil or empty list matches nothing on every dialect; at most `MaxInValues`, 1,000, values per list and `MaxQueryArgs`, 10,000, bind values per query; a zero `time.Time` is rejected), and `OpIsNull`/`OpIsNotNull` with `db.IsNull`/`db.IsNotNull`, which take no value. All three work in `Where`, `Any` and `Filter`. A foreign key left at zero is stored as `NULL`, so `OwnerID = 0` still never matches (unchanged); use `IsNull` for unset keys.

- **`Store.First` and `Store.Exists`.** `First` reads one row (primary-key order unless `OrderBy` is set, `ErrNotFound` naming the model when none, the destination untouched on any error); `Exists` reports whether any row matches. They validate and build SQL exactly as `List` and `Count` do.

- **Typed query errors.** `ErrInvalidQuery`, `ErrQueryLimit`, `*QueryError` and `*QueryLimitError`. Every malformed query is refused before any SQL runs. The existing `Where`/`Any` validation errors keep their text and now also match `ErrInvalidQuery`.

- **Locale resolvers.** `i18n.Resolver` (a locale source that also names the request headers it depends on), the helpers `FromQuery`, `FromCookie` and `FromHost`, `Chain` (the host's order, then `Accept-Language`), `FuncResolver` for a plain function, and `MiddlewareResolver` to install one. Each helper returns only a locale with a registered catalog and none sets a cookie. `Middleware` and `DefaultLocaleResolver` are unchanged.

- **`i18n/i18ntest.Isolate`.** Test support: `i18ntest.Isolate(t)` gives a test an empty i18n state (catalogs, the `OnMissing` hook and its once-state, the observed keys) and restores the previous state in `t.Cleanup`. A test that uses it must not be parallel.

- **`i18n.Keys` and `i18n.Validate`.** `T` records each (key, fallback) pair the first time it runs with a resolved locale (nothing is recorded, and nothing allocated, when no locale is set). `Keys()` lists them; `Validate()` checks every catalog against them and returns a `Report` with `Problems` (`ProblemMismatch`, `ProblemEmpty`, `ProblemConflictingFallback` when a key is seen with two fallbacks, `ProblemRegistryFull`) and the advisory, sorted `Unobserved` catalog keys. It covers only what has run in this process, and the registry holds at most 4,096 keys, so fallbacks must be stable literals.

- **`i18n.OnMissing`.** A development hook that reports a missing translation (an absent key, an empty value or a value whose format verbs do not match the fallback's) with the resolved locale and key, at most once per pair. It is `nil` by default, runs outside the package's locks, and `OnMissing(nil)` clears it.

- **The admin's remaining English is translatable.** `<html lang>` follows the selected catalog on every admin page and on the Markdown preview document (`en` when none is selected). The Markdown and JSON widgets' tab labels, buttons, character count, `aria-label`s, iframe title, script messages (`Nothing to format.`, `Preview failed.` and the rest, delivered as `data-msg-*` attributes only when a locale was resolved), and the JSON validation errors now use `admin.*` keys with the current English as fallback. An app without i18n renders the same output as before. A test keeps new literal text out of admin's templates.

- **Translatable accounts pages.** The register, login, password-reset and email-verification pages and their form errors (including the generic login error, which stays one message for every failure) go through `i18n.T` under `accounts.*` keys with the current English as fallback. A page declares `<html lang>` only when a catalog was selected, so an app without i18n renders exactly what it did before. The JSON API's `error` text stays English; clients branch on `code`.

- **Accounts emails in the request's language.** The verification and reset emails are rendered in the locale of the request that queued them (`accounts.email.*` keys, English fallback). The locale is captured when the email is queued, before any account lookup; the queued job keeps nothing else of the request. A translated body that lacks the `%s` link placeholder falls back to the English body, so the link is never dropped.

- **The `tango newproject` scaffold points at the i18n guide.** The generated middleware list carries a two-line comment saying how to opt in (`i18n.Middleware(nil)` and catalogs). The generated project is otherwise unchanged.

- **`examples/api-with-admin` in Spanish.** The example serves the admin in Spanish end to end: a complete `es` catalog, a small `es-MX` override, a `?lang=` → cookie → `Accept-Language` order and a language switcher, with a test that walks the pages in both locales and checks `OnMissing` and `Validate`. tanGO itself still ships no catalogs.

- **`examples/accounts-mail` in Spanish.** Registering, confirming an address and resetting a password run in Spanish, emails and links included, with a test that walks the flow and fails on any missing key.

### Changed

- **The i18n middleware sets `Vary` and `Content-Language`.** With `i18n.Middleware(nil)` every response gets `Vary: Accept-Language`, so a cache in front of the app no longer serves one language to another visitor; `MiddlewareResolver(Chain(...))` sends the tokens its resolvers need (`Cookie` for `FromCookie`). `Content-Language` names the selected catalog's locale, and only when a catalog was selected. Existing `Vary` values, including ones a downstream handler adds, are merged without repeating a token (ignoring case). A resolver passed as a plain function adds no `Vary` (use `FuncResolver` to declare one). Nothing changes for an app without the middleware.

- **A bad catalog value falls back instead of printing garbage.** `i18n.T` now ignores a catalog value that is empty or whose format verbs differ from the fallback's (positional verbs such as `%[2]s` count, so reordering arguments is still fine), tries the base language, and then shows the fallback. Before, `"Nuevo"` for `"New %s"` rendered `Nuevo%!(EXTRA string=Pet)` and an empty value rendered nothing. A literal `%` in a fallback must be `%%` once arguments are passed.

- **Upgrade note: literal `%` in i18n fallbacks.** The fallback is a format string whenever arguments are passed, so a bare `%` is read as a format verb and must be escaped. Change `i18n.T(ctx, "sale.label", "Save 10% on %s", item)` to `i18n.T(ctx, "sale.label", "Save 10%% on %s", item)`. Search the project's `i18n.T` calls and catalogs for `%` followed by a letter or space before relying on the new fallback rule.

### Fixed

- **Locale matching ignores case and the `-`/`_` separator.** `Accept-Language: es-mx`, `ES-MX` and `es_MX` now select a catalog registered as `es-MX` (before, `es-mx` skipped the regional catalog and `ES-MX` matched nothing, not even `es`). The locale the middleware stores is the catalog's own spelling, and catalogs registered under two spellings of one locale are merged.

## [0.6.0] - 2026-10-21

### Added

- **Admin operational dashboard (opt-in).** `admin.WithDashboard(admin.DashboardConfig{Status, Activity})` turns `/admin/` into a page with database and migration status and recent request and job activity; without it, or with neither source set, the landing page is unchanged. The status comes from a function you supply (build it from `tango.Status`), and the activity from any `observability.Snapshotter`. A failing or panicking source marks only its own card "unavailable" and logs the cause; the error text never reaches the page. New in `observability`: `Snapshotter` and `Snapshot` (a read side that is separate from `Recorder`), `NewWindow` (an opt-in in-memory collector: the last 60 minutes in one-minute buckets, HTTP requests by status class and latency, job runs by outcome, nothing per route or job, reset on restart, labelled "this instance only"), and `Multi` (feed several recorders at once). It is a starting point for "is this instance healthy right now", not a metrics store; keep an external monitoring system for history, alerts and several instances.

- **MySQL 8.4 support.** `mysql://user:pass@host:3306/db` in `TANGO_DB_DSN` selects the new `db.MySQL` dialect, with `github.com/go-sql-driver/mysql` as the driver. Migrations, `Store`, the admin, `tango newproject --dialect=mysql` and `testdb` (a fresh database per test; `TANGO_TEST_DSN=mysql://…`, `testdb.MySQLOnly`, `testdb.NotMySQL`) all work on it, and CI runs the suite on MySQL 8.4. Tables are InnoDB with the `utf8mb4_bin` collation; timestamps are `DATETIME(6)` in UTC; connections use `READ COMMITTED` unless the DSN sets another isolation level, and the default pool recycles a connection after five minutes. MariaDB is not supported. Differences to know: an unbounded `string` that is `unique` or `index`ed is `VARCHAR(255)` (a longer value returns a `*db.ValueTooLongError`), `LIKE` is case-sensitive, and a migration that fails part-way cannot roll back (the error names every applied step and writes no tracking row). See [the setup guide](docs/guides/sqlite-and-postgresql-setup.md#mysql). A project with a `shell/main.go` from before this release must copy the new `databaseLabel` from the [shell guide](docs/guides/shell.md) before using MySQL, or `tango shell` prints the DSN's password.

- **Admin dark mode.** Every admin page now follows the browser's light or dark preference, and signed-in staff can pick Light, Dark or System from the sidebar footer; the choice is kept in a `tango_admin_theme` cookie scoped to `/admin/`. The light theme is nearly unchanged: input, checkbox and secondary-button borders are a shade darker, and primary and danger buttons darken on hover, so they meet WCAG contrast. Colours are now semantic tokens (`bg-surface`, `text-ink`, `border-line`, the status family, and so on) generated from one palette table, with contrast tests over its pairs in both themes. Widgets that hard-code light colours stay light, so switch them to the token classes in [the admin guide](docs/guides/admin-registration.md#light-and-dark-theme); the Markdown preview stays a white canvas in both themes. There is nothing to configure.

### Changed

- **`AccessLogger` is free when its logger discards Info events.** It used to wrap the response and build the event's attributes for every request and only then let the logger drop it (3 allocations a request). It now asks the logger first and calls the next handler directly. A logger that logs Info behaves as before; the level is read on every request, so a `slog.LevelVar` still takes effect at once.

- **Dependencies.** `go.mod` now requires chi 5.5.0 (was 5.3.2), `golang.org/x/crypto` 0.58.0, `x/sys` 0.49.0, `x/term` 0.47.0 and `modernc.org/sqlite` 1.60.1, and adds `github.com/go-sql-driver/mysql` 1.10.1 for the MySQL dialect. A project that depends on tanGO is raised to at least these versions the next time it updates; run `go mod tidy`.

### Documentation

- **Choosing `MaxOpen`.** The configuration guide now explains how the size of the database pool shapes tail latency, with measured figures, and suggests starting near the database's CPU count.

## [0.5.0] - 2026-10-17

### Added

- **OpenAPI documents.** `openapi.New(openapi.Options{...})` in `InstalledApps` serves an OpenAPI 3.1 document of every included route at `/openapi.json` (opt-in: nothing is served otherwise). `openapi.Dev` is the same app served only when `TANGO_OPENAPI=1`, so a deployed process exposes nothing unless it sets the variable. Each route is listed with its method, path, path parameters, name and a tag from its prefix. `tango.Doc(tango.RouteDoc{...})` adds a summary, a request body, query parameters, responses and a bearer requirement, with schemas reflected from Go types (`encoding/json` tags, nested and recursive types, `varchar=n` as `maxLength`); a type can name its schema with `SchemaName()`. `tango check` fails and names a route whose documented types cannot be described. The `accounts` JSON endpoints document themselves; the admin's pages and the cookie-flow pages are hidden from the document. `RouteRegistry.Described` and `tango.DescribedRoute` expose the route table to tools. `tango newproject` now leaves a comment in `project/project.go` saying where to add it. See [OpenAPI documentation](docs/guides/openapi.md).
- **`tango openapi [-o file]`** prints or writes the document (the new `-tango-openapi` app-side flag, handled by `DispatchFlags`; `DumpOpenAPI`, `OpenAPIProvider` and `ErrNoOpenAPI`). The output is the same bytes on every run, and a failed run leaves an existing file untouched.
- **Swagger UI.** `openapi.Options{UI: swaggerui.New()}` adds a browsable page at `/docs/` from Swagger UI 5.17.14 embedded in the binary (Apache-2.0; no network request). It is the separate package `openapi/swaggerui` and adds about 1.7 MB to a binary that imports it.

### Changed

- **Database connections are reused under load.** `database/sql` keeps only 2 idle connections, so a server handling more than 2 requests at once closed and reopened a database connection on almost every request (measured: about 10,900 PostgreSQL sessions opened in one 15-second run of single-pet reads). `ServeContext` now raises the idle limit to 32 unless your app bounded the pool with `SetMaxOpenConns`. `tango.WithDBPool(tango.DBPool{...})` sets the limits explicitly; `tango.WithDBPool(tango.DBPool{})` restores the previous behavior. The number of open connections is unchanged (unlimited).

- **Foreign keys are not indexed unless you say so (guidance).** A `fk=` column is not indexed by itself, so filtering or joining on it scans the table (measured: `list` on a 10,000-row table ran at about 1,300 requests a second without the index and about 3,200 with it). Write `tango:"fk=Category,index"` on foreign keys you filter or join on. Indexing foreign keys by default is planned for a later minor release; this entry is the notice.

### Fixed

- **The admin no longer comes up silently empty.** The admin builds its pages when it is installed, so a model registered by an app listed after `admin.New` never appeared in it. `tango check` (and `-check`) now fails and names those models, the `tango newproject` scaffold says to add apps above `admin.New`, and `tango newapp` repeats it when the project installs the admin. Move `admin.New` after your apps.

## [0.4.0] - 2026-10-10

### Added

- **JSON fields.** `tango:"json"` on a `string` field declares it holds JSON text (`model.FieldMeta.JSON`). `Store.Create` and `Store.Update` refuse text that is not valid JSON with a `*db.InvalidJSONError` that matches `db.ErrInvalidJSON` and never contains the submitted text; the empty string is unset, `null` is valid, and the stored text is exactly what was given. It is ordinary `TEXT` on SQLite and PostgreSQL, so adding the tag to an existing field generates no migration and does not scan existing rows; reads are not checked. `json` cannot be combined with `varchar=n`, `text`, `pk`, `fk`, `unique` or `index`.

- **JSON fields in the admin.** A `tango:"json"` field gets `admin.JSON()` by default (Edit and Formatted tabs) with no `Options.Widgets` entry; an explicit entry still wins, and read-only and changelist rendering are unchanged. A save the store refuses for invalid JSON, including through a non-JSON widget such as `admin.Textarea()`, re-renders with a 422 and a translatable field error (`admin.error.invalid_json`, "Not valid JSON.") beside the field, keeping the text as typed. See [admin registration](docs/guides/admin-registration.md#json-fields).

- **Admin refinement.** `admin.JSON()` edits a string field as JSON (syntax checked on save, the submitted text stored exactly, a browser-side Formatted tab). `admin.Markdown(...)` edits Markdown in a monospace textarea with a character count and, when you pass `admin.WithMarkdownPreview`, a sandboxed Preview tab from your own renderer: tanGO ships no parser or sanitizer, and you decide how HTML is sanitized. `Options.Filters` adds boolean and foreign-key filters to the changelist (they combine with search and ordering; an over-large foreign-key filter still applies a primary key given in the URL). `Options.Display` with `admin.DisplayFunc` and `admin.Display` renders computed changelist cells, such as a file's size and an authorized download link, without admin knowing about storage; `admin.ByteSize` and `admin.ShortHash` help. `admin.FieldError` lets a widget report an error beside its own field. Forms now render `HelpText` and mark invalid fields with `aria-invalid` and `aria-describedby`; the changelist gets a labelled search box and filters, a caption and column scopes. `Options.Labels` now also names a field's changelist column when set. See [admin registration](docs/guides/admin-registration.md).

- **Bounded strings.** `tango:"varchar=n"` declares a `string` field of at most `n` characters (1 to 10,485,760), and `tango:"text"` states an unbounded one explicitly; a bare `string` stays unbounded text and generates no migration. `model.FieldMeta.MaxLength` carries the limit and a malformed tag fails `Register` with `model.ErrInvalidFieldTag`. `Store.Create` and `Store.Update` refuse a longer value before any SQL with a `*db.ValueTooLongError` (`db.ErrValueTooLong`), counting runes the way PostgreSQL counts characters; SQLite does not enforce the length and raw SQL is not checked. `tango makemigrations` writes a `VARCHAR(n)` column (`Column.Length`, additive, with no `CHECK`), generates the widening changes (`varchar(n)` to `text` or a larger `varchar`) and the narrowing ones (`text` to `varchar(n)` or a smaller `varchar`), and a narrowing checks the existing data in Go first, failing with the number of rows and one offending key instead of truncating anything. A migration of narrowings is reversible; a widening makes its migration irreversible. The admin renders `maxlength` and shows a translatable per-field message (`admin.error.too_long`) for a refused save, and `admin.FieldContext` gains `MaxLength`. Built-in models are not retagged. See [models and tags](docs/guides/models-and-tags.md#bounded-strings) and [changing a field's type](docs/guides/migrations.md#changing-a-fields-type).

- **Accounts for a single-page app.** `accounts.WithJSON` mounts six bearer-only JSON endpoints under `/accounts/api/` (register, login, password reset request and confirm, verify, resend verification) for a separate client, sharing the HTML flow's rules, limiters and outbox. The host supplies the token side through `accounts.JSONAuth` (`Issue`, `Authenticate`) and `AuthGrant`, so `accounts` imports no token package; JSON mode never reads or sets a cookie and has no logout. `JSONConfig` also takes the emailed link templates `VerifyURL` and `ResetURL` (`{token}` once; prefer a fragment), an `OnRegister` hook that runs inside the account's transaction with a `Registration` (a `FieldError` or `*db.ValueTooLongError` answers `422`), and `ResolveIdentifier` so login can take a username. Requests are strict (`415`, `413`, `400 invalid_body`), errors are `{"error", "code", "fields"?}`, and every response is `no-store`. New `db.Store.InTx` runs a callback in one transaction (commit, rollback on error, rollback and re-panic on panic; nested calls join). See the [accounts guide](docs/guides/accounts.md#json-mode-for-a-single-page-app), the new [`examples/spa-accounts`](examples/spa-accounts).

- **Accounts answers invalid JSON as a field error.** In the JSON accounts API, a `*db.InvalidJSONError` from a registration hook's `tx.Create` (alone or joined with `errors.Join`) answers `422 invalid_field`, keyed by the Go field name with the message `must be valid JSON`, instead of a generic `500`; the document is never echoed. See the [accounts guide](docs/guides/accounts.md#json-mode-for-a-single-page-app).

- **File uploads and storage.** The new `storage` package is an explicit object store for uploaded files, used from ordinary Views: `Put` streams a file in, always sniffs its content type, enforces a required size cap and an optional allowed-types list, and returns a generated opaque key with the size and SHA-256; `Stat`, `Open` (a byte range) and `Delete` complete the `Store`. There is no `FileField`, no file model, no listing and no signed URLs: the host keeps the key and metadata in its own model and authorizes every access. `storage.Upload` reads one multipart file with bounded memory, and `storage.Serve` delivers an authorized object with ranges, conditional requests, attachment by default and `nosniff`. Backends: `storage/local` (atomic, `os.Root`-contained, for development and one host), `storage/s3` (Amazon S3, Cloudflare R2 and other S3-compatible providers, in its own Go module so no cloud SDK reaches your `go.mod`), and `storagetest` with an in-memory `Store` and the conformance suite every `Store` passes. See the [uploads guide](docs/guides/uploads.md), the new [`examples/uploads`](examples/uploads). Native Google Cloud Storage is a later release.

- **Caching.** The new `cache` package is a small, explicit cache for recomputable reads: a bytes-only `cache.Store` (`Get`, `Set` with a TTL of up to 30 days, `Delete`) where a miss is not an error, one portable key rule, `cache.Prefix` for namespaces and bulk invalidation by version, typed JSON helpers (`GetJSON`, `SetJSON`, `ErrCorrupt`), and the fail-open `FetchJSON` read-through that reports cache failures to an `OnError` hook and never fails the request because the cache is down. `cache/local` is a bounded in-process store (entry limit, optional byte budget, least-recently-used eviction); `cache/redis` (Redis and Valkey) and `cache/memcache` are their own Go modules, so no client library reaches your `go.mod`. `cachetest.Run` is the conformance suite every backend passes. There is no response, fragment or ORM caching, no automatic invalidation, and nothing logs. See the [caching guide](docs/guides/cache.md), the new [`examples/cache`](examples/cache).

### Changed

- An admin changelist `?page=` beyond the last page now shows the last page, so the rows and the pager always describe the same page (before, it showed an empty list under a pager that named the last page).

- The admin foreign key select now starts with a "— None —" choice (translation key `admin.fk.none`), and an unset foreign key shows an em dash in the changelist instead of `0`. Saving "None" stores the same unset value (NULL) as before.

- `POST /admin/logout/` now requires the session's CSRF token when the request carries a session cookie, so a cross-site form cannot sign an admin out. A missing or wrong token gets 403 and leaves the session in place. A request without a session cookie still redirects to the login page.

- The admin sidebar footer no longer says "Signed in over Basic Auth" (admin has used session logins since 0.3). It now shows "Signed in as <username>" with a **Log out** button that posts to `/admin/logout/` with the session's CSRF token. The translation key `admin.layout.signed_in` is replaced by `admin.layout.signed_in_as` and `admin.layout.logout`.

- `/accounts/login/` now always spends one password comparison, even for an unknown or inactive account, so its timing no longer says whether an account exists. Nothing else about the HTML flow changes.

## [0.3.1] - 2026-10-09

### Fixed

- `db.Query` with an `Offset` and no `Limit` failed on SQLite with a SQL syntax error (SQLite refuses `OFFSET` without `LIMIT`). `List` now skips the rows and returns the rest on both dialects. It also made `tango shell`'s `List(model, map[string]any{"offset": n})` fail the same way.

## [0.3.0] - 2026-10-09

### Added

- **`tango shell`**: a Go prompt on your project's models and database, with nothing served. It is a Yaegi interpreter (pinned at v0.16.1) run by the project's own `shell/main.go` through the new `shell` package, so the server never links it. Helpers `Models`, `Describe`, `Get`, `List`, `Count`, `Create`, `Update` and `Delete` work on any registered model addressed as `app.Model`, with plain-map queries and rows; `-c EXPR` and piped input make it scriptable; `--readonly` refuses writes; `Options.Helpers` adds your own functions as `project.Name`. At a terminal it has line editing, per-project history under your cache directory (`TANGO_SHELL_HISTORY=off` disables it), and Ctrl-C that clears the line, or ends a running evaluation with status 130. It says what Go the interpreter cannot run (`min`, `max`, `clear`, some generics, ranging over a function or an integer) and keeps the session through errors and panics. It runs your code with your project's credentials; it is not a sandbox. See the [shell guide](docs/guides/shell.md). Adds `github.com/traefik/yaegi` to the root module; only a binary that imports `shell` links it.
- `admin.WithTrustedProxies` and `accounts.WithTrustedProxies`: behind a reverse proxy, the failed-attempt limiters count the client address your proxy saw (the rightmost `X-Forwarded-For` entry outside the networks you name) instead of the proxy's own, so users no longer share one bucket. Opt-in: without it nothing is read from `X-Forwarded-For` and behaviour is unchanged, and only requests from the named networks may supply a forwarded address. The limiter also no longer keeps an entry for an address that has no recent failure. See [behind a reverse proxy](docs/guides/running-more-than-one-instance.md#behind-a-reverse-proxy).
- [Running more than one instance](docs/guides/running-more-than-one-instance.md): what is shared across instances (sessions, accounts, tokens), what is per process (the login limiter, `ratelimit`, `realtime` rooms, the `accounts` mail outbox and cooldown) and the workarounds. Shared state across instances is not built yet; the guide lists the four conditions that would change that. No API changes.
- A [`tango tui` guide](docs/guides/tui.md), with screens checked against the code by a test, and the promise about the dashboard in [versioning and compatibility](docs/compatibility.md): the command, its terminal requirement, confirmation before database changes and delegation to the supported operations are covered; layout, wording and key bindings are not.

### Changed

- `tango newproject` writes two more directories. `project/project.go` holds `func Config(store *db.Store) tango.Config`: the installed apps, middleware and ordinary configuration that `main.go` used to build inline, so the server and the shell register the same apps from one list. `main.go` opens the database, builds the store and calls `project.Config(store)`. `shell/main.go` is the program `tango shell` runs. `tango newapp` now says to install a new app in `project/project.go` when that file exists. Existing projects keep working as servers; to get a shell they follow the [documented upgrade](docs/guides/shell.md#adding-the-shell-to-an-existing-project), a diff tested against the scaffold as it was before.
- The [tutorial](docs/tutorial/01-bootstrap-routing-json.md) and the `examples/board` project list their apps in `project/project.go`; the board's token service and live feed are built inside `project.Config`, which stops the process with their error message when they cannot start.
- `tango admin create` and `tango admin resetpassword` use `TANGO_ADMIN_PASSWORD` when it is set and non-empty, with no prompt. It was documented but never read. The value is never printed; the command names the variable instead.
- `tango migrate` says what it did: `applied 2 migrations: admin/0001_auto_…, blog/0002_auto_…`, or `no pending migrations`, instead of always printing `migrations applied`. A project gets the new wording when it is built against this version; the rollback line is unchanged.
- `tango newproject` ends with the real first-run order (`tango makemigrations`, `tango migrate`, `tango admin create <username>`), and the generated project prints `admin: http://localhost:8000/admin/` after `listening on` (not with `--no-admin`). Existing projects are unchanged.
- `tango tui`:
  - the greyed-out "Shell" item is gone;
  - "Apply pending migrations" and "Roll back the latest migration" grey out with a reason when status shows they cannot run (nothing to apply, nothing to roll back, or project status incomplete);
  - the confirmation prompts say what they will do.

### Security

- `ratelimit.RemoteIPKey(trustedProxies...)` could be made to give a client the key it chose. It took the leftmost `X-Forwarded-For` entry, which the client writes when the proxy appends to the header (nginx's default), and it did not check that the value was an IP address, so a client behind a trusted proxy could rotate its key to evade a limit or flood the limiter with new keys. It also fell back to `X-Real-IP`. It now reads `X-Forwarded-For` only from a trusted peer, parses every entry as an IP address, walks the list from the right skipping trusted proxies, and takes the first other address, which is the one your nearest trusted proxy saw. `X-Real-IP` is ignored, and a valid address is returned in canonical form. Unusable data falls back to the peer's address. The failed-login limiters of `admin` and `accounts` (`admin.WithTrustedProxies`, `accounts.WithTrustedProxies`) use the same resolver. This changes behaviour under the compatibility promise's security exception.
  - *Upgrade:* nothing changes without trusted proxies. With them, check that your proxy adds the address it sees to `X-Forwarded-For` (appending and replacing both work; passing the header through untouched does not). If you relied on `X-Real-IP`, make the proxy put the client address in `X-Forwarded-For`. Keys for IPv6 clients are now lower-case and compressed, and IPv4-mapped IPv6 addresses are keyed as IPv4, so a limit that was counted under the old spelling restarts once.

### Fixed

- `tango admin create` and `resetpassword` no longer show the password as you type it on a terminal. Piped input is read as before. This adds `golang.org/x/term` to the root module.
- Ctrl-C leaves `tango tui` even while a confirmation is showing; it used to be ignored until you answered.
- Projects created by `tango newproject` now shut down gracefully: the generated `main.go` calls `tango.ServeContext` under `signal.NotifyContext` for Ctrl-C and `SIGTERM`, so in-flight requests finish and registered `Lifecycle` components stop. It called `tango.Serve`, which never reacts to a signal. Existing applications are unchanged; swap in `ServeContext` as the [application lifecycle guide](docs/guides/application-lifecycle.md) shows.
- `tango tui` no longer ends the session when an apply or rollback fails. It shows `Last action failed: …` with the exit code and the command's last error line, refreshes the status, and returns to the menu; if the refresh also fails, both errors show.
- Stopping the server started from `tango tui` with Ctrl-C or `SIGTERM` is a clean stop: tango waits for the server, prints `server stopped` and exits 0. It used to die with the signal. A server that fails, or exits with no signal, keeps its exit code.
- `tango tui` explains a status failure (run `tango check`; an older `main.go` may need `tango.DispatchFlags`) before the raw error, which is kept.

## [0.2.0] - 2026-10-08

### Changed

- Projects created by `tango newproject` opt in to everything new in this release:
  - `LoadConfigFromEnv(tango.WithPortFromEnv())`, which replaces the hardcoded `:8000` and honours `TANGO_ADDR` and `PORT`;
  - `RequestID`, `Recoverer` and `AccessLogger`;
  - a global `MaxBodySize(1 << 20)`;
  - `MiddlewareScopeAll`.

  Existing applications keep their behaviour unless they opt in.
- `accounts` models gain `Account.EmailVerifiedAt` and a new `AccountToken` model, for password reset and email verification. Every app that installs `accounts` must run `tango makemigrations` and apply the result with `-migrate`, whether or not it enables mail: the change only adds a column and a table, so it needs no `--rename` or `--allow-drop`. Existing accounts read as unverified; nothing is gated on it unless an app uses `accounts.RequireVerified`.
- The `route` attribute is now the route's registered pattern in every log and metric for a request, trailing slash included (`/items/{id}/`), under both middleware scopes. The `tango.http.access`, `tango.http.panic` and `tango.http.request_id_generation_failed` logs used to drop a trailing slash (`/items/{id}`), while `ctx.Logger()`, `tango.http.view_error` and the HTTP metrics did not, so the same request reported two routes. Dashboards or alerts that match these three events on a trimmed `route` need the registered spelling. The attribute key is unchanged.

### Added

- A `mail` package for outgoing email: `mail.Sender`, `Message` with in-memory attachments (sent as `multipart/mixed`, 10 MiB of raw attachments by default), and three senders. `NewSMTPSender`/`SMTPSenderFromEnv` (`TANGO_SMTP_URL`) always encrypt: `smtp://` requires STARTTLS, `smtps://` is TLS from the start, and `smtp+insecure://` is plaintext to a loopback host only, with an explicit port. Errors never contain credentials, recipients or messages. `WriterSender` is for development, and `mail/mailtest` is for tests. See the mail guide.
- `accounts.WithMail` turns on password reset (`/accounts/password-reset/`) and email verification (`/accounts/verify/`), and `accounts.RequireVerified` guards a View on a verified email. Reset never reveals whether an address has an account, links are single-use, hashed, tied to the address they were sent to and built on a configured `BaseURL`, and GET never uses a link. Emails go through a bounded in-memory outbox, which logs `tango.accounts.mail_failed` and `tango.accounts.mail_dropped`. Without `WithMail`, `accounts` behaves as before.
- `Config.NotFound` and `Config.MethodNotAllowed` Views replace the router's `404` and `405` responses (tanGO sets `Allow` for a `405`). The `Allow` header lists every method routed at that path, including a non-standard one the app registered. Under `MiddlewareScopeAll` they run inside global middleware and are observed; under `MiddlewareScopeRoutes` they run outside it.
- `Config.MiddlewareScope`: with `tango.MiddlewareScopeAll`, global middleware wraps the whole router, so Unmatched requests (the router's `404` and `405`) are logged, counted, recovered and body-limited, reported with route `"(unmatched)"`. Global middleware then runs before routing, so it can't read route parameters or rewrite which route answers. The default stays `MiddlewareScopeRoutes`, today's behaviour, and may become `MiddlewareScopeAll` only after a minor release of notice; set the scope explicitly to keep yours.
- `tango.LoadConfigFromEnv(tango.WithPortFromEnv())` falls back to the `PORT` variable hosting platforms set: the address is `TANGO_ADDR`, else `":"+PORT`, else `:8000`. Without the option, `LoadConfigFromEnv` is unchanged.
- `tango.MaxBodySize(n)` middleware caps request bodies: an oversized body gets `413` with `{"error":"request body too large"}`. When several limits apply, the most restrictive wins.

### Security

- `ServeContext` (and `Serve`) now drop a client that takes more than 10 seconds to send a request's headers, so a slow-header (Slowloris-style) client can't hold connections open indefinitely. This changes default behaviour under the compatibility promise's security exception. `tango.WithReadHeaderTimeout(d)` sets another bound, and `WithReadHeaderTimeout(0)` restores the old, unbounded behaviour.

### Fixed

- `tango newapp` now prints how to install the new app: the import path read from `go.mod` and the `InstalledApps` entry to add to `main.go`. A new app used to be created silently and answer 404 until wired in.
- The compatibility page promised a JSON body for every `403`, `405` and `429` from `/accounts/*`. It now promises only the JSON `accounts` sends, for a rejected CSRF token (`403`) and rate limiting (`429`, with `Retry-After`). Closed registration's `403` is an HTML page, and the router's `405` has no body. A test pins that contract.

## [0.1.0] - 2026-10-08

### Changed

- **Breaking:** the database is chosen by `TANGO_DB_DSN`'s scheme alone, and `TANGO_DB_DIALECT` is retired: setting it is now an error. `tango.LoadDBDSNFromEnv` and `tango.LoadDBDialectFromEnv` are replaced by `tango.LoadDBConfigFromEnv`, which returns a `db.DSN` carrying the dialect, driver name and connection string together.
  - *Upgrade:* put the scheme in the DSN (`TANGO_DB_DSN=postgres://…`, or `sqlite://app.db`; unset still means `sqlite://app.db`), drop `TANGO_DB_DIALECT`, and replace the two loader calls with `dsn, err := tango.LoadDBConfigFromEnv()` followed by `sql.Open(dsn.Driver, dsn.Source)` and `dsn.Dialect`. Projects generated by `tango newproject` from this release on already do this.
- **Breaking:** `tango makemigrations` refuses to write a migration that drops a table or column unless each drop is authorised with `--allow-drop app.Model` or `--allow-drop app.Model.Field`, and refuses model changes no migration can express (a narrowing type change, a change of primary key or of a foreign key's target). A refused run writes nothing and prints the commands to choose between.
  - *Upgrade:* if a run is refused, declare a rename with `--rename` or authorise the drop with `--allow-drop`, as the error message shows.
- **Breaking:** `migration.Diff` and `migration.DiffModels` return an error alongside the migrations. These are part of the CLI-internal migration surface, which applications don't normally call.
  - *Upgrade:* handle the second return value.
- SQLite writers wait up to five seconds for a held lock instead of failing at once with `database is locked`.
- **Breaking:** `realtime/websocket.View` gained a variadic `...ViewOption` parameter. Calls compile unchanged, but code that stores `View` in a variable of its old function type no longer compiles.
  - *Upgrade:* add `...websocket.ViewOption` to that variable's function type, or call `View` directly.

### Added

- `db.ParseDSN`, which parses a scheme-qualified DSN into a `db.DSN`.
- Renaming a field or a model with `tango makemigrations --rename`, which keeps the column or table and its rows.
- Widening type changes (`integer` to `real` or `text`, `real` to `text`, `boolean` to `integer` or `text`) through the new `AlterColumnType` step.
- The public `testdb` package: an app's own tests get a fresh database for the run's Test dialect, chosen by `TANGO_TEST_DSN`.
- `examples/board`, the tutorial's app, tested end to end on SQLite and PostgreSQL.
- `realtime/websocket.View` takes options: `WithOriginPatterns` and `WithInsecureSkipVerify` configure the upgrade's origin check.

### Fixed

- Dropping a column on SQLite keeps everything else about the table: rows, indexes, unique constraints, foreign keys in both directions, defaults, `NOT NULL` and the primary key.
- `NULL` reads as the zero value, and an unset foreign key is written as `NULL`.
- Cookies are marked `Secure` behind a TLS-terminating proxy that sets `X-Forwarded-Proto`.
- Application sessions work on PostgreSQL.
- Times read back in UTC on every dialect.
- Generated migrations order their steps, and migrations across apps, by foreign key, so they apply on PostgreSQL.
- Migration files generated by v0.0.1 and v0.0.2 apply and roll back on PostgreSQL even when a table references one whose name sorts after it: the runner now creates referenced tables first and drops referencing tables first within a migration.
- Cascade delete handles circular foreign key references.
- Every SQL identifier tanGO generates is quoted, so a model named after a reserved word (`User`, `Order`) works on both dialects.
- Creating a row with an explicit ID on PostgreSQL advances the ID sequence.
- `tango newproject` keeps its standard-library imports in one sorted group.

## [0.0.2] - 2026-09-23

The `v0.0.2` tag on GitHub was later moved to a commit adding `realtime/websocket.View` options; the Go module proxy, and so every `go get`, serves the original commit (`4fd6667`), which this section and its comparison link describe. Those options are listed under 0.1.0.

### Added

- The `observability` package, with a `Recorder` interface for metrics and stable event and metric names.
- Structured HTTP logging: the `RequestID`, `Recoverer` and `AccessLogger` middleware, and HTTP duration metrics.
- Background jobs: registration, scheduling and structured failure reporting.
- `ServeContext`, with lifecycle-aware graceful shutdown, and `Lifecycle` registration on `Registry`.
- The `ratelimit` package: a token-bucket `Limiter`, `KeyFunc`, `RemoteIPKey` and `Middleware`.
- `realtime` Hub operations report to the shared `Recorder`.

### Changed

- `Serve` delegates to `ServeContext`.

### Fixed

- Every `Lifecycle.Stop` call shares one stop-phase budget.
- `RemoteIPKey` handles nil trusted CIDRs.
- `ratelimit.Limiter.Take` rejects costs a bucket can never hold.
- `Limiter` cleans up idle buckets without overflowing.

## [0.0.1] - 2026-09-21

### Added

- The first public release: the `tango` package (apps, models, routing with reverse lookup, Views, middleware, checks), `db.Store` on SQLite and PostgreSQL, schema migrations generated by `tango makemigrations`, and the `tango` CLI (`newproject`, `newapp`, `run`, `check`, `migrate`, `tui`, `admin`).
- The `admin` app: a default theme, session-cookie login with CSRF protection and rate-limited attempts, staff and superuser tiers, foreign key selects, and best-effort widgets and branding.
- Many-to-one relationships, cascade delete, and bounded `Where`/`Any`/`Count` query filtering.
- Reusable apps that ship their own migrations and static assets.
- The `auth` package for application sessions, the `accounts` app for registration, login and logout, and `auth/jwt` for HS256 bearer tokens.
- The `i18n` package.
- The `realtime` package, with single-owner rooms and generation-safe timers, and its `realtime/websocket` adapter.

[Unreleased]: https://github.com/angvp/tango/compare/v0.16.0...HEAD
[0.16.0]: https://github.com/angvp/tango/compare/v0.15.0...v0.16.0
[0.15.0]: https://github.com/angvp/tango/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/angvp/tango/compare/v0.13.1...v0.14.0
[0.13.1]: https://github.com/angvp/tango/compare/v0.13.0...v0.13.1
[0.13.0]: https://github.com/angvp/tango/compare/v0.12.2...v0.13.0
[0.12.2]: https://github.com/angvp/tango/compare/v0.12.1...v0.12.2
[0.12.1]: https://github.com/angvp/tango/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/angvp/tango/compare/v0.11.1...v0.12.0
[0.11.1]: https://github.com/angvp/tango/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/angvp/tango/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/angvp/tango/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/angvp/tango/compare/v0.8.1...v0.9.0
[0.8.1]: https://github.com/angvp/tango/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/angvp/tango/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/angvp/tango/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/angvp/tango/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/angvp/tango/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/angvp/tango/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/angvp/tango/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/angvp/tango/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/angvp/tango/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/angvp/tango/compare/4fd666747631ada5854daa820c43fb03f80851f3...v0.1.0
[0.0.2]: https://github.com/angvp/tango/compare/v0.0.1...4fd666747631ada5854daa820c43fb03f80851f3
[0.0.1]: https://github.com/angvp/tango/releases/tag/v0.0.1
