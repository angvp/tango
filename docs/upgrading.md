# Upgrading

This page lists what a host application changes when it upgrades from v0.15.x to v0.16.0, from v0.14.x to v0.15.0, from v0.13.x to v0.14.0, from v0.12.x to v0.13.x, from v0.11.x to v0.12.0, from v0.10.x to v0.11.0, from v0.9.x to v0.10.0, from v0.8.x to v0.9.0, and, after those, from v0.7.0 to v0.8.0. Each section names a change, what it affects and what to do about it. The full list of changes is in each version's section of the [changelog](../CHANGELOG.md).

## v0.15.x to v0.16.0

There is no model change, so there is nothing to migrate.

### `taskadmin.New` replaces `taskadmin.Register`

The Tasks page of the admin is now an app. If you call `taskadmin.Register(registry, store)`, remove the call, and the app you wrapped it in if you wrote one, and add `taskadmin.New(store)` to `InstalledApps`: before `admin.New`, and after the apps that declare kinds. The page and its address do not change.

### The admin's search finds the text as it was typed

`%` and `_` are no longer wildcards in the admin's search, and on PostgreSQL and MySQL it now ignores case. There is nothing to change in your code; tell your staff if they search with wildcards.

### One client can create 10 accounts an hour

`accounts` now limits the accounts created from one address. If your application is behind a proxy, check that it knows [who the client is](guides/running-more-than-one-instance.md#behind-a-reverse-proxy): without that, all your visitors share the 10. Raise the limit with `accounts.WithRegistrationLimit` if many people register from one network, such as a school.

### `WithHSTS` sends its header behind a proxy

If you use `tango.WithHSTS` and a proxy ends TLS, your site starts to send `Strict-Transport-Security`, and browsers remember it for the whole `maxAge`. Check that every page works over HTTPS first. If you wrote a middleware of your own for this, you can remove it.

### Limits count simultaneous attempts, and IPv6 by network

More than five logins from one address in the same instant can get a `429`, even with the right password. `ratelimit.RemoteIPKey` returns a network such as `2001:db8::/64` for an IPv6 client: change any code that stores that key or reads it as an address.

## v0.14.x to v0.15.0

There is no model change, so there is nothing to migrate.

### `path`, `query` and `check` tags on a typed input now act

`tango.JSONPath` and `tango.JSONView` used to ignore these tags, and every field came from the body. Search your input structs for `path:"`, `query:"` and `check:"`. A struct without them is unchanged.

- **A field with only a `query` tag** is now read from the query, and a body that sends it no longer sets it. If the body should set it, remove the tag. This change gives no error, so look for it.
- **A field with a `path` or `query` tag and a `json` name** makes the program panic when the route is declared. Keep one of the two.
- **A tag deeper in the input**, such as a query struct used as one of the body's fields, panics too. Give the body a copy of that struct without the tags.
- **A `check` tag** is read as tanGO's [rules](guides/context-and-binding.md#checks). One it does not know panics.

`tango check` declares the routes, so it finds every panic before you deploy. See [typed path and query values](guides/context-and-binding.md#typed-path-and-query-values).

### `Store.Upsert` does not see an `AFTER` trigger's changes

On PostgreSQL and SQLite the creation time and `db.UpsertAdd` totals now come from the upsert's own statement. If a trigger of yours changes those columns after the write, read the row again. MySQL is unchanged.

### Update the CLI before you use data migrations

`tango makemigrations --data` writes a step that a CLI older than v0.15.0 refuses by name. Update it on every machine that runs `tango makemigrations`.

## v0.13.x to v0.14.0

### A `GET` route answers `HEAD`

A `HEAD` to a path with a `GET` route used to get a `405`, or your `MethodNotAllowed` View. It now runs the `GET` View, with its middleware, and answers the same status and headers with no body.

- **Check every View registered for both `GET` and `POST`.** One written as "if the method is `GET`, show the form; otherwise, save" now receives `HEAD` in its saving branch, and `csrf.Protect` passes a `HEAD` without a token. Branch on `POST` instead. A View registered for `GET` alone needs no change.
- **`HEAD` routes registered only to make `HEAD` work** can go. One left in place still wins over the `GET` route.
- **Metrics and logs** count those requests under the `GET` route's pattern, with the method `HEAD`, and a rate limit on the route counts them too.
- **`Allow`** on a `405` names `HEAD` wherever it names `GET`, which a test that compares the header sees.

See [HEAD requests](guides/routing-and-reverse-lookup.md#head-requests), which also shows how to refuse `HEAD` on one path.

### The admin's change history is opt-in

Without `admin.WithHistory()` nothing changes. With it, run `tango makemigrations` and `tango migrate` before you deploy: until the table exists, no change made from the admin can be saved. See [change history](guides/admin-registration.md#change-history).

## v0.12.x to v0.13.x

### Nothing to migrate unless you opt in

`tasks`, `accounts.WithTasks`, and `ViewContext`, `WithPing` and `WithMaxConnections` in `realtime/websocket` are all opt-in. Installing `tasks.New` adds a model, so it needs a migration.

### The admin accepts one spelling of a row's key

Since v0.12.1, `/admin/products/007/` is a 404 instead of row 7, and a filter spelled that way is ignored. The admin never writes such a link, so only a URL or bookmark typed by hand is affected.

## v0.11.x to v0.12.0

### Nothing to migrate unless you opt in

Every addition in v0.12.0 is opt-in, so a host that changes nothing runs as before: `tango.Error` and the one Error body, `tango.Assets`, `tango.URLFunc`, `tango.Paginate`, `db.UpsertAdd`, `Store.Upsert`, `Store.CreateMany`, `model.Decimal`, `tango.Compress()`, `tangotest`, listable sessions, `accounts.WithPasswordCost`, `csrf.WithOriginCheck`, `accounts.WithOriginCheck`, `admin.WithOriginCheck`, `csrf.WithMasterKey`, `Config.Environment`, `Config.SecretKey` and `AppCheck.Level`. The three sections below name what changes behavior for a host that does opt in, or that renders the admin.

### Setting a `SecretKey` replaces the unsigned pre-session cookies

With no `Config.SecretKey` (`TANGO_SECRET_KEY`), the cookies behind the `accounts` and `admin` login, register and password-reset forms are unsigned random values, as before. With one, they are signed, and an unsigned cookie already in a browser is replaced on that user's next page load. A user who had a login form open across the first deploy with a key sees one refused post and reloads the form. There is no key rotation in this release: changing the key invalidates the cookies the same way, once. Use at least 32 bytes of text: `tango check` with `TANGO_ENV=production` fails on a shorter key and warns about a missing one. `auth/jwt`'s `Service.Secret` is unchanged and unrelated.

### `model.Decimal` needs the library and the CLI together

A project that adds a `model.Decimal` field generates migration steps ending in `Decimal` (`CreateTableDecimal`, `AddColumnDecimal`, `AlterColumnTypeDecimal`). An older `tango` CLI cannot write them, and an older library refuses them by name, so upgrade both together before running `tango makemigrations`. A project with no `Decimal` field is not affected.

### The admin pager follows `tango.Paginate`

The changelist's numbered page window is now the first and last page and two pages either side of the current one, with an ellipsis for each gap. A host that styles or tests the admin's pager markup sees the new window shape; the previous and next links and the page clamp are unchanged in behavior.

### The admin's policy allows a nonce

`admin.ContentSecurityPolicy()` now adds `tango.NonceSource()` to `script-src` and `style-src`. A host that composes it into the admin tier sends a nonce on every admin response, and nothing the admin or a host widget served before is newly blocked. An inline `style` attribute or event handler in a widget is still blocked: a nonce never allows those. A host that compares the admin's header with a fixed string in a test must allow for the nonce value.

### HTMX requests to the admin get HTMX headers

A request carrying `HX-Request: true` to a page behind the admin's sign-in, without a session, now gets `401` with an `HX-Redirect` header instead of a `302` to the login page. A non-staff account, and an Admin page POST without a valid token, still get `403` and now also `HX-Refresh: true`. Requests without the header are answered as before. Only a client that sends `HX-Request` itself and reads the redirect is affected.

## v0.10.x to v0.11.0

### Nothing to migrate

Every v0.11.0 addition is opt-in: `admin.Lookup`, `admin.File`, `admin.RegisterPage`, `storage.ReadForm`, `Registry.SetStorage`, `lifecycletest.Start`, and `model.Index` and `model.Unique`. A registration with no composite options generates what it did before, and no migration file you already have changes.

### `model.Registry.Register` takes options

`Register` is now `Register(value any, opts ...model.RegisterOption) error`. A call such as `registry.Models().Register(Post{})` compiles unchanged. Code that uses the method as a value of type `func(any) error`, or declares an interface with the old signature that `*model.Registry` must satisfy, no longer compiles: wrap it, `func(v any) error { return models.Register(v) }`, or add the variadic parameter to the interface.

### Composite indexes need the new library and CLI together

`tango makemigrations` writes the steps `CreateCompositeIndex`, `DropCompositeIndex` and `RenameCompositeIndex` only when a model declares `model.Index` or `model.Unique`. A reader older than v0.11.0 refuses those files by name ("unknown migration step kind"), so upgrade the library before you declare one. The CLI passes `tango-composite-index-v1` when it asks the app for its models, and an app that declares a composite index refuses to dump without it. See [composite indexes](guides/models-and-tags.md#composite-indexes-and-unique-tuples).

### `tango check` reports a page registered after the admin

A page registered with `admin.RegisterPage` after the admin was installed is now a failure of `tango check`, as a model registered late already was. Register pages from your registration function, before the admin is installed.

## v0.9.x to v0.10.0

### The exact-schema tag options are opt-in

`int4`, `naive`, `notnull`, `default=`, `unique=name` and `index=name` change nothing for a model that does not use them, and no migration is generated for existing models. See [exact schema](guides/models-and-tags.md#exact-schema).

### Upgrade the library and the CLI together

A v0.9.0 library ignores the new tag options without a warning, so a model that uses them generates a migration that silently lacks them. `tango makemigrations` warns when your `go.mod` requires tango below v0.10.0. In the other direction, a v0.9.0 `tango` CLI run against an app that uses the options now fails with an error naming the field, and a migration file that uses them needs v0.10.0 or later to be read.

## v0.8.x to v0.9.0

### Duplicate migration numbers are refused

A migration registry that contains two migrations with the same number in one app, or the same `(App, Name)` twice, is now refused. Before this change such a registry applied, with the order of the two migrations decided by name. Two branches that each added a migration with the same number and merged cleanly now fail until one of them is renumbered.

What to do:

1. Run `tango check`. It prints `check failed:` followed by `tango migration: conflicting migration names:` and one line per conflict, each naming the app and the migrations involved.
2. Rename one migration in each conflict to the next free number in its app, and set its `Name` to match the filename. Renumber only a migration that no database has applied: applied state is keyed on `(App, Name)`, so a renamed applied migration runs again.
3. Run `tango makemigrations` to regenerate `migrations/migrations.go`, then `tango check` until it passes, then `tango migrate`.

`tango makemigrations` and `tango tui` report the same conflicts, and `tango makemigrations` will not generate a new migration on top of a conflicting registry. There is no flag or environment variable to skip the check. See [migration numbers and conflicts](guides/migrations.md#migration-numbers-and-conflicts) for the full rule.

`-tango-dump-models` also refuses a conflicting registry, whichever other flag is given, and prints no models until the conflict is resolved.

`RollbackLast` (`tango migrate down`) is not subject to this check, so a registry with a conflict can still be rolled back. It now refuses an ambiguous tie or a target registered twice, before any `Down` runs, where it used to guess.

### A zero time is stored as NULL, and zero times are not query values

Two changes affect code that writes or queries a `time.Time` field.

**Writes.** A zero `time.Time` is now stored as `NULL` on SQLite and PostgreSQL, as it was on MySQL. Earlier versions wrote year 0001 on those two databases. Rows written before the change keep year 0001 and still read as the zero `time.Time`; nothing rewrites them. A unique constraint on a time column no longer collides on several unset values. A time column declared `NOT NULL` now receives `NULL` for a zero value, which the database rejects, so such a column must allow `NULL`. tanGO ships no `NOT NULL` time column.

**Queries.** A zero `time.Time` is no longer a query value. `=`, `!=`, the range operators and each `IN` element with a zero time return `ErrInvalidQuery` before any SQL runs. To find unset rows, use `db.IsNull` or `db.IsNotNull`:

```go
// before: matched year 0001 on SQLite and PostgreSQL, NULL on MySQL
db.Query{Where: []db.Condition{{Field: "EmailVerifiedAt", Op: db.OpEq, Value: time.Time{}}}}

// after
db.Query{Where: []db.Condition{{Field: "EmailVerifiedAt", Op: db.OpIsNull}}}
```

**Raw SQL.** `Store.Query` and `Store.QueryRow` apply the same rule to their arguments: a zero `time.Time` or zero `model.Date` argument returns `ErrInvalidQuery` before any SQL runs. Bind `nil` where the query means `NULL`.

Ordering by an unset time sorts first in ascending order on SQLite and MySQL and last on PostgreSQL. Use the database's own `NULL` ordering in an application that relied on the earlier year-0001 order.

**Optional cleanup.** The migrations guide has SQL that converts historic year-0001 rows to `NULL` on SQLite and PostgreSQL. It is optional. tanGO does not generate or run it, and historic rows read as the zero time whether or not you run it.

The new `model.Date` type is described in the [models guide](guides/models-and-tags.md#supported-field-kinds).

## v0.7.0 to v0.8.0

### admin.Widget takes the request context

`Render` and `Parse` now receive the request's `context.Context` as their first argument, so a widget can translate its own text with `i18n.T(ctx, key, fallback)`. Change each method of a host widget like this:

```go
// before
func (w myWidget) Render(f admin.FieldContext) template.HTML
func (w myWidget) Parse(f admin.FieldContext, form admin.FieldValues, dest reflect.Value) error

// after
func (w myWidget) Render(ctx context.Context, f admin.FieldContext) template.HTML
func (w myWidget) Parse(ctx context.Context, f admin.FieldContext, form admin.FieldValues, dest reflect.Value) error
```

Use `_ context.Context` for the parameter when the widget has no text to translate, and import `context`. Direct calls to `Render` or `Parse` in host code and tests need the context argument as well. A type assertion to an interface with the old method shape still compiles and then reports false at run time, so search for those too.

`admin.Widget` is best-effort, so this is a change in a minor release rather than a compatibility break. `admin.PreviewWidget` and its `Preview` method are unchanged. The [host-widget migration section](compatibility.md#migrating-host-widgets) lists the other rules a host widget follows.

### Host CSS uses the token utilities

The admin no longer loads Tailwind from a CDN. Its stylesheet is precompiled and served from a content-hashed URL. Host widgets and templates should style with the admin's token utilities only: `text-`, `bg-`, `border-` and `ring-` with the admin's token names, including their opacity steps such as `text-ink/60`. Other Tailwind classes are not part of the admin's contract, because the stylesheet contains them only for the admin's own templates. A widget that needs other styling ships its own stylesheet from a content-hashed URL.

The [host-widget migration section](compatibility.md#migrating-host-widgets) gives the colour rules that apply to host widgets.

### storage.Serve sends a sandbox policy

Every GET and HEAD response for a stored object now carries `Content-Security-Policy: sandbox; default-src 'none'`. A browser that shows the object inline runs it in an opaque origin, with no script and no subresources. The most visible change is an inline PDF. To keep the previous response on one route, set `SkipSandboxPolicy: true` in the `storage.ServeOptions` that route passes to `Serve`. Error responses from `Serve` carry no policy.

See [delivering a file](guides/uploads.md#delivering-a-file) in the uploads guide.

### Admin error pages are HTML

Access denied, an expired form, a missing row, a throttled sign-in, a server failure and an unsupported method now answer with an HTML page in the admin's layout. The admin does not inspect the `Accept` header, so every caller receives the HTML page, including a caller that asks for JSON. The status codes do not change. A 405 response adds an `Allow` header that lists the methods the route handles.

Callers that read the JSON error body of these routes must read the HTML page instead. Two responses stay JSON: the Markdown preview route, and the 400 responses for an invalid density or theme value. When the app installs `tango.RequestID`, a server failure shows a short request reference on the page.

### The strict Content-Security-Policy is opt-in

The admin sends no `Content-Security-Policy` header by default. `tango.SecurityHeaders` is opt-in middleware, and installed with no options it applies `tango.StrictCSP()`. To run the admin under the policy its pages satisfy, install the middleware with the admin's policy:

```go
admin.New(store, admin.WithMiddleware(tango.SecurityHeaders(tango.WithContentSecurityPolicy(admin.ContentSecurityPolicy()))))
```

Widget markup must then carry no inline `style` attribute, no inline event handler and no inline `<script>`. The [content security policy guide](guides/content-security-policy.md#the-admin) describes the policy, and the [host-widget migration section](compatibility.md#migrating-host-widgets) lists the widget rules.

### Renamed and removed admin message keys

Some `admin.*` message keys are renamed, replaced or removed. The [catalog impact](../CHANGELOG.md#catalog-impact) table in the changelog lists each key with what changed. Read the table before updating a host catalog.
