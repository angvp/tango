# Guide: admin registration

tanGO's admin is a server-rendered HTML app: list, create, edit, and delete pages for any model you register with it, behind a real session-cookie login.

## Registering a model

Admin registration is separate from model registration, and typically lives right next to it in the same app:

```go
if err := registry.Models().Register(Post{}); err != nil {
	return err
}
if err := registry.Admin().Register(Post{}, admin.Options{
	ListDisplay: []string{"Title", "CreatedAt"},
	Search:      []string{"Title"},
	Ordering:    []string{"CreatedAt"},
}); err != nil {
	return err
}
```

`admin.Options` fields all reference **Go field names**, not column names, and are validated against the model's actual fields at registration time — a typo fails `Register` immediately with a clear error, never a silent no-op:

- **`ListDisplay`** — columns shown on the list page.
- **`Search`** — string fields a free-text search box filters against. Registration rejects non-string fields; search uses SQL `LIKE`, so `%` and `_` in the query retain wildcard meaning and case matching follows the database dialect.
- **`Display`** — computed changelist cells, keyed by a `ListDisplay` name. See [Computed changelist cells](#computed-changelist-cells-with-display).
- **`Ordering`** — the Default ordering: the order the list page's rows are shown in when the operator has not chosen a Column sort. Prefix a field with `-` for descending, e.g. `"-CreatedAt"`. The primary key comes last, as a tiebreak, so pages are stable. See [Column sort](#column-sort).
- **`Sortable`** — `ListDisplay` columns whose header the operator can click to sort the changelist. See [Column sort](#column-sort).
- **`Filters`** — boolean and foreign key fields shown as filter selects above the list. A boolean offers Any, Yes and No. A foreign key offers Any plus the related rows, labelled as the related model's `Label` and ordered by primary key, as in the foreign key select. A foreign key whose related model has more than 100 rows offers no choices and says why, but still filters by a primary key given in the URL. Registration rejects any other kind of field. See [Changelist filters](#changelist-filters).
- **`SingularName` and `PluralName`** — the noun for one row and for several rows in messages and confirmations, such as "Delete this book". Unset, the humanized Go name of the model is used.

## Adding the admin app

The admin is its own `tango.App`, constructed with just a `*db.Store` — there's no static credential to pass in, since accounts live in the database:

```go
admin.New(store)
```

Add it to `Config.InstalledApps` **after** every app that registers models with `registry.Admin()` — the admin app reads what's already been registered with `registry.Admin()` when its own `Register` runs, so order matters (per [`InstalledApps`'s ordering guarantee](configuration.md)).

Registering `admin.New` also registers two ordinary models of its own, `AdminUser` and `AdminSession` — they go through `tango makemigrations` like any other model, so running it after adding admin generates the migration that creates their tables. Neither is registered with the admin's own CRUD registry, so neither ever appears in the admin UI itself. With `admin.WithHistory()` it registers a third, `AdminChangeRecord`, for the [change history](#change-history).

## Creating an admin account

There's no signup form and no scaffold-generated password: an admin account is created with the `tango admin` CLI, which hashes the password with bcrypt before it ever touches the database — no other code path writes a working password:

```sh
tango admin create <username>
```

It prompts for the password on stdin without showing what you type, so it never appears in shell history or a process listing. For CI and containers, set `TANGO_ADMIN_PASSWORD` and the command uses it without prompting; an empty value counts as unset, and the variable wins over piped stdin. The command prints `using the password from TANGO_ADMIN_PASSWORD` (never the value) so a stale export does not go unnoticed. The environment is visible to process-inspection tools on the host, so prefer your platform's secret mechanism for anything long-lived. The scaffold loads `.env`, which may carry the variable: keep `.env` out of version control (the scaffold's `.gitignore` already lists it). The account it creates has both `IsStaff` and `IsSuperuser` set to true — see [Staff and superuser access](#staff-and-superuser-access) below. Two more commands manage an account afterward, both invalidating its existing sessions:

- `tango admin resetpassword <username>` — rotate the password.
- `tango admin deactivate <username>` — disable the account without deleting its row (keeping audit history).

Four more commands change an existing account's `IsStaff`/`IsSuperuser` flags, without touching its password or `Active` state:

- `tango admin grant-staff <username>` / `tango admin revoke-staff <username>`
- `tango admin grant-superuser <username>` / `tango admin revoke-superuser <username>`

### How this actually runs

`tango admin create/resetpassword/deactivate/grant-staff/revoke-staff/grant-superuser/revoke-superuser` are the `tango` CLI's own convenience commands — under the hood, each just runs your project's own binary with an app-side flag:

- `-tango-admin-create=<username>` (optionally followed by `-tango-admin-no-staff` and/or `-tango-admin-no-superuser`)
- `-tango-admin-resetpassword=<username>`
- `-tango-admin-deactivate=<username>`
- `-tango-admin-grant-staff=<username>` / `-tango-admin-revoke-staff=<username>`
- `-tango-admin-grant-superuser=<username>` / `-tango-admin-revoke-superuser=<username>`

`create` and `resetpassword` prompt for the new password on stdin exactly as above; the rest need no password. These flags are handled by `admin.HandleCLI(ctx, store, os.Args[1:], stdin, stdout, stderr)`, which a generated `main.go` calls **before** `flag.Parse()`/`tango.DispatchFlags` — `tango newproject`'s scaffold wires this up for you, so you'd only add it yourself in a hand-rolled `main.go` that isn't built from the scaffold:

On a terminal, the password is read without echo. A pipe or file is read as one line, as before. Setting `TANGO_ADMIN_PASSWORD` to a non-empty value skips the prompt.

```go
if handled, err := admin.HandleCLI(context.Background(), store, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled || err != nil {
	return err
}
```

`HandleCLI` deliberately doesn't use the `flag` package: it and `tango.DispatchFlags` both run against the same `os.Args[1:]`, and `flag.Parse()` errors out on any flag it doesn't itself define — it can't tolerate seeing the other dispatcher's flags. A manual scan lets each dispatcher recognize only its own flags and ignore the rest, which is also why `HandleCLI` must run first: it's checked before anything calls `flag.Parse()` at all. You can invoke the flag directly instead of going through `tango admin create` — useful if you're running your binary directly rather than through the `tango` CLI:

```sh
echo "your-new-password" | ./yourapp -tango-admin-create=alice -tango-admin-no-staff -tango-admin-no-superuser
```

## Authentication

Admin routes require a valid session, established by logging in at `/admin/login/` — a real form, not a browser-native Basic Auth prompt. An unauthenticated request to any admin route redirects there with a `next` parameter, landing you back where you started after a successful login. `POST /admin/logout/` ends the session and, like every other admin POST, needs the session's CSRF token (a missing or wrong one gets 403 and the session stays); the sidebar footer shows the signed-in username and a **Log out** button that posts to it. Sessions have a fixed lifetime from creation (no idle timeout, no "remember me"); every form (including login) carries a CSRF token tied to the session, and repeated failed login attempts from the same source are rate-limited. See [limitations](../limitations.md) for the exact security boundary this implies.

## Staff and superuser access

Once a session is valid, one more check runs before a request reaches any admin route: `AdminUser.IsStaff`. An authenticated, active account with `IsStaff=false` gets `403 Forbidden` — distinct from the unauthenticated case above, which redirects to `/admin/login/` instead. A 403 rather than a redirect is deliberate: the account is genuinely logged in, and signing in again changes nothing, so a login redirect there would be actively misleading.

`IsStaff` is the only flag with real effect. `AdminUser` also has `IsSuperuser`, but it is currently ignored: it has no distinct behavior, and it does not bypass `IsStaff` — a non-staff account with `IsSuperuser=true` still gets `403 Forbidden`, exactly like any other non-staff account. It exists purely as forward-compatible groundwork for a future, finer-grained permission bypass, so that a later milestone doesn't force every existing tanGO project through a second migration to add one boolean column.

Both flags default to `true`, for both new accounts and existing ones:

- `tango admin create <username>` with no flags produces `IsStaff=true, IsSuperuser=true` — the same "immediately usable full admin account" behavior `create` has always had. Pass `--no-staff` and/or `--no-superuser` to opt out at creation time (`-tango-admin-no-staff`/`-tango-admin-no-superuser` at the app-side flag layer).
- Upgrading an existing project to a tanGO version with these fields backfills every pre-existing `AdminUser` row to `IsStaff=true, IsSuperuser=true` — every account that could log in and use admin before the upgrade still can, unchanged.

There is no per-model, named, or object-level permission — `IsStaff`/`IsSuperuser` are the only tiers, and there's no `Group`/`Role` model or admin-UI-driven account management; every change to these flags goes through the CLI verbs above. App-level "require a named permission" is out of scope for tanGO entirely: an application wanting role or permission checks on its own routes wraps its own view the same way [`auth.RequireLogin`](application-auth.md#protecting-routes) does, against its own User model — tanGO owns no app-level User model to hang a generic primitive on.

## Routes

Once registered, a model at `/admin/<table>/` gets:

- `GET /admin/<table>/` — list, with pagination, search, filters and the Default ordering from `Options.Ordering`, plus a Column sort from `?o=` on the `Options.Sortable` columns. See [Column sort](#column-sort).
- `GET`/`POST /admin/<table>/new/` — create.
- `GET`/`POST /admin/<table>/{pk}/` — edit.
- `GET`/`POST /admin/<table>/{pk}/delete/` — delete confirmation.

Every one of these requires an authenticated session; an unauthenticated request redirects to `/admin/login/` instead of the old `401`. `GET /admin/` (and `/admin`, without the trailing slash) redirects to the first registered model, sorted alphabetically by name, unless the app sets `admin.WithDashboard` (see the [admin dashboard guide](admin-dashboard.md)). With nothing registered yet, it renders a minimal empty state instead of 404ing.

All of it runs against the same table your migrations created — there's no separate admin-specific schema (aside from `AdminUser`/`AdminSession` themselves, which are ordinary migrated tables too).

## Navigation and multiple models

Every model registered with the admin appears in a sidebar, sorted alphabetically, with the current model highlighted — you don't wire this up yourself; `admin.New` builds it once from `registry.Admin().Registrations()` and threads it through every page. Registering a second model is exactly the same call shown above, from a different app if you like:

```go
if err := registry.Models().Register(Author{}); err != nil {
	return err
}
if err := registry.Admin().Register(Author{}, admin.Options{
	ListDisplay: []string{"Name", "Email"},
}); err != nil {
	return err
}
```

Both `Post` and `Author` now show up in the sidebar, and `/admin/` redirects to `/admin/author/` (alphabetically first).

## Foreign key quick-create

For a field tagged as a foreign key, the admin renders a `<select>` populated from the related model. If that related model is also registered with the admin, tanGO shows an "Add new author" link, with a `+` before it, next to the select. Clicking it opens the related model's create page, then returns to the original form after save with the newly-created object already selected.

The select starts with a "No author selected" choice, because a foreign key at its zero value is unset (stored as NULL). The choice is the English text of `admin.fk.none_selected` ("No %s selected", filled with the related model's singular display name), so a host catalog can word it. A row whose foreign key is unset shows the choice selected on edit, and an em dash in the changelist rather than `0`. A `notnull` foreign key differs: while no row is chosen the empty choice reads "Choose author" (`admin.fk.choose`, "Choose %s"), and once a listed row is selected the select has no empty choice. The choice stays if the row's key is not in the list, so the browser never picks another row by itself. [The search widget](#foreign-keys-chosen-by-search) offers no **Remove** button for such a field.

### Empty `notnull` fields

A foreign key, `time.Time` or `model.Date` field tagged `notnull` has no value the database accepts when left empty, because an empty one is stored as NULL. The admin refuses the save with "This field is required." (`admin.error.required`) beside the field and writes nothing. This includes a field listed in `ReadOnly`, which is empty on create, so do not make such a field read-only unless every row it edits was created elsewhere. An empty string, `false` and `0` are saved as they are. The form shows no required marker.

For example, if `Book.AuthorID` is tagged `tango:"fk=Author"` and both `Book` and `Author` are admin-registered, the `Book` form gets an "Add new author" link beside the `Author` select. This is intentionally create-only: there is no edit link for the selected related object, no delete/remove action, no many-to-many editing, and no inline formset support. The select lists every row of the related model; for a large one, [search it instead](#foreign-keys-chosen-by-search).

This is a full-page navigation, not a popup. Any unsaved changes in the parent form are lost when you click `+`; save the parent object first if you need to preserve those values. That trade-off is deliberate so the feature stays small and predictable.

## Foreign keys chosen by search

The select above lists every row of the related model, which stops working once that table has thousands of rows. `admin.Lookup` replaces it, for one field at a time, with a search the staff user types into. Nothing changes for a foreign key that does not opt in.

```go
// authors: the model that is searched
registry.Admin().Register(Author{}, admin.Options{
	Label:  "Name",
	Search: []string{"Name", "Email"},
})

// posts: the model with the foreign key
registry.Admin().Register(Post{}, admin.Options{
	Filters: []string{"AuthorID"},
	Widgets: map[string]admin.Widget{"AuthorID": admin.Lookup(admin.LookupOptions{})},
})
```

- **What is searched.** `LookupOptions.Search` names string fields of the *related* model. Left empty, the related model's own `Options.Search` is used, and `Label` supplies the text of each result. `Register` fails at startup, with an error that matches `admin.ErrInvalidLookup` and names the model and field, when the field is not a foreign key, its related model is not registered with the admin, or there is no search field, or one that is not a string field of the related model. A related model that is not registered with the admin cannot be searched, so the staff user never sees more than its own changelist shows.
- **The control.** With JavaScript it is an editable combobox: it opens with the first rows, narrows as you type, and is driven with Up and Down, Enter to choose, Escape to close and Tab to leave without changing the value. The submitted key is held apart from the text, so emptying the text clears only the search. A field that is not `notnull` has a **Remove** button; a `notnull` field has none. A failed search shows a message beside the field and leaves the value, and the save, alone. Without JavaScript the field is a plain text input holding the related primary key, with the row's label shown beside it, and the database still checks the key as it does for the select.
- **The search route.** Each lookup field adds one staff-only route, `GET /admin/<model>/_lookup/<Field>/?q=…`, answered with JSON of at most ten `{value, text}` pairs and whether more exist. It carries `Cache-Control: no-store`, runs one query on the related model with a limit, and returns only the primary key and the label, never another column. The page size and the route are the framework's, not the host's. The route, the page size and the JSON shape are presentation details, not a stable interface.
- **Matching.** A search is "contains": `LIKE '%text%'` on each search field, joined with OR, plus an exact match on the primary key when the key is an integer and the text is a whole number. Rows come in the related model's `Ordering`, then primary key. `%` and `_` in the text are wildcards, as in the changelist search, and nothing is lower-cased. Case follows the database: SQLite ignores ASCII case, PostgreSQL does not, and MySQL follows the column collation, which for the tables tanGO creates is `utf8mb4_bin` and so is case-sensitive. See [`LIKE` and case](persistence-crud-and-raw-sql.md#grouped-filters-in-and-null).
- **No pagination.** When more than ten rows match, the list ends with "More results. Type to narrow." and the staff user types more. There is no "load more" and no total.
- **The current row.** The form reads the one row the field points at, by primary key, and never lists the related model, so a form costs one read however large the table is. That holds on create, on edit, and on the form shown again after a refused save. A key that names no row keeps the typed value and the usual "no longer exists" message. A foreign key left unset shows an empty control. A field in `Options.ReadOnly` shows `label (key)`, or the key when the related model has no `Label`.
- **In the changelist filter.** A foreign key with `admin.Lookup` that is also in `Options.Filters` uses the same combobox in the filter, so it is not limited to 100 related rows. It still submits `filter_<column>=<key>` by GET; a key in the URL is read once and applied when the row exists, and is ignored when it is malformed or names no row. A foreign key filter without `admin.Lookup` keeps its select and its cap.
- **Texts.** The control's messages are the keys `admin.lookup.remove`, `admin.lookup.results` (with `{count}`), `admin.lookup.none`, `admin.lookup.more`, `admin.lookup.error`, `admin.lookup.chosen` (with `{label}`), `admin.lookup.cleared` and `admin.lookup.current`, so a host catalog can word them. The script is the shared [widget script](#the-shared-widget-script) and runs under the admin's Content-Security-Policy.

Canonical example: `examples/api-with-admin/apps/posts/app.go`, with `lookup_test.go` showing that the post pages cost the same number of statements for 5 authors and for 3,000.

## List page display

List and form field labels are humanized for display — `CreatedAt` renders as "Created At", `UserID` as "User ID" — without you naming anything twice; the underlying field name (used for sorting, search, and form submission) is untouched. The list page also reports a true total row count and a paginator with page-number links, using a truncated-range presentation once there are many pages (`1 2 … 7 8 9 10 … 19 20`).

### Computed changelist cells with `Display`

`Display` lets the host compute what a changelist cell shows from the whole row, for values a plain column cannot express: a file's size in human units, a shortened digest, or a link the host has already authorized. It is set per column name:

```go
admin.Options{
	ListDisplay: []string{"Name", "Size", "Download"},
	Display: map[string]admin.DisplayFunc{
		"Size":     func(_ context.Context, row any) admin.Display {
			doc := row.(*Document)
			return admin.Display{Text: admin.ByteSize(doc.Size)}
		},
		"Download": func(_ context.Context, row any) admin.Display {
			doc := row.(*Document)
			return admin.Display{Text: "Download", Href: "/documents/" + strconv.FormatInt(doc.ID, 10) + "/download/"}
		},
	},
	Labels: map[string]string{"Download": "File"},
}
```

- A `Display` key is a registered field (its value is replaced) or a **synthetic column**: a name in `ListDisplay` that is not a model field. A synthetic column must have a `Labels` entry for its header. Registration rejects a `Display` key that is not in `ListDisplay`, a nil function, a synthetic column without a `Labels` entry, and a synthetic name in any other option (`Search`, `Ordering`, `Sortable`, form options).
- The function receives a pointer to the model row, so it can read any field. An empty `Display` yields an empty cell.
- `Text` is always HTML-escaped. `Href` is a link only when it is a relative URL (`/path`, `path`, `?q=1`, `#frag`) or an absolute `http`/`https` URL with a host. Scheme-relative `//host`, backslashes, whitespace or control characters, userinfo and every other scheme (`javascript:`, `data:`, ...) are refused, and the cell falls back to plain escaped text. A link is rendered with `rel="noopener noreferrer"`. If `Text` is empty the link shows its URL.
- A panic in the function is a bug in the host. Admin does not recover it: behind `tango.Recoverer()` (or your own recovery middleware) it becomes a 500, otherwise it propagates like any other panic.
- `admin.ByteSize(int64)` formats a byte count with binary units (`1.5 MiB`), and `admin.ShortHash(string)` keeps the first twelve characters of a digest.

Admin never reads storage, builds URLs or exposes keys on its own. For files, the host's `Display` supplies the link, and that link must point at a route the host authorizes; the uploads example links to its owner-only download View (see [`examples/uploads`](../../examples/uploads/README.md)).

## Changelist filters

`Filters` names boolean and foreign key fields. Each one becomes a labelled `<select>` beside the search box, submitted with the search as a plain GET form, so it works without JavaScript:

```go
if err := registry.Admin().Register(Post{}, admin.Options{
	ListDisplay: []string{"Title", "AuthorID", "Published"},
	Ordering:    []string{"-CreatedAt"},
	Filters:     []string{"AuthorID", "Published"},
}); err != nil {
	return err
}
```

- A boolean filter applies `yes` or `no`; `any` (or no parameter) applies nothing.
- A foreign key filter applies one related primary key. Its choices come from one query on the related model, in primary key order, capped at 100. For a larger related model, declare the field with [`admin.Lookup`](#foreign-keys-chosen-by-search) and the filter searches instead of listing. The cap limits what is listed, not what can be filtered. Above it the filter shows "too many values to list" and offers no select, but a value in the URL (a bookmark, say) is looked up as that one related row and applied when it exists, with its label shown and kept when the form is resubmitted. A value that is malformed or names no row is ignored. The extra lookup happens only when a value is supplied.
- Filters combine with search and ordering using AND. The row count, the pagination and the pagination links all use the filtered set, and each link carries the search and the applied filters, encoded.
- Unknown field names, malformed values and foreign key IDs that the related model does not have are ignored. Only applied filters appear in the page state.

Each filter is a query parameter named `filter_` followed by the column name: `filter_published=yes`, `filter_author_id=3`. Treat these names as presentation details that may change between releases, not as a stable interface.

## Column sort

`Sortable` lets the operator sort the changelist by clicking a column header. Each name must also be in `ListDisplay`:

```go
if err := registry.Admin().Register(Post{}, admin.Options{
	ListDisplay: []string{"Title", "AuthorID", "CreatedAt"},
	Ordering:    []string{"CreatedAt"},
	Sortable:    []string{"Title", "CreatedAt"},
}); err != nil {
	return err
}
```

- A click on a sortable header sorts ascending, `?o=Title`. A click on the header of the active sort reverses it, `?o=-Title` for descending. The active header carries `aria-sort="ascending"` or `aria-sort="descending"`.
- The full order is the Column sort, then `Ordering` without the sorted field, then the primary key. Rows with equal values keep a stable order across pages.
- A field whose `Display` rewrites its cell sorts by its stored value, not by the text the cell shows.
- One column at a time. A sort is not remembered between visits. It is kept while searching, filtering, opening the trash view and paging; choosing a new sort returns to page 1.
- An unknown or malformed `o` value is ignored, and the page keeps its Default ordering.
- Sorting needs no JavaScript. String order follows the database's collation; see [limitations](../limitations.md#non-goals).
- Registration rejects a name that is not a model field, a name not in `ListDisplay`, a duplicate, a synthetic `Display` column, a foreign key (it would sort by the key, not the label shown), a JSON field, and any kind other than string, integer or floating-point number, boolean, `time.Time` or `model.Decimal`.

## Bulk delete

`BulkDelete: true` lets a staff account delete several rows of one model at once. It is off by default and set per model:

```go
if err := registry.Admin().Register(Comment{}, admin.Options{
	ListDisplay: []string{"PostID", "Author", "CreatedAt"},
	BulkDelete:  true,
}); err != nil {
	return err
}
```

The changelist gains a checkbox on each row, a select-all box and a **Delete selected** button. Pressing it opens a dialog that lists the checked rows (by the first `ListDisplay` value, or by the primary key when that is blank) and warns that rows referencing them are deleted too. Confirming sends one POST to `/admin/<model>/delete-selected/`; the changelist then shows how many rows were deleted and keeps the search, page and filters it had.

- **Who:** any staff account, with the same session and CSRF checks as every admin form. `IsSuperuser` has no effect.
- **One page at most:** the checked rows of the page in view, never more than one page. There is no "select everything that matches" and no selection across pages.
- **All or nothing:** the rows are deleted in one transaction. Inside it, every selected row is read again before anything is deleted; if any of them has no row then, the whole action is rejected with a 400, the transaction is rolled back, nothing is deleted and no event is logged. Rows that reference a deleted row are deleted with it, as in a single-row delete, and the dialog does not count them. Once deletion starts, a selected row that is already gone when its turn comes is accepted: another selected row's cascade removed it, or another transaction removed it after the re-read. Rows are removed in ascending key order and every selected row must be absent at the end, so the result does not depend on the order the keys were submitted in.
- **The server validates the selection again.** A request with no keys, more keys than a page, a `count` that differs from the keys sent, a repeated key, or a key that does not parse as the field's own type is rejected as a whole with a 400. Nothing is deleted and no event is logged. A numeric primary key must be canonical: the decimal digits of the value as the field would print it, with no sign other than `-` on a signed field, no leading zeros and no whitespace (`01`, `+5` and `-0` are refused), within the field's own width, and an unsigned key may not exceed the `int64` maximum. A string primary key is submitted and compared verbatim (an empty string is refused, and `"a "` does not match the row `"a"` whatever the database collation).
- **Needs JavaScript:** the controls are hidden, and the confirmation dialog is a script, so a browser without JavaScript sees the changelist as before.
- **The trail:** each committed bulk delete logs one `admin.EventBulkDelete` (`tango.admin.bulk_delete`) event with the model, `selected_count` and the account's username. `selected_count` is the number of rows the accepted action selected, not the number of database rows physically deleted: rows removed by a cascade are not added, and a selected row that was already gone when its turn came, such as one removed after the transaction's re-read, is still counted. It never logs keys or values. With the [change history](#change-history) on, each deleted row is recorded there too.

The `BulkDelete` option and the guarantees above are covered by the [compatibility promise](../compatibility.md#the-covered-api). The markup, the route path and the form field names are presentation details that may change between releases.

## Change history

The admin can keep a history of the changes made from it: who created, edited, deleted or restored a row, when, and which fields changed. It is off by default; turn it on for every registered model with one option:

```go
admin.New(store, admin.WithHistory())
```

This adds a model, `AdminChangeRecord`, so run `tango makemigrations` and `tango migrate` before you deploy it. **Until its table exists, no change can be saved**, because a change and its record are stored together or not at all.

There are two places to read it, both open to any staff account, newest change first and 25 to a page:

- **History**, a button on each row's edit page, at `/admin/<model>/<key>/history/`. It still answers after the row is deleted.
- **Change history**, an entry in the navigation, at `/admin/_history/`. It lists every change and filters by model and by account, and is the way to a row that is gone.

### What is recorded

- **Changes made from the admin's own model pages:** create, edit, delete, delete selected and restore. A change your own code makes is not recorded, nor is one from the `tango admin` CLI, from the Tasks page or from an admin page of your own; the pages say they cover changes made from the admin.
- **A record holds** the account's ID and username, the time, the model, the row's key and label, and the names of the changed fields. It holds a value only for a field you [ask for](#keeping-values).
- **Cascades.** A row that a delete or restore takes along gets its own record, which names the row the person acted on. A row checked in a bulk delete gets one record of its own, even when another checked row would have taken it.
- **Only real changes.** The row is locked and read inside the transaction, before and after the write, and the two are compared. A save that changes nothing leaves no record, and a `tango:"updated"` field does not count. When two people edit a row at once, both saves are accepted, and the second one's record includes what it overwrote of the first's.
- **Some controls rewrite a value.** A `time.Time` field's control has no seconds, so saving a row whose time has seconds drops them. A browser sends line breaks as CRLF, so the first save of a multi-line text your code wrote with LF rewrites them. Both happen with or without the history, which lists the field because its stored value did change.
- **Records outlive what they name.** They refer to the account and the row by value, not by foreign key, so removing either one leaves its records. They also keep the names they were written with: after you rename a model, its older records are on the general page and no longer on the row's.

### Keeping values

`HistoryValues` names the fields whose values are kept: before and after on an edit, the first ones on a create, the last ones on a delete.

```go
registry.Admin().Register(Booking{}, admin.Options{
	ListDisplay:   []string{"EventID", "Quantity", "Status"},
	HistoryValues: []string{"Quantity", "Status"},
})
```

A value is stored as text, cut at 500 characters and shown as cut, and a foreign key is stored as the related row's label with its key. A field the model does not have fails at registration.

**Never list a field that holds a secret.** A value stays in the history after it is changed and after its row is deleted, and any staff account can read it.

### Personal data, and leaving a model out

The row's label is stored with every record, whether or not you keep values. It is the row's first `ListDisplay` column, so a model labelled by a name or an email leaves that text in the history, also after the row is gone. If that column has a `Display` function, the function is not run for a row that is created or that a cascade takes along: the label is then the field `Options.Label` names, else the column's stored value, else the key.

Choose another first column, or leave the model out:

```go
registry.Admin().Register(Inquiry{}, admin.Options{NoHistory: true})
```

A model with `NoHistory` leaves no records and has no history page. Another model's record can still name one of its rows as the one that took it along, by key and without the label. `NoHistory` together with `HistoryValues` fails at registration.

### Deleting old records

Records are kept until you delete them, and the admin has no button for it. `admin.PurgeHistory` deletes the ones older than an instant and reports how many. Call it from a [background Job](background-jobs.md):

<!-- snippet: purge-history -->
```go
return registry.RegisterJob(tango.Job{
	Name:     "purge-admin-history",
	Interval: time.Hour,
	Run: func(ctx context.Context) error {
		_, err := admin.PurgeHistory(ctx, store, time.Now().AddDate(-1, 0, 0))
		return err
	},
})
```

### Reading it from your own code

List the model like any other:

```go
meta, _ := registry.Models().Get("AdminChangeRecord")
var records []admin.AdminChangeRecord
err := store.List(ctx, meta, db.Query{OrderBy: []string{"-ID"}, Limit: 50}, &records)
```

The change history is experimental: a minor release may change it, its model included.

## Customizing form fields

Beyond `ListDisplay`/`Search`/`Ordering`/`Label`, `admin.Options` has four more field-name-keyed controls for the create/edit form, all validated against the model's real fields the same way:

- **`Labels`** — override a field's humanized default label, on forms and as its changelist column header. A field with no `Labels` entry keeps its default, so a registration only changes when it opts in. A synthetic `Display` column must have an entry.
- **`HelpText`** — descriptive text shown below a field on the create and edit forms. The built-in controls reference it with `aria-describedby`.
- **`ReadOnly`** — fields that render as a read-only text input (focusable and copyable, but never submitted). On edit, a read-only field keeps its existing stored value no matter what the submitted form contains for it; on create, it stays at its Go zero value. Submitted data for a read-only field is always ignored, never parsed — this is true regardless of any `Widgets` entry for that field, since read-only rendering bypasses the field's widget entirely.
- **Bounded strings** (`tango:"varchar=n"`) render `<input type="text" maxlength="n">`. Browsers count `maxlength` in UTF-16 units, so the server stays the authority: a create or edit whose value has more than `n` characters (runes) re-renders the form with `Use at most 5 characters. You entered 6.` beside the field, keeps everything else the person typed, and stores nothing. The message is the translatable key `admin.error.max_length` (arguments: the limit, the length; English fallback "Use at most %d characters. You entered %d."). Bare strings and `text` render as they always did, with no textarea; use `admin.Textarea()` for a multi-line field.
- **`FieldOrder`** — render fields in this order; fields not listed keep their default order, appended after the ordered ones.

```go
registry.Admin().Register(Post{}, admin.Options{
	Labels:     map[string]string{"Title": "Post title"},
	HelpText:   map[string]string{"Published": "Unpublished posts stay hidden from public views."},
	ReadOnly:   []string{"CreatedAt"},
	FieldOrder: []string{"Title", "Body", "Published"},
})
```

## Custom field widgets

An `admin.Widget` replaces how one field renders and parses in the create/edit form — the escape hatch for anything the built-in text/number/date-time/checkbox/foreign-key-select behaviors don't cover, without forking any admin template:

```go
type Widget interface {
	Render(ctx context.Context, f FieldContext) template.HTML
	Parse(ctx context.Context, f FieldContext, form FieldValues, dest reflect.Value) error
}
```

`ctx` is the request's context. A widget that shows its own text translates it with `i18n.T(ctx, "your.key", "English text")`, so a host catalog can word it (see [i18n](i18n.md)).

`FieldContext` carries what a widget needs — field name, label, help text, the field's error message after a failed save (`Error`), current value, maximum length (`MaxLength`, `0` when unbounded), read-only flag, whether the field is `notnull` (`Required`), and (for a foreign key field) the related model's select options plus an optional related-object create URL, and for a lookup field its search route (`LookupURL`) and the current row's label (`RelatedLabel`) — and is passed to *both* `Render` and `Parse`, so a widget can derive its own submitted form key(s) from `FieldContext.Name` identically on both sides. A simple widget reads `form.Get(f.Name)`; a widget needing more than one HTML input for its one Go field (a date/time picker split into separate controls, say) derives extra names from `f.Name` — e.g. `f.Name + "_date"` and `f.Name + "_time"` — using the same derivation in `Render` and `Parse` so the two never drift apart.

A widget reports a problem with its own field by returning `admin.FieldError{Message: ...}` from `Parse`, directly, wrapped with `%w`, or inside `errors.Join`. Admin collects every `FieldError` from every field, re-renders the form with a 422, shows each message beside its field and marks that field's built-in control `aria-invalid="true"` with `aria-describedby` pointing at the help text and error. Any other `Parse` error is shown beside its own field as a generic message, such as `Invalid value`, and the error's own text is never shown. A custom widget can read `FieldContext.Error` and `FieldContext.DescribedBy()` to do the same in its own markup.

Set a widget per field via `Options.Widgets`:

```go
registry.Admin().Register(Post{}, admin.Options{
	Widgets: map[string]admin.Widget{
		"Body": admin.Textarea(), // a multi-line text field; admin.JSON() is covered below
	},
})
```

Without an entry, a field gets the default widget for its Go type, with one exception: a field declared `tango:"json"` (see [models and tags](models-and-tags.md)) defaults to `admin.JSON()`. An explicit `Options.Widgets` entry for that field always wins, so `admin.Textarea()` there gives a plain textarea. A `ReadOnly` field stays the generic readonly input whatever its tag or widget, and the changelist is unchanged. Because a plain-text override skips the JSON widget's own check, a save refused by the store for invalid JSON still re-renders the form with `This is not valid JSON. Check that commas, quotes and brackets are in place.` (translation key `admin.error.invalid_json`) beside the field, keeps the text as typed and stores nothing.

A widget's `Render` output may include its own `<link>`/`<script>` tags for CSS/JS it needs — typically served via its owning app's own `embed.FS` route (see [reusable apps](reusable-apps.md)), the same convention any app already uses for static assets. There's no shared deduplication mechanism, so that output must be **idempotent**: safe to emit once per rendered instance of the widget, since the same widget used on multiple fields will render its tags more than once. `examples/reusable-greetings`'s `Greeting.Name` field uses a real custom widget shipped by a reusable app this way — see its `greetings/widget.go`.

A `Parse` error that is not an `admin.FieldError` is shown beside its own field as a generic message, such as `Invalid value`, and the error's own text is never shown. Return `admin.FieldError` to show your own message beside the field.

## JSON fields

`admin.JSON()` is a built-in widget for a string or text field that holds a JSON document. A field declared `tango:"json"` uses it by default, with no `Options.Widgets` entry needed. For any other string field, set it per field, like any widget:

```go
registry.Admin().Register(Profile{}, admin.Options{
	Widgets: map[string]admin.Widget{"Preferences": admin.JSON()},
})
```

An explicit entry for a `tango:"json"` field replaces the default, and the store still refuses invalid JSON on save. A `ReadOnly` field renders as the generic readonly input.

- **Validation on save.** The value must be one complete JSON document, checked by Go's decoder. A refused save keeps the exact text the person typed, re-renders it in the textarea, and shows a readable error beside the field, for example `This is not valid JSON at character 9. Check that commas, quotes and brackets are in place.` The position is in characters, counted from 1, and appears only when Go's decoder reports one. The decoder's own message is never shown. The textarea is `aria-invalid` and described by the error, and nothing is stored.
- **Stored exactly as submitted.** There is no canonicalization: spacing, key order and a trailing newline are saved as typed. The widget does not check structure or a schema.
- **Empty is not parsed.** An empty value is saved as the empty string, with the field's normal empty and required behaviour and no extra rule from the widget.
- **Formatted tab.** Browser-side, the field has two tabs, **Edit** and **Formatted**. **Formatted** shows `JSON.stringify(JSON.parse(text), null, 2)` of the current text; it is a view and never changes what you will save. Invalid input leaves that box empty, and the status line shows the sentence for invalid JSON instead. When the formatting differs from the text, **Use this formatting** copies it into the textarea and returns to **Edit**. The tabs appear only when the shared script runs; they follow the ARIA tabs pattern, with Left, Right, Home and End moving between them.
- **Without JavaScript** the field is an ordinary monospace textarea, and server validation is the only check.
- **Type.** Use it on a `string` or `text` field. On any other Go kind the save reports a form-level error naming the field.

### The shared widget script

`admin.JSON()` emits no inline script. Every form page includes one `<script src="/admin/_assets/widgets.<hash>.js" defer>` tag, and an `admin.JSON()` field adds its own copy of the same tag. The admin serves that file from its own embedded assets. The URL is content-hashed from the file's exact bytes and served with `Cache-Control: public, max-age=31536000, immutable`. The route, the file name and the script's contents are presentation details, not part of tanGO's compatibility promise. Repeated tags are harmless: the script guards itself, so a second copy does nothing. The source is `admin/assets/widgets.js`, which the admin's own built-in widgets use. It is not a public extension point: a third-party widget that needs behaviour should ship its own script, as described above. The admin sends no Content-Security-Policy of its own. A host that composes `admin.ContentSecurityPolicy()` into the admin tier, as the [content security policy guide](content-security-policy.md#the-admin) describes, runs the admin's pages under that policy, and its `script-src 'self'` allows this script.

## Markdown fields

`admin.Markdown()` is a built-in widget for an authored text field: a monospace, resizable textarea with a server-rendered character count (`n characters`, or `n / max characters` for a bounded field). It stores the submitted text exactly as typed, with no normalization.

```go
registry.Admin().Register(Profile{}, admin.Options{
	Widgets: map[string]admin.Widget{"Bio": admin.Markdown()},
})
```

**The host owns rendering and sanitization.** tanGO ships no Markdown parser, sanitizer or rich-text dependency, and the admin never renders the stored text. Any public page that shows the Markdown must render and sanitize it under the application's own policy; an operator's text is not safe to output as HTML just because it was entered in the admin. `examples/spa-accounts` edits a profile's `Bio` this way and renders nothing.

`admin.WithMarkdownPreview(fn)` gives the widget a host renderer of type `admin.MarkdownPreview`, `func(context.Context, string) (template.HTML, error)`. With a renderer the field has two tabs, **Write** and **Preview**; opening **Preview** renders the current text in the sandboxed frame, and opening it again renders it again. Without one the field is exactly the plain editor above, and the callback is never called on save.

```go
md := goldmark.New() // defaults: raw HTML is not passed through; see below
preview := func(ctx context.Context, source string) (template.HTML, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := md.Convert([]byte(source), &out); err != nil {
		return "", err
	}
	return template.HTML(out.String()), nil
}

registry.Admin().Register(Profile{}, admin.Options{
	Widgets: map[string]admin.Widget{
		"Bio": admin.Markdown(admin.WithMarkdownPreview(preview)),
	},
})
```

The preview contract:

- **Route.** Admin derives one route per model that has a preview field: `POST <model>/_preview/<Field>/`. A widget cannot register its own route. The route needs a staff session, like every admin route, and a CSRF token; the browser sends the token in an `X-CSRF-Token` header, which the shared script takes from the form. A field that is unknown, read-only, a primary key or without a preview is a 404. A wrong or missing token is 403.
- **Input.** The raw source is the request body, at most 256 KiB (413 beyond that, and the text is not kept). It must be UTF-8.
- **Deadline.** The renderer's context carries a five-second deadline. The deadline is cooperative: a renderer that ignores `ctx.Done()` keeps running, and admin does not start a goroutine to answer early. A renderer that finishes after the deadline counts as timed out.
- **Output.** At most 1 MiB of HTML. Larger output is refused with 422 before it is encoded.
- **Responses.** JSON only: `{"html": ...}` on success, `{"error": "..."}` otherwise. A renderer error is 422 with a generic message, and its detail is logged server-side through the request logger, not sent to the browser. A timeout is 504. Every JSON response is `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`.
- **Persistence.** The route never reads or writes a row. Saving is still the normal form submit, and the textarea's value is never changed by a preview or by an error.

**The sandbox.** Admin wraps the HTML in a minimal document that carries the Content-Security-Policy meta `default-src 'none'; base-uri 'none'; form-action 'none'`. The browser assigns that document to `srcdoc` of a bare iframe with `sandbox=""` and `referrerpolicy="no-referrer"`: no scripts, no forms, no popups, no top-level navigation and an opaque origin. The policy also blocks images, styles and frames in the preview, so a preview shows the text's structure and not its outbound resources.

**The host decides sanitization.** The admin trusts the renderer's output only for the preview, which staff see inside that sandbox. A public page that shows the same text is a different trust context: the host must render it and sanitize it under its own policy. The Goldmark example above renders with defaults that do not pass raw HTML through, which is safe for the preview, but it is not a sanitization policy for public pages.

Without JavaScript the field is a plain textarea and the preview is absent. `examples/spa-accounts` edits a profile's `Bio` this way and renders nothing on its public pages.

## Admin pages

A page of your own can live inside the admin, behind the same sign-in, with the same navigation and look. Register it before the admin app is installed, like a model:

```go
err := admin.RegisterPage(registry, admin.Page{
	Path:  "logos",         // served at /admin/logos/ (see admin.WithPath)
	Title: "Client logos",  // the page title and the navigation label
	Nav:   true,            // list it in the navigation, after the models
	View: func(ctx *tango.Context) error {
		user, _ := admin.CurrentUser(ctx)
		body := template.HTML(`<form method="post"><input type="hidden" name="csrf_token" value="` +
			template.HTMLEscapeString(admin.CSRFToken(ctx)) + `">…</form>`)
		_ = user
		return admin.RenderPage(ctx, "Client logos", body)
	},
})
```

- **Gate.** Every request to the page goes through the admin's own session check first: no session redirects to the login, a non-staff account gets the forbidden page. Your view never runs for either.
- **HTMX requests.** A request carrying `HX-Request: true` is answered so that HTMX never swaps the login or an error page into a fragment. With no session it gets `401` and `HX-Redirect` to the login, whose `next` is the path of the page the browser shows (from `HX-Current-URL`, when it is on the same host and inside the admin; `/admin/` otherwise). A non-staff account, and a page POST without a valid token, get `403` with `HX-Refresh: true`, so the browser reloads the page. The header changes only the shape of the answer: it never lets a request reach your view. This applies to every page behind the admin's sign-in.
- **Methods.** GET, POST and [HEAD](routing-and-reverse-lookup.md#head-requests) reach your view. Any other method gets the admin's 405 page. Save on POST only: the token below is checked on POST, not on HEAD.
- **CSRF.** A POST is refused with 403 unless it carries the session's token in `csrf_token`; your view does not run. For a multipart form the token must be the form's first part, so it is checked before any file is read. Render the token with `admin.CSRFToken(ctx)`.
- **Who is signed in.** `admin.CurrentUser(ctx)` returns the username and whether there is one. It is the username only, not the account row.
- **Look.** `admin.RenderPage(ctx, title, body)` wraps your HTML in the admin's chrome (sidebar, theme, density, flash message). `body` is `template.HTML`: you are responsible for escaping what you put in it. The admin's content security policy applies: no inline script or style without a nonce. A `<script>` or `<style>` block may carry the response's nonce, the value of `tango.CSPNonce(ctx.Context())`; inline `style=` attributes and `on*=` event handlers stay blocked, nonce or not.
- **Path.** One lowercase segment: a letter, then letters, digits, `-` or `_`. A path the admin serves itself (`login`, `logout`, `theme`, `messages`, `density`) is refused with `admin.ErrReservedPagePath`, a repeat with `admin.ErrDuplicatePage`, and an invalid path, the path of a registered model, or a view that is not a `tango.View` with `admin.ErrInvalidPage`. A page registered after the admin is installed is reported by `tango check`, like a late model.

### Enhancing an Admin page with HTMX and Alpine

An Admin page works as plain HTML forms and links. You can add [htmx](https://htmx.org/) and [Alpine](https://alpinejs.dev/) on top, so a search or a toggle swaps part of the page instead of loading a new one, under the admin's content security policy. tanGO bundles neither library and promises no version of either; the steps below are the pattern tanGO's own browser test runs with htmx 2.0.11 and Alpine's CSP build 3.17.6.

1. **Serve the files yourself, from your own origin.** Download pinned copies of `htmx.min.js` and Alpine's **CSP build** (the `@alpinejs/csp` package, not `alpinejs`), keep them in your repository and serve them from a route of your own, such as `/static/`. `'self'` in `admin.ContentSecurityPolicy()` allows them; a CDN would need its origin added to the policy.
2. **Load them at the end of the page body, with `defer`.** `admin.RenderPage` has no head slot, and none is needed. Load your own script first, then htmx, then Alpine, so your components are registered before Alpine starts:

   ```html
   <script src="/static/stock.js" defer></script>
   <script src="/static/htmx-2.0.11.min.js" defer></script>
   <script src="/static/alpine-csp-3.17.6.min.js" defer></script>
   ```

3. **Configure htmx with a meta element that carries the nonce.** htmx adds a small `<style>` for its request indicators. Give it the response's nonce, turn off `eval` so `hx-on` attributes are not used, and turn off scripts in swapped content:

   ```go
   config, err := json.Marshal(map[string]any{
       "allowEval":        false,
       "allowScriptTags":  false,
       "inlineStyleNonce": tango.CSPNonce(ctx.Context()),
   })
   // in the body: <meta name="htmx-config" content="{{.HTMXConfig}}">
   ```

   Never set htmx's `inlineScriptNonce`. The admin's policy uses one nonce for scripts and styles, and with that option htmx stamps the nonce on every `<script>` in a swapped response, so any script that reached a fragment would run. Without the style nonce the browser blocks htmx's indicator style and reports a violation. `admin.ContentSecurityPolicy()` allows nonce'd scripts and styles for this; it never allows an inline `style` attribute or an `on…` attribute.
4. **Use Alpine's CSP build, with every component declared in your script.** Under a policy without `unsafe-eval`, which `tango.CSP` cannot express, the standard Alpine build does not run. The CSP build evaluates no code from markup, so declare each component with `Alpine.data` and keep the markup to property and method names:

   ```js
   document.addEventListener('alpine:init', function () {
     window.Alpine.data('stockFilter', function () {
       return {
         onlyOut: false,
         get tableClass() { return this.onlyOut ? 'only-out' : ''; },
         toggleOnlyOut: function () { this.onlyOut = !this.onlyOut; }
       };
     });
   });
   ```

   ```html
   <div x-data="stockFilter">
     <button type="button" x-on:click="toggleOnlyOut">Only out of stock</button>
     <table x-bind:class="tableClass">…</table>
   </div>
   ```

   Show or hide with classes from your own stylesheet (served under `'self'` like the scripts), not with inline `style`.
5. **Start from a form that works without JavaScript, then add the htmx attributes.** The search is a GET form and each change a POST form with `csrf_token`. htmx sends the same request; the form's token travels with it, so the admin's CSRF check needs nothing more:

   ```html
   <form method="get" action="/admin/stock/"
         hx-get="/admin/stock/" hx-trigger="submit, input delay:200ms" hx-target="#stock-rows" hx-swap="outerHTML">
     <input name="q" value="{{.Query}}"> <button type="submit">Search</button>
   </form>
   …
   <form method="post" action="/admin/stock/" hx-post="/admin/stock/" hx-target="closest tr" hx-swap="outerHTML">
     <input type="hidden" name="csrf_token" value="{{.CSRF}}">
     <input type="hidden" name="book" value="{{.ID}}">
     <button type="submit">Mark out of stock</button>
   </form>
   ```

6. **Answer a fragment to an HTMX request and the full page otherwise.** The view checks the `HX-Request` header. For an HTMX request it writes only the part being swapped, from the same template the full page uses; for a plain GET it calls `admin.RenderPage`, and for a plain POST it redirects back to the page:

   ```go
   if ctx.Request().Header.Get("HX-Request") == "true" {
       return tmpl.ExecuteTemplate(ctx.ResponseWriter(), "rows", rows)
   }
   return admin.RenderPage(ctx, "Stock", body)
   ```

   Use `html/template` for the fragment as for the page, so what it writes is escaped.
7. **Leave sign-in and token failures to the admin.** As the gate rule above says, an HTMX request without a session is sent to the login with the page as `next`, and a non-staff account or an expired token reloads the page. Your view and your script do not handle either.

Controls that only work with Alpine, such as a client-side filter, start with the `hidden` attribute and are shown by Alpine (`hidden x-bind:hidden="controlsHidden"` with `controlsHidden: false` in the component), so a browser without JavaScript does not show controls that do nothing.

## File fields

`admin.File` makes a `string` field take an uploaded file. The staff user picks a file in the create or edit form; it goes to a `storage.Store` and the field holds the object's generated key.

```go
registry.Admin().Register(Client{}, admin.Options{
	Widgets: map[string]admin.Widget{
		"Logo": admin.File(admin.FileOptions{
			Put: storage.PutOptions{MaxSize: 2 << 20, AllowedTypes: []string{"image/png", "image/jpeg"}},
			// Store: nil uses the registry's store (registry.SetStorage), else ./storage.
			// URL:   nil uses the store's PublicURL (S3, GCS), else the key is shown unlinked.
		}),
	},
})
```

- **The key and the URL are two things.** The row keeps the key. Where the file is served is the URL: `FileOptions.URL(key)` if you set it, else the store's `storage.PublicURLer` (the `PublicURL` option of `storage/s3` and `storage/gcs`), else the form shows the key with no link. `storage/local` has no public URL.
- **The store.** `FileOptions.Store`, else the one set with `registry.SetStorage(store)` (once; a second call fails with `tango.ErrStorageAlreadySet`), else a local directory: `./storage`, or `TANGO_STORAGE_DIR`. That fallback logs `tango.admin.storage_local_fallback` at startup and **fails `tango check`**, because a local directory loses its files on an ephemeral disk and is per instance. Set a store before you deploy.
- **Required.** The field must be a `string`, and `Put.MaxSize` must be positive. Either mistake, or an unusable fallback directory, fails at startup naming the field (`admin.ErrInvalidFile`).
- **Editing.** No new file keeps the current one. A new file replaces it. The **Remove** checkbox clears the field. The old object is deleted only after the row is saved; a save that fails deletes the new object and keeps the old key.
- **Refusals.** A file over its limit or of a type the field does not allow is shown beside the field in plain words (the limit in MiB), keeps what was typed, and stores nothing. Any other store error is logged and shown as a generic message.
- **A form shown again after an error does not keep the file picked** for the refused save: the new object is deleted, so choose the file again.
- **Orphans.** A failed delete of a replaced object is logged and the save still succeeds, which leaves an orphan object. The admin never lists or sweeps objects. Two staff users editing the same row at once is last-writer-wins on the key, and the other's object is left behind.
- **Read-only.** A field in `Options.ReadOnly` shows its file and takes no upload.
- **No JavaScript needed.** The widget is a plain file input and a checkbox, so it works under the strict content security policy.

The form is sent as `multipart/form-data` only when a field has a file widget, and it is read with `storage.ReadForm`; every other widget still gets its values through `FieldValues`. A custom widget can take a file too by implementing `admin.FileWidget`.

## Branding

`admin.WithBranding` replaces the sidebar's generic title and mark with your own name and logo, and the name also heads the sign-in page, which has no sidebar. They are the only two customization slots outside per-field widgets; there is no broader template or theme override mechanism:

```go
admin.New(store, admin.WithBranding(admin.Branding{
	Name:    "Acme Admin",
	LogoURL: "/static/logo.png",
}))
```

Omit it — `admin.New(store)` with no options — and the sidebar shows tanGO's generic default, unchanged.

## Light and dark theme

Every admin page follows the browser's light or dark preference, with no setup. Signed-in staff can also choose **Light**, **Dark** or **System** from the sidebar footer. Light and Dark are remembered in a cookie named `tango_admin_theme`, scoped to `/admin/`, set only after the staff session and CSRF token check out; System removes it again. The login page uses the cookie when there is one and the browser's preference otherwise; it has no switch. The switch is a plain form post, so it works without JavaScript.

The admin's colours are semantic tokens, not fixed palette colours, and the admin's stylesheet defines each token's light and dark value. Widgets you write should use the same token classes in the HTML they return, so they follow the theme:

| Use | Classes |
| --- | --- |
| Text | `text-ink`, `text-ink-muted`, `text-ink-faint` |
| Surfaces | `bg-surface`, `bg-surface-sunken`, `bg-surface-hover` |
| Lines | `border-line`, `border-line-subtle`, `border-control-line` (the edge of an input) |
| Accent | `bg-accent` with `text-accent-fg`, `text-accent-ui`, `ring-ring` |
| Status | `bg-success-bg text-success-fg border-success-border`, and the same for `danger`, `warning` and `neutral` |

The admin's stylesheet is precompiled and ships with the admin. Widgets can rely on the token utilities above, for the `text-`, `bg-`, `border-` and `ring-` prefixes, including their opacity variants such as `text-ink/60` and `bg-surface/50`. The opacity variants use Tailwind's default opacity steps, from `/0` to `/100`. The names in the table are covered by the compatibility promise, so renaming or removing one is a Covered change with a changelog entry and a Deprecation window. Other Tailwind utilities are not part of this contract: the stylesheet contains them only for the admin's own templates, and a release may change them. A widget that needs other styling ships its own stylesheet, served from a content-hashed URL.

A widget that hard-codes light colours stays light inside a dark admin; fixing it is the widget's job, as there is no theming hook. Branding's `LogoURL` is shown as is, so use a logo that reads on both sidebars: the light sidebar in the light theme and the dark sidebar in the dark theme.

The Markdown field's preview is deliberately a white canvas in both themes. It is an isolated, sandboxed page, so it shows what your renderer produced and is not a promise that the text matches your public site, whose styling and dark-mode behaviour are yours to own.

## Serving the admin at another path

The admin is served at `/admin/`. `admin.WithPath` puts all of it somewhere else:

```go
admin.New(store, admin.WithPath("/back-office/"))
```

The login, the pages, the static files, the cookies and the redirects move together, and so do [pages of your own](#admin-pages) and the [Tasks page](tasks.md#in-the-admin). Nothing answers at `/admin/` any more: it is your application's ordinary 404, with no redirect that would give the new path away. Staff stay signed in; a theme or density choice made at the old path has to be made again.

An empty path keeps `/admin/`, so the path can come from a variable of your choosing and stay out of the repository:

```go
admin.New(store, admin.WithPath(os.Getenv("ADMIN_PATH")))
```

A path is one or more segments of letters, digits, `-`, `_`, `.` and `~`, such as `/internal/panel/`, and no segment starts with a dot. The slash at either end is optional. `tango check` reports:

| Finding | Result |
|---|---|
| A path that cannot be used, such as `/`, `/../` or `/{id}/`. The application does not start with it either. | Fails |
| A route of another app at or under the admin's path, such as `/accounts/login/` with `admin.WithPath("/accounts/")`. | Fails |
| An empty path. The admin is at `/admin/`, which is not what you meant if the variable should have been set. | Warns |

**What this protects.** A path that is hard to guess keeps away scanners that try `/admin/`, and keeps them out of your logs. It is not access control: the path shows in links, logs and browser history, and anyone who has it reaches the login page. Strong passwords and the login limiter still do the work; restrict the path by network at your proxy if you can.

- **Links of your own.** Inside an admin page or widget, build addresses with `admin.URL`: `admin.URL(ctx.Context(), "stock")` is `/admin/stock/` or `/back-office/stock/`. Each segment is escaped. It knows the path only during a request to the admin; elsewhere it answers for `/admin/`.
- **Search engines.** Every answer under a changed path carries `X-Robots-Tag: noindex`. Do not add the path to `robots.txt`, which anyone can read, or to your sitemap: [`seo`](seo.md) leaves out `/admin` for you and cannot know another path.

## Refusing cross-origin posts

`admin.WithOriginCheck` adds the browser's own statement of where a request came from, as a second check on every admin form, before its token:

```go
admin.New(store, admin.WithOriginCheck("https://tools.example.com"))
```

A post the browser marks `cross-site` or `same-site`, or with an `Origin` that is neither the admin's own nor listed, is a `403` before the view runs. It covers the login, every create, edit, delete and bulk delete, the preferences, and pages you mount with `RegisterPage`. A `GET` is never checked, so a link from another site still loads, and a request with neither header (curl) passes and still needs its token. List the public origin when a proxy ends TLS or rewrites the host; a malformed entry fails registering the admin. It is off by default. The rules are in [check where the request came from](csrf.md#check-where-the-request-came-from).

## Content Security Policy

The admin sends no Content-Security-Policy by default. A host runs the admin's pages under `admin.ContentSecurityPolicy()` by composing it into the admin tier:

```go
admin.New(store, admin.WithMiddleware(
	tango.SecurityHeaders(tango.WithContentSecurityPolicy(admin.ContentSecurityPolicy())),
))
```

Under that policy the admin's own pages run no inline script or style, no inline event handler and no third-party resource. The policy also allows the response's nonce for scripts and styles, so an Admin page can carry a small inline `<script>` or `<style>` block that uses the value of `tango.CSPNonce(ctx.Context())`. Host widgets and templates are the host's code: an inline `style` attribute or an inline event handler in a widget's markup is blocked, nonce or not. The [content security policy guide](content-security-policy.md#the-admin) covers logo origins, the Markdown preview and the rest.

## Operator checklist

Automated tests pin the admin's structural markup: labels, `aria-invalid` and `aria-describedby`, table captions and column scopes, the preview iframe's sandbox. They cannot see how a page behaves in a browser. Before you rely on a workflow, or after you upgrade, walk through this list in a real browser.

- **Focus order.** Tab through a create or edit form, and through a changelist with filters. Focus moves in reading order, every control shows a visible focus ring, and nothing traps it.
- **Keyboard.** Every control works without a mouse: filter selects, Search, and the **Edit**/**Formatted** and **Write**/**Preview** tabs (Left, Right, Home and End move between tabs). After a refused save, the error appears beside its field.
- **Screen reader.** A field with help text or an error reads its label, then the help text and the error. The search box and each filter announce their labels. The table announces its caption and column headers. The Markdown character count and the preview status are announced as they change.
- **Contrast.** Text, help text, errors and focus rings stay readable against their backgrounds. Check the pages as you actually deploy them, with your own styles and widgets in place.
- **Responsive layout.** Below 768px the filters wrap, each changelist row becomes a card, and the form controls stay usable.
- **JSON Formatted tab.** On a JSON field, **Formatted** shows valid JSON indented and invalid text with a visible error, and never changes the textarea unless you choose **Use this formatting**. With JavaScript off, the field is a plain textarea and the server still refuses invalid JSON.
- **Markdown Preview.** With a preview renderer set, **Preview** shows the rendered text in a frame that runs no script, loads nothing and cannot navigate the admin page. A renderer error shows in the Preview tab and never changes the text.

Recorded pass: on 2026-10-10 the maintainer checked the JSON **Formatted** and Markdown **Preview** tabs by hand in a browser against the `spa-accounts` example; they behaved as described. Repeat the checklist for your own deployment.

Known limits:

- **Display nouns are not translated.** `SingularName` and `PluralName` on `admin.Options` are plain strings, so a host's translation of a model's name is written as a literal string in the registration, not as a catalog key. The count and outcome messages around them are translatable.
- **Outcome messages are expired by display, not consumed.** The response that shows an outcome expires its cookie. The server keeps no record of used cookies, so a copy of the cookie is accepted again until its 300-second expiry, within the same session.
- **Browsers.** The Chrome smoke covers Chromium only. Firefox and Safari have not been verified.
- **Forced colours.** Windows high-contrast (forced colours) mode has not been verified.

## Stability

`Widget`, the `Options` fields this section and the one above describe, the built-in widgets other than `admin.JSON()` and `admin.Markdown(...)` (including `admin.Lookup` and `admin.File`), [admin pages](#admin-pages), and `Branding` are **best-effort**: they are [not covered](../compatibility.md#what-is-not-covered) by tanGO's compatibility promise. Admin's internals are still expected to evolve, so this surface may change in any minor release without a Deprecation window; the changelog still lists every change.

## Soft-deleted models

When a registered model has a `tango:"deleted"` field, the admin soft-deletes it: Delete and Delete selected mark the rows, the changelist leaves marked rows out, and a Trash button opens `?trash=1`, which lists only marked rows with a Restore button each. Restoring a row whose parent is still in the trash is refused with a 409 page; restore the parent first. A row another model still references, where that model cannot be soft-deleted, is refused like a foreign key violation. Foreign key selects and lookups never offer a marked row. See [soft delete](./models-and-tags.md#soft-delete).
