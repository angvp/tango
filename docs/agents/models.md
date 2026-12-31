# Agent Recipe: Models

Use this when adding or changing a tanGO model.

Canonical examples: `examples/api-with-admin/apps/posts/models.go` and `examples/api-with-admin/apps/authors/models.go`.

## Do

- Define models as plain Go structs.
- Use exactly one primary key field tagged `tango:"pk"`.
- Use tags only for model metadata tanGO understands: `pk`, `unique`, `index`, `fk=ModelName`, `belongs_to=FK` and `has_many=FK` (relation fields, which are not columns and stand alone on their field; see `docs/agents/relationships.md`), and on a `string` field `varchar=n` (at most `n` characters, counted as runes) `text` (unbounded, the same as a bare `string`) or `json` (JSON text, validated when the model is written). To describe a database exactly there are also `int4` (4-byte integer), `naive` (timestamp without time zone), `notnull`, `default=v`, `unique=name` and `index=name`; see [exact schema](../guides/models-and-tags.md#exact-schema). Reach for `varchar=n` only when the field has a real maximum; a bare `string` stays unbounded.
- For a creation time and a last-write time, tag a `time.Time` field `created` and another `updated` (one of each at most); `Store.Create` and `Store.Update` fill them, the admin shows them read-only, and adding a tag to a migrated model makes `tango makemigrations` write an `AlterColumnDefault` step. See [created and updated timestamps](../guides/models-and-tags.md#created-and-updated-timestamps). Do not set them by hand in a view.
- For soft delete, tag a `time.Time` field `deleted` (one at most, not `notnull`). `Store.Delete` then marks the row and the cascade marks the rows that reference it, `Restore` undoes it, `HardDelete` removes for good, and every typed read leaves marked rows out unless `Query.Deleted` says `db.IncludeDeleted` or `db.OnlyDeleted`. Index the column on a large table. See [soft delete](../guides/models-and-tags.md#soft-delete) and [persistence](../guides/persistence-crud-and-raw-sql.md#soft-delete). Do not filter on the field yourself.
- For an index or unique constraint over several fields, pass `model.Index("A", "B")` or `model.Unique("A", "B")` (Go field names, in the order you want) as extra `Register` arguments; `.Named("name")` sets the name. Check the result with `tango makemigrations`.
- Register each model explicitly from the app's `Register(*tango.Registry)` path with `registry.Models().Register(Model{})`.
- Keep app-specific methods, validation, and services in ordinary Go code around the model.

Tiny shape:

```go
type Book struct {
    ID    int64  `tango:"pk"`
    Title string
}
```

## Don't

- Do not expect SQLite or raw SQL to enforce `varchar=n`; `Store.Create` and `Store.Update` do, and return `db.ErrValueTooLong`.
- A `tango:"json"` field is plain text that `Store.Create` and `Store.Update` check with `db.ErrInvalidJSON`; reads are not checked, `""` is unset, and adding the tag to an existing field generates no migration. Do not combine `json` with `varchar`, `text`, `pk`, `fk`, `unique` or `index`, and do not expect to query inside it. The [models guide](../guides/models-and-tags.md#json-fields) has the model and the audit loop for existing rows; both run as tests in `json_field_guide_test.go`.

- Do not use a tag for a multi-field index, expect a unique tuple to stop repeated rows with a `NULL` member, or add a `model.Unique` that is not a real rule of the application.
- Do not create YAML/JSON schemas for models.
- Do not rely on filesystem scanning.
- Do not register from `init`.
- Do not import `internal/` helpers.

## Supported Field Direction

Stick to simple scalar Go fields, `time.Time` for a datetime and `model.Date` for a calendar date (`model.NewDate`, `model.MustDate` or `model.ParseDate` builds one) unless the public model guide says otherwise. A `model.Date` field can take `unique` or `index`, not `pk`. Use `model.Decimal` with `tango:"decimal=10:2"` (precision:scale, colon not comma) for money: exact, no floats, never `pk`, `default=` whole numbers only, sum with `Store.SumDecimal`, compare with `Cmp`/`Equal` not `==`. For relationships, use `docs/agents/relationships.md`.

## Store Filtering

- Use `db.Query{Where: []db.Condition{...}}` with `Store.List` for AND conditions on the model's own fields. `Any` adds one OR group; the groups combine with AND. See `examples/api-with-admin/apps/posts/views.go` for a working `Where` (`author_id`) + `Any`/`OpContains` (`q`, across `Title`/`Body`) composition.
- Use `db.OpEq`/`OpNe` on any supported field; `OpGt`/`OpGte`/`OpLt`/`OpLte` only on numeric, `time.Time`, `model.Date` or `model.Decimal` fields. Match `Value` to the field's Go kind. `nil` is invalid; `false`, `0`, and `""` are literal values. Repeating a field permits a range.
- To search for what a person typed, use `db.Contains`, `db.StartsWith` or `db.EndsWith` in a `Filter` (`db.OpContains`, `db.OpStartsWith`, `db.OpEndsWith` in `Where` and `Any`), on string fields. The text is literal and case is ignored, so do not escape `%` or `_` and do not lower-case it. It is one phrase: to match every word, split it and join the words with `db.And`, and leave `Filter` nil when there are none.
- `db.OpLike` accepts SQL wildcard patterns on string fields, for a pattern you write yourself. `Store.Count(ctx, meta, query)` counts matching rows without pagination. See `admin/list.go` for the `Any` + `OpContains` + `Count` composition, and `docs/guides/persistence-crud-and-raw-sql.md` for dialect differences.
- Use `Query.Filter` (`db.Cond`, `db.And`, `db.Or`, `db.Not`) for nested groups, `db.In(field, slice)` for a list of values (nil or empty matches nothing; at most 1,000 values), and `db.IsNull`/`db.IsNotNull` for unset foreign keys. `Store.First(ctx, meta, query, &row)` reads one row (primary-key order by default, `db.ErrNotFound` when none); `Store.Exists` answers yes or no.
- For joins, cross-model filtering, or non-PK `Get` semantics, use `Store.Query`/`QueryRow` with explicit SQL.
- Don't compare a `time.Time` or `model.Date` with its zero value. A zero time or zero date is stored as `NULL` and is rejected as a query value with `ErrInvalidQuery`; use `db.IsNull("PublishedAt")` or `db.IsNotNull("PublishedAt")` to find unset or set rows.
- Don't filter an unset foreign key with `OwnerID = 0` or `OwnerID IN (0, 3)`: it is stored as `NULL`, so unset rows never match; use `db.IsNull("OwnerID")`, or `db.Or(db.In("OwnerID", ids), db.IsNull("OwnerID"))` for assigned IDs plus unset rows. Don't read one row with `List` and `Limit: 1` when `First` says it; `First` orders by primary key, so for an unordered lookup name a unique column.

## Check

- Compare with `examples/api-with-admin/apps/posts/models.go`.
- Then continue with `docs/agents/migrations.md` so the table exists.
- Run the shared checklist: `docs/agents/checklist.md`.
