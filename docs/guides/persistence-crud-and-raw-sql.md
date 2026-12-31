# Guide: database CRUD and raw SQL

`db.Store` is tanGO's persistence boundary — metadata-driven CRUD for the common case, with raw SQL always available as an escape hatch. It is not a full ORM: no lazy loading and no query builder DSL; relationship-aware behavior is deliberately limited to foreign-key integrity, cascade delete, explicit loading of related rows with `Query.Preload`, `Store.Related` and `Store.RelatedMany`, filters by a related row with `db.Has`, and admin support. To read a list with its related rows without a query per row, see [avoiding a query per row](relationships-and-admin-foreign-keys.md#avoiding-a-query-per-row) and [loading related rows](relationships-and-admin-foreign-keys.md#loading-related-rows).

```go
store := db.NewStore(sqlDB, db.SQLite) // or db.Postgres, db.MySQL
```

## CRUD

Every method takes the model's `model.ModelMeta` (from `registry.Models().Get("Post")`) and a destination value:

- **`Create(ctx, meta, dest any) error`** — inserts `dest`, backfilling a database-generated primary key into it.
- **`Get(ctx, meta, pk any, dest any) error`** — scans the row matching `pk` into `dest`. Returns `db.ErrNotFound` (wrapped) if no row matches.
- **`List(ctx, meta, query db.Query, dest *[]T) error`** — scans every matching row into `dest`. `db.Query{Where, Any, Filter, Limit, Offset, OrderBy, Preload, PreloadQuery}` carries filtering, pagination, ordering and [the related rows to load](relationships-and-admin-foreign-keys.md#querypreload); `OrderBy` entries are Go field names, optionally prefixed with `-` for descending (`"-CreatedAt"`), and are validated against the model's actual fields — an unknown field fails with a clear error rather than silently doing nothing.
- **`First(ctx, meta, query db.Query, dest *T) error`** — the first matching row into `dest`, a pointer to one model struct. With no `OrderBy` it orders by the primary key, so the answer is deterministic; `Offset` is honoured, `Limit` is ignored. No match returns `db.ErrNotFound` (wrapped, naming the model), and `dest` is left untouched on any error.
- **`Exists(ctx, meta, query db.Query) (bool, error)`** — whether any row matches; `Limit`, `Offset` and `OrderBy` are ignored.
- **`CreateMany(ctx, meta, rows any) error`** — inserts every row of a slice in one transaction: any failure leaves none of them inserted. Each row is validated and timestamped like `Create`, with one instant for all, and gets its primary key in input order. On SQLite and PostgreSQL, rows go in multi-row statements as large as the dialect's parameter limit allows; on MySQL, or when any row has its primary key set, one at a time.
- **`Upsert(ctx, meta, dest any, conflict []string, opts ...UpsertOption) error`** — inserts `dest`, or updates the row that already holds the same values in the `conflict` fields (`UpsertAdd(fields...)` increments numeric fields atomically on conflict). See [insert or update](#insert-or-update-with-upsert).
- **`Update(ctx, meta, dest any) error`** — writes `dest`'s current field values to the row matching its primary key. Returns `db.ErrNotFound` if no row matches.
- **`Delete(ctx, meta, pk any) error`** — deletes the row matching `pk`. Returns `db.ErrNotFound` if no row matches. On a model with a `deleted` field it marks the row instead; see [soft delete](#soft-delete).
- **`HardDelete(ctx, meta, pk any) error`** and **`Restore(ctx, meta, pk any) error`** — for a model with a `deleted` field: remove the row for good, or unmark it. See [soft delete](#soft-delete).

Table and column names are derived automatically (snake_case of the Go type/field names) — you never configure this mapping.

### Explicit primary keys

`Create` with the primary key already set (`store.Create(ctx, meta, &Post{ID: 100, ...})`) inserts that ID instead of letting the database pick one. A later `Create` without an ID still gets a fresh one past it, on both dialects: SQLite's `AUTOINCREMENT` does this by itself, and on PostgreSQL `Create` advances the table's `BIGSERIAL` sequence to the supplied ID in the same transaction as the insert. It never moves the sequence backwards, so inserting a lower ID than the sequence has already handed out changes nothing. That transaction briefly locks the table against other inserts; a `Create` without an ID takes no extra lock or statement.

Rows you insert with raw SQL (through your own `*sql.DB`) bypass this. On PostgreSQL, if your raw `INSERT` supplies an ID, keeping the sequence ahead of it is your job, for example `SELECT setval(pg_get_serial_sequence('"post"', 'id'), (SELECT MAX(id) FROM "post"))` after a bulk load. Otherwise the next `Create` without an ID can fail with a duplicate-key error.

### Insert or update with `Upsert`

`Upsert` writes a row whether or not it exists yet, in one statement, so two concurrent requests cannot both insert it:

```go
// A cart holds each book once: registered with model.Unique("CartID", "BookID").
line := CartLine{CartID: cart.ID, BookID: book.ID, Quantity: 2}
if err := store.Upsert(ctx, cartLineMeta, &line, []string{"CartID", "BookID"}); err != nil {
	return tango.StoreError(err)
}
```

- `conflict` names, by Go field name, the primary key or one unique key the model declares: a `unique` field or a `model.Unique(...)` index, in any order. Anything else fails with `db.ErrUpsertTarget` before any SQL. On a unique key, `dest`'s primary key must be zero; on the primary key, it must be set.
- When the row exists, every field is written except the primary key, the conflict fields and the `created` field, and the `updated` field is set to now. Pass `db.UpsertAdd("Quantity")` to increment numeric fields atomically in SQL (`col = col + inserted`) instead of overwriting them. Afterwards `dest` holds the row's primary key, its stored creation time, and any `UpsertAdd` fields. Unknown, non-numeric, primary-key, `Created`, `Updated`, or conflict fields passed to `UpsertAdd` fail with `db.ErrUpsertTarget` before SQL. On PostgreSQL and SQLite these come back from the same statement, so an `AFTER` trigger that changes them is not seen. MySQL needs a second statement: outside `InTx`, a total may include another caller's later increment.
- Values are checked as `Create` checks them: lengths, decimals, JSON and foreign keys.
- On MySQL, the upsert fires on any unique key, so a model with a unique key besides the target is refused with `db.ErrUpsertTarget`, rather than risk updating a different row. A model with a `deleted` field is refused with `db.ErrUpsertTarget` too.
- Upserting an explicit primary key on PostgreSQL advances the sequence, as [`Create`](#explicit-primary-keys) does.

## Filtering with `Where`

`Where` is a slice of `db.Condition{Field, Op, Value}`. Each `Field` is a Go model field name; conditions are joined with AND. For example, given a `Post` model with a `CreatedAt time.Time` field:

```go
var posts []Post
err := store.List(ctx, meta, db.Query{
	Where: []db.Condition{
		{Field: "CreatedAt", Op: db.OpGte, Value: start},
		{Field: "CreatedAt", Op: db.OpLt, Value: end},
	},
	OrderBy: []string{"CreatedAt"},
}, &posts)
```

The example returns posts in the `[start, end)` time range. If `start` or `end` can be the zero time, check it with `IsZero` first: a zero time is not a query value, and the query returns `ErrInvalidQuery` (see the value rule below). `examples/api-with-admin/apps/posts/views.go` shows the same API in a working app view: an `author_id` query param builds a `Where` condition, and a `q` query param builds an `Any` group (`OpContains` across `Title`/`Body`) — combined with AND when both are present.

| Operator | Meaning | Allowed fields |
| --- | --- | --- |
| `db.OpEq`, `db.OpNe` | Equal, not equal | Any supported model field |
| `db.OpGt`, `db.OpGte`, `db.OpLt`, `db.OpLte` | Greater/less than, inclusive variants | Numeric fields, `time.Time` and `model.Date` |
| `db.OpContains`, `db.OpStartsWith`, `db.OpEndsWith` | Holds, begins with or ends with a literal text, ignoring case; see [search for a text](#search-for-a-text) | String fields |
| `db.OpLike` | SQL `LIKE` pattern match | String fields |

`Value` must have the field's Go kind (`time.Time` for a time field, `model.Date` for a date field). `nil` is rejected; use literal `false`, `0`, or `""` to filter for those values. A zero `time.Time` or zero `model.Date` is not a query value: `=`, `!=`, the four range operators and every `IN` element with one return `ErrInvalidQuery` before any SQL runs, and the error names `db.IsNull` and `db.IsNotNull`, which find unset rows. Nil and empty `Where` slices both mean no filter. Unknown fields, unsupported operators, incompatible field kinds, and mismatched value types return errors before SQL execution. Values are passed as SQL parameters on both SQLite and Postgres.

`Any` is one OR group, combined with `Where` using AND. For example, `Where: []db.Condition{{Field: "Active", Op: db.OpEq, Value: true}}` and `Any: []db.Condition{{Field: "Name", Op: db.OpLike, Value: "Al%"}, {Field: "Name", Op: db.OpLike, Value: "Be%"}}` selects active rows whose name matches either pattern. `OpLike` accepts an SQL pattern: `%` and `_` are wildcards. Case matching follows the configured database's `LIKE`, which ignores case only on SQLite. An empty `Any` applies no OR filter.

`Store.Count(ctx, meta, query)` returns the total rows matching `Where`, `Any` and `Filter`. It ignores `Limit`, `Offset`, and `OrderBy`, so the same `Query` can drive a paginated `List` and its total count.

### Grouped filters, `IN` and `NULL`

`Query.Filter` is an optional boolean tree, ANDed with `Where` and `Any`. Build it with `db.Cond`, `db.And`, `db.Or`, `db.Not`, `db.In`, `db.Contains`, `db.StartsWith`, `db.EndsWith`, `db.IsNull` and `db.IsNotNull`:

```go
published := db.And(
	db.Or(db.Cond("Status", db.OpEq, "published"), db.Cond("Featured", db.OpEq, true)),
	db.Cond("OwnerID", db.OpEq, ownerID),
)
err := store.List(ctx, meta, db.Query{Filter: &published, OrderBy: []string{"-CreatedAt"}}, &posts)
```

- **`IN`.** `db.In("ID", []int64{3, 5, 8})` takes any slice or array whose elements have the field's type (`[]any` is accepted when every element does). A nil or empty list matches nothing, whatever the dialect. A list holds at most `db.MaxInValues` (1,000) values, and one query sends at most `db.MaxQueryArgs` (10,000) bind values across `Where`, `Any` and `Filter`. A zero `time.Time` or zero `model.Date` in a list is rejected. `IN` follows the same literal SQL as `=`: a zero foreign key is stored as `NULL`, so `OwnerID IN (0, 3)` does not match unset rows (it matches only owner 3), and it is not rejected. For both assigned IDs and unset rows, say so explicitly: `db.Or(db.In("OwnerID", []int64{3, 5}), db.IsNull("OwnerID"))`. `OpIn` also works in `Where` and `Any`.
- **`NULL`.** `db.IsNull("OwnerID")` and `db.IsNotNull("OwnerID")` (`OpIsNull`, `OpIsNotNull`, no value) work on any field. A foreign key left at zero is stored as `NULL`, so `OwnerID = 0` never matches a row: use `IsNull` for unset keys.
- **`NOT`.** `db.Not` renders a literal `NOT (...)`, and a comparison with `NULL` is never true, so `Not(Cond("OwnerID", OpEq, 7))` leaves rows with an unset owner out. To include them: `db.Or(db.Not(db.Cond("OwnerID", db.OpEq, 7)), db.IsNull("OwnerID"))`. `Not(In(field, emptyList))` matches every row.
- **Related rows.** `db.Has("Author", db.Cond("Active", db.OpEq, true))` matches the rows with such a related row, through a declared relation field. See [filter by a related row](relationships-and-admin-foreign-keys.md#dbhas-filter-by-a-related-row).
- **Shape.** A filter holds at most `db.MaxFilterNodes` (100) nodes and nests at most `db.MaxFilterDepth` (8) levels. An empty `And()` or `Or()`, a `Not` without exactly one child, and a malformed node are errors; no filter at all is a nil `Filter`.
- **Errors.** Every malformed query matches `errors.Is(err, db.ErrInvalidQuery)` (`errors.As` with `*db.QueryError` for the model and field); a query over a limit also matches `db.ErrQueryLimit` (`*db.QueryLimitError`). Nothing reaches the database first. `Query`, `Filter` and the lists in it are never modified.
- **`LIKE` and case.** `OpLike` ignores the case of unaccented letters on SQLite. It is case-sensitive on PostgreSQL, and on MySQL too, because the tables tanGO creates there use the `utf8mb4_bin` collation. To ignore case on all three, [search for a text](#search-for-a-text) instead, as the admin's search and its [foreign key lookup](admin-registration.md#foreign-keys-chosen-by-search) do.

### Search for a text

`db.Contains`, `db.StartsWith` and `db.EndsWith` search a string field for a text as it was typed: `%` and `_` match themselves, and case is ignored on SQLite, PostgreSQL and MySQL. In `Where` and `Any` they are `db.OpContains`, `db.OpStartsWith` and `db.OpEndsWith`.

The text is one phrase. For a search box that wants every word, in any order, split the text and join the words with `And`:

```go
query := db.Query{OrderBy: []string{"Title"}}
var words []db.Expr
for _, word := range strings.Fields(text) {
	words = append(words, db.Or(db.Contains("Title", word), db.Contains("Body", word)))
}
if len(words) > 0 {
	every := db.And(words...)
	query.Filter = &every
}
err := store.List(ctx, meta, query, &posts)
```

The `if` is there because an empty `And` is an error. A very long text can go over `db.MaxFilterNodes`, so limit its length when you read it from the request.

- **An empty text** matches every row whose field is not `NULL`, so a blank search box shows the whole list.
- **Accents count.** `garcia` does not find `García` on any database.
- **Accented capitals.** `garcía` finds `GARCÍA` on MySQL, and on PostgreSQL unless the database uses the `C` locale. SQLite ignores case only in unaccented letters, so it does not find it there.
- **Indexes.** None of the three uses an ordinary index. That includes `StartsWith`, on PostgreSQL as on the others, because it ignores case and an ordinary index does not. On a large table, narrow the query with another condition.
- **`OpLike`** is still the way to write a pattern, or to match case on PostgreSQL and MySQL.

This API does not support joins, or filtering `Store.Get`. `db.Has` chooses rows by their related rows but does not load them: those come only from `Query.Preload`, `Store.Related` and `Store.RelatedMany`. Use raw SQL below for queries outside this scope.

## NULL and zero values

tanGO fields are plain Go values, never pointers or `sql.Null*` wrappers, so `NULL` and a field's zero value mean the same thing. Every read (`Get`, `List`, `Query`, `QueryRow`) turns a `NULL` column into the field's zero value: `""`, `0`, `false`, the zero `time.Time`, or the zero `model.Date`. That's what happens to existing rows when a migration adds a column: they read as the zero value until you write something else. A raw query's `LEFT JOIN` with no match reads the same way.

The write rule is the same on SQLite, PostgreSQL and MySQL. A foreign key field left at `0` is written as `NULL` (see [relationships](relationships-and-admin-foreign-keys.md)). A zero `time.Time` and a zero `model.Date` are written as `NULL` too. Nonzero values, and zero strings, numbers and booleans, keep their normal storage: `""` is stored as an empty string, and `0` as `0`.

Before this rule, a zero `time.Time` was written as year 0001 on SQLite and PostgreSQL and as `NULL` on MySQL. Only writes made after the change are `NULL`. A year-0001 value written earlier still reads as the zero `time.Time`, and nothing rewrites it. The migrations guide describes an optional cleanup.

`model.Date` is a calendar date with no time of day and no zone. It is stored as `DATE`, and its zero value means no date. Several zero dates are several `NULL` values, and they do not conflict under a `unique` constraint.

A `Where` condition compares with `=`, and `NULL` never equals anything. A zero time or zero date is not a value to compare with, so it is rejected rather than matched against `NULL`. Use `db.OpIsNull` (or `db.IsNull` in a `Filter`) to find `NULL` rows, and `db.OpIsNotNull` (or `db.IsNotNull`) to find set ones. A raw-SQL destination that needs to tell `NULL` from zero can use a pointer or `sql.Null*` field; those keep their usual meaning.

## Soft delete

A model with a `tango:"deleted"` field (see [soft delete](models-and-tags.md#soft-delete)) is deleted by marking:

- `Delete` sets the field to the `Store` clock's instant and the row disappears from every read. A row that is missing or already marked is `db.ErrNotFound`.
- `Restore` clears the mark. A row that is live or missing is `db.ErrNotFound`.
- `Update` never writes the `deleted` field, and a marked row is `db.ErrNotFound`: a struct loaded before the delete cannot bring the row back. Use `Restore` first.
- `HardDelete` removes the row for good, marked or not, and is how you purge. On a model without the field, `HardDelete` and `Restore` return an error saying so, and `Delete` removes the row as it always has.
- `Get` of a marked row is `db.ErrNotFound`. To read one, ask `First` with `Query{Deleted: db.IncludeDeleted}` and a key condition. `db.OnlyDeleted` lists the marked rows alone, for a trash view. A model without the field ignores `IncludeDeleted` and refuses `OnlyDeleted` with a `*db.QueryError`.
- With `UseModels`, `Delete` also marks, recursively and with the same instant, the live rows that reference the row. If a referencing row belongs to a model without a `deleted` field, `Delete` returns `db.ErrHasDependents` and changes nothing: it will not remove rows for good behind a reversible delete. `Restore` unmarks the row and the rows marked with exactly its instant, and leaves the ones deleted earlier on their own. `HardDelete` cascades physically, through marked rows too. Without `UseModels` nothing cascades.
- `Create` and `Update` treat a marked parent as missing (`db.ErrInvalidForeignKey`), and `Restore` of a row whose parent is still marked is refused the same way.
- `Preload`, `Related`, `RelatedMany` and `db.Has` leave marked related rows out whatever `Query.Deleted` says, so a live row whose parent is marked loads with no parent.
- `Store.Query` and `QueryRow` are raw SQL: they see marked rows.

## Timestamps

`Create` and `Update` fill the fields tagged `created` and `updated`; see [created and updated timestamps](models-and-tags.md#created-and-updated-timestamps). `Store.UseClock(func() time.Time)` sets the clock they read, and `UseClock(nil)` restores `time.Now`. `InTx` keeps the clock.

## Sums and counts per key

`Store.Sum` and `Store.GroupBy` cover the two aggregate reads most apps need, without SQL:

```go
// Tickets sold for one event.
sold, err := store.Sum(ctx, orderMeta, "Quantity", db.Query{Where: []db.Condition{
	{Field: "EventID", Op: db.OpEq, Value: eventID},
	{Field: "Status", Op: db.OpEq, Value: "paid"},
}})

// Rows and tickets per event, in key order.
groups, err := store.GroupBy(ctx, orderMeta, "EventID", "Quantity", db.Query{})
for _, g := range groups {
	fmt.Println(g.Key, g.Count, g.Sum) // g.Key has the field's Go type
}
```

Both take the same `Query` as `Count` (`Where`, `Any`, `Filter`, `Deleted`), so soft-deleted rows are left out unless you ask for them. The summed field must be a stored integer column: a float is refused with `ErrInvalidQuery` because float sums are not exact. Add a `model.Decimal` column with `Store.SumDecimal`; `GroupBy` accepts either kind, filling `Group.Sum` or `Group.DecimalSum`. `Sum` over no rows is 0. `GroupBy` with an empty sum field only counts, and returns groups in ascending key order. A count with a hold that expires (rows with an `ExpiresAt` after now) is an ordinary `Where` condition.

A join, a second grouping field, an average, a `HAVING` or a sum over a related model's column is `Store.Query` below. Many-to-many stays out: model the link as its own table with two foreign keys.

## Raw SQL

When the CRUD surface isn't enough, `Store` exposes two raw-SQL methods that reuse its scan-into-`dest` machinery:

- **`QueryRow(ctx, dest any, sql string, args ...any) error`** — one row into `dest`.
- **`Query(ctx, dest *[]T, sql string, args ...any) error`** — every row appended into `dest`, matching columns to struct fields by name (case-insensitively).

`Query` and `QueryRow` bind their arguments with the same rule as the ORM. A zero `time.Time` or zero `model.Date` passed as an argument returns `ErrInvalidQuery` before any SQL runs, on every dialect. Pass `nil` to bind NULL, or use `IsNull` through the ORM to find unset rows. Other arguments are bound as they are. Writes that set a time or date to unset should go through `Create` or `Update`, which store a zero time or zero date as NULL. A raw `INSERT` that takes a zero time must pass `nil` explicitly.

Raw SQL is yours: `Store` doesn't rewrite it, so use your dialect's placeholders and quote any table or column named after a reserved word yourself (`SELECT "order" FROM "user"` on PostgreSQL, `` SELECT `order` FROM `user` `` on SQLite). `Store`'s own generated SQL already quotes every identifier.

A returned column matches a destination field if it case-insensitively equals *either* the Go field name directly (`title` matches `Title`) *or* `db.ColumnName(field.Name)` — the same snake_case derivation `Store`'s own generated schema uses (`author_id` matches `AuthorID`). This means a raw query selecting tanGO's own generated column names scans straight into the matching Go-named struct with no aliasing required:

```go
var books []struct {
	AuthorID int64
	Title    string
}
err := store.Query(ctx, &books, "SELECT author_id, title FROM book WHERE author_id = ?", authorID)
```

An `AS` alias is still how you name a column that isn't itself a real column — a computed/aggregate value (`COUNT(*) AS count`) or a joined table's column you want under a different destination field name:

```go
var result struct {
	Count int
}
err := store.QueryRow(ctx, &result, "SELECT COUNT(*) AS count FROM post WHERE title LIKE ?", "%tango%")
```

`sql` must already use the placeholder syntax matching the `Store`'s configured `Dialect` (`?` for SQLite and MySQL, `$1`/`$2`/... for Postgres) — neither method translates or validates placeholder syntax between dialects. See the [SQLite, PostgreSQL and MySQL setup guide](sqlite-and-postgresql-setup.md) for where that dialect is selected.

## Transactions with `InTx`

`Store.InTx(ctx, fn)` runs `fn` with a `*db.Store` bound to one transaction. Every method on it (`Create`, `Update`, `Delete`, `Get`, `List`, `Query`, `QueryRow` and the rest) uses that transaction and applies the same validation, including [bounded-string](models-and-tags.md#bounded-strings) and foreign-key checks. `Store` has no method for a raw write: a raw `INSERT` or `UPDATE` runs on your own `*sql.DB`, outside the transaction.

```go
err := store.InTx(ctx, func(tx *db.Store) error {
	if err := tx.Create(ctx, accountMeta, &account); err != nil {
		return err
	}
	return tx.Create(ctx, profileMeta, &Profile{AccountID: account.ID})
})
```

It commits when `fn` returns nil and rolls back when `fn` returns an error, which `InTx` returns unchanged. A panic rolls back and is re-raised with the same value, so a programmer error is never turned into a returned error. Use `tx`, not the outer store, inside `fn`: the outer store is a different connection and does not see the transaction's writes.

Nesting is flat. `InTx` on a store that is already in a transaction joins it, with no savepoints, so an inner error rolls the work back only if it propagates out of the outermost `fn`. An operation that opens its own transaction when called directly, such as a PostgreSQL insert with an explicit ID or a cascading `Delete`, runs on the enclosing one. A `List` or `First` with a dotted `Query.Preload` path, and the `Related` and `RelatedMany` reads, do the same: inside `InTx` they read through the caller's transaction. See [loading related rows](relationships-and-admin-foreign-keys.md#nesting).

## Errors

`db.ErrNotFound` is the sentinel for "no matching row" on `Get`/`Update`/`Delete`; check it with `errors.Is`.

`db.IsUniqueConstraintViolation(err)` reports whether an error from `Create` or `Update` broke a unique constraint (a `tango:"unique"` field), on either dialect. Use it to let the database decide a duplicate: attempt the write and turn that error into your own answer (a `409`, a form error). A SELECT before the INSERT only narrows the race between two concurrent writers and never closes it, so keep it, if at all, as a friendlier path for the common case.

`db.ErrValueTooLong` is the sentinel for a [bounded string](models-and-tags.md#bounded-strings) longer than its `varchar=n` limit on `Create`/`Update`. Use `errors.As` with `*db.ValueTooLongError` for the model, field, limit (`Max`) and length (`Got`, in runes). The check runs before any SQL, on SQLite and PostgreSQL alike. `Store.Query`, `QueryRow` and any hand-written SQL skip it; PostgreSQL still rejects an over-long value there, SQLite stores it.
