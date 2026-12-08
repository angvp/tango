# Guide: models and tags

Models are plain Go structs — no base class, no embedding, no code generation:

```go
type Post struct {
	ID        int64  `tango:"pk"`
	Title     string `tango:"unique"`
	Body      string
	CreatedAt time.Time `tango:"index"`
}
```

Register one with `registry.Models().Register(Post{})` inside your app's `Register` method.

## Tags

The `tango` struct tag takes a comma-separated list of options:

| Tag | Meaning |
|---|---|
| `pk` | This field is the primary key. Exactly one field must be tagged `pk` — zero or more than one fails `Register` with a clear error. There is no `ID`-name auto-detection: tanGO never guesses. |
| `unique` | A unique constraint. Enforced at the database level once a migration adds it (see the [migrations guide](migrations.md)'s `AlterColumnUnique` step). |
| `index` | A database index, created via the `CreateIndex` migration step. Put it on foreign keys (`fk=Category,index`) you filter or join on: a foreign key is not indexed unless you say so, and an unindexed one makes those queries scan the table. |
| `varchar=n` | A bounded string: at most `n` characters, `n` from 1 to 10,485,760. Only on a `string` field. See [bounded strings](#bounded-strings). |
| `text` | An explicit unbounded string, the same as a bare `string` field. Only on a `string` field; it cannot be combined with `varchar=n`. |
| `json` | A string that holds JSON text, checked whenever the model is written. Only on a `string` field; it cannot be combined with `varchar=n`, `text`, `pk`, `fk`, `unique` or `index`. See [JSON fields](#json-fields). |
| `int4` | A 4-byte integer column (`INTEGER`; `SERIAL` for the primary key on PostgreSQL). Only on a signed integer field. A foreign key and the key it references must both be `int4` or neither. See [exact schema](#exact-schema). |
| `naive` | A timestamp without time zone (`TIMESTAMP` on PostgreSQL). Only on a `time.Time` field. |
| `notnull` | `NOT NULL`. Not on a primary key, which is always `NOT NULL`. |
| `default=v` | A column default: a string, `true`/`false`, or a base-10 integer, whichever fits the field. Not on a primary key or a foreign key, and no backslash or NUL in a string. |
| `created`, `updated` | A `time.Time` field tanGO fills: `created` once, when the row is created, and `updated` on every `Store.Create` and `Store.Update`. See [created and updated timestamps](#created-and-updated-timestamps). |
| `deleted` | A `time.Time` field that marks the row as soft-deleted: `Store.Delete` sets it instead of removing the row, and every read leaves marked rows out. See [soft delete](#soft-delete). |
| `unique=name`, `index=name` | The same as `unique` and `index`, with an explicit index name instead of `uniq_<table>_<column>` or `idx_<table>_<column>`. `[A-Za-z_][A-Za-z0-9_]*`, at most 63 bytes, unique across the schema. |
| `belongs_to=Field` | A relation field: a pointer to a named struct, holding the one related row that the owner's foreign key `Field` points at. It is not a column, and it is the field's only tango option. Loaded by `Query.Preload` or `Store.Related`. See [loading related rows](relationships-and-admin-foreign-keys.md#loading-related-rows). |
| `has_many=Field` | A relation field: a slice of named structs, holding the children whose foreign key `Field` refers back to this model. It is not a column, and it is the field's only tango option. Loaded by `Query.Preload` or `Store.RelatedMany`. See [loading related rows](relationships-and-admin-foreign-keys.md#loading-related-rows). |

Combine them: `tango:"pk,unique"` is valid, though redundant (a primary key is already unique).

## Created and updated timestamps

Tag a `time.Time` field `created` and another `updated`, and tanGO keeps them for you:

```go
type Post struct {
	ID        int64 `tango:"pk"`
	Title     string
	CreatedAt time.Time `tango:"created"`
	UpdatedAt time.Time `tango:"updated"`
}
```

- `Store.Create` sets both to the same instant. A value you set yourself on either field is kept, which is how you import old rows.
- `Store.Update` sets `updated` to the current time every time, whatever the struct holds. It never writes the `created` column, so a struct built from scratch cannot erase it.
- After either call the struct holds the stored values.
- The instant is UTC, truncated to microseconds. `Store.UseClock` replaces the clock, so a test can make the values exact.
- The admin shows both fields read-only on edit and leaves them out of the create form, so a row made there has them too.
- The column gets a database default of the current UTC time, so a raw `INSERT` that leaves them out is stamped too. Adding a tag to a model you have already migrated makes `tango makemigrations` write one `AlterColumnDefault` step for each tagged field; the next run writes nothing. The step only sets the default: rows that already exist keep their `NULL`, and a backfill is yours to write.
- A model has at most one `created` and one `updated` field, each only on a `time.Time`, never on a primary key, never both on one field, and never with `default=`. `Register` fails, naming the field, otherwise.
- A raw `UPDATE` does not touch `updated`. See [limits](../limitations.md#created-and-updated-limits).

## Soft delete

Tag one `time.Time` field `deleted`, and `Store.Delete` marks the row instead of removing it:

```go
type Post struct {
	ID        int64 `tango:"pk"`
	Title     string
	DeletedAt time.Time `tango:"deleted"`
}
```

- The field holds the instant of the delete in UTC, and `NULL` while the row is live. `Register` fails, naming the field, for any other type, a second `deleted` field, a field that also carries `created`, `updated` or `pk`, a `notnull` field, or `default=`.
- `Get`, `List`, `First`, `Exists`, `Count`, `Related`, `RelatedMany` and `Preload` leave marked rows out. `Query.Deleted` asks for `db.IncludeDeleted` or `db.OnlyDeleted`. See [persistence](persistence-crud-and-raw-sql.md#soft-delete).
- The tag changes no column and adds no default, so adding it to a migrated model generates no migration. Put an index on the column on a large table: every read now filters on it, and `tango:"index"` on the field is good practice.
- A marked row keeps its unique values, so a new row cannot reuse them. Purge the old one with `Store.HardDelete` first. See [limits](../limitations.md#soft-delete-limits).
- The admin shows the field read-only, and its changelist lists live rows only.

## Exact schema

`int4`, `naive`, `notnull`, `default=` and named indexes let a migration describe a database that already exists, such as one an earlier tool created with `SERIAL` keys and `timestamp without time zone` columns, without changing it. They are opt-in: a model that uses none of them generates exactly what it did before.

A tag that uses any of them is parsed strictly: an unrecognized part, a doubled comma, or an option given twice fails `Register` with `model.ErrInvalidFieldTag`. A tag that uses none keeps the older rule that an unknown key is ignored.

A migration made with them needs tango v0.10.0 or later to apply. See the [migrations guide](migrations.md#exact-schema-changes) for changing them on a table that exists.

## Composite indexes and unique tuples

An index or a unique constraint over two or more fields is declared when the model is registered, not in a tag, because a tag describes one field:

```go
registry.Models().Register(Comment{},
    model.Index("PostID", "CreatedAt"),             // an ordinary index
    model.Unique("PostID", "Author").Named("uniq_comment_once"), // illustrative only
)
```

The unique line is a syntax illustration: whether a pair of columns must be unique is your application's rule, and tanGO adds none to its own models.

- **Fields are Go field names**, at least two, in the order you list them. The order is the index's column order, so `("PostID", "CreatedAt")` serves queries on `PostID` alone and on both, and `("CreatedAt", "PostID")` is a different index. A foreign key may be a member; a relation field, an unknown field, a repeated field and the primary key may not.
- **Names.** Without `Named`, the index is `idx_<table>_<columns>` (`uniq_<table>_<columns>` for a unique tuple), joined by `_`. A derived name longer than 63 bytes is refused, never shortened: give the index a name with `Named`, which must match `[A-Za-z_][A-Za-z0-9_]*` and be at most 63 bytes. A name that another index in the schema already uses, derived or explicit, in any letter case, is refused.
- **Refusals.** `Register` fails with `model.ErrInvalidIndex` for fewer than two fields, a repeated, unknown, relation or primary-key field, a bad name, a nil option, or the same ordered tuple declared twice. `tango check` and `tango makemigrations` also refuse, with the same error, a name that collides across the schema, and an ordinary index declared over a tuple that is already unique. A tuple in the reverse order, or a prefix of another index, is a different index and is allowed.
- **Metadata.** `ModelMeta.Indexes` lists them in declaration order as `IndexMeta{Fields, Unique, Name}`; `Name` is empty when the name is derived.
- **No query API.** An index changes how fast a query runs, not what you can ask: there is no hint and no `Query` field for it.
- **Text columns.** MySQL cannot index an unbounded `TEXT` column, so a text member is changed to `VARCHAR(255)` first, as for a single-column `index`. A key over several long columns can still exceed MySQL's 3072-byte key limit; the error names the table, the index and the columns and suggests `varchar=n` on the text fields.

### NULL in a unique tuple

A unique tuple does not compare `NULL` as a value, so rows with a `NULL` in any member never collide, on every database tanGO supports:

| Database | Two rows `(1, NULL)` and `(1, NULL)` | Notes |
|---|---|---|
| SQLite | both accepted | |
| PostgreSQL | both accepted | PostgreSQL 15 has `NULLS NOT DISTINCT`; tanGO does not use it |
| MySQL | both accepted | |

If a member can be `NULL` and you need "at most one", make the field `notnull` or give it a default, so the database sees a value.

Applying a migration that adds a unique tuple to a table that already has rows first counts the groups of rows that repeat the tuple (rows with a `NULL` member are not counted). If there are any, the migration stops before any change and says how many groups and one row's primary key, never the repeated values. See [composite indexes in migrations](migrations.md#composite-indexes).

## Bounded strings

A bare `string` field is `text`: any length, today and in every later release. Add `varchar=n` when the field has a real maximum, such as a title or a slug:

<!-- snippet: bounded-strings -->
```go
type Headline struct {
	ID    int64  `tango:"pk"`
	Title string `tango:"varchar=200"`
	Slug  string `tango:"varchar=80,unique"`
	Body  string `tango:"text"`
}
```

What the limit means:

- **Registration**: a malformed tag fails `Register` with `model.ErrInvalidFieldTag`, naming the model and field: `varchar` with no value, `varchar=0`, a negative or non-numeric value, a value above 10,485,760, `varchar` together with `text`, a repeated tag, or either tag on a field that is not a `string`. `FieldMeta.MaxLength` is the limit, or `0` for an unbounded field.
- **Counting**: the limit counts characters as runes, the way PostgreSQL counts `VARCHAR(n)`. `é` is one rune, an emoji is one rune, a letter followed by a combining accent is two, and each byte of invalid UTF-8 counts as one. The `maxlength` attribute the admin renders counts UTF-16 units instead, so the server is the authority.
- **Enforcement**: `Store.Create` and `Store.Update` check every bounded field before any SQL runs and return a `*db.ValueTooLongError` (matching `db.ErrValueTooLong`) carrying the model, field, limit and length. An empty string and a string of exactly `n` runes are valid. The migration creates the column as `VARCHAR(n)` on both databases and adds no `CHECK` constraint: PostgreSQL enforces the length itself, SQLite does not, so on SQLite the Go check is the only guarantee. MySQL enforces it too, in strict mode. Raw SQL (`Query`, `QueryRow`, or your own `*sql.DB`) is outside it.
- **Changing it later**: see [changing a field's type](migrations.md#changing-a-fields-type). Adding or lowering a limit checks the existing data first and never truncates it.

## JSON fields

Add `json` to a `string` field that holds a JSON document, such as a user's preferences:

<!-- snippet: json-field -->
```go
type Settings struct {
	ID    int64  `tango:"pk"`
	Owner string `tango:"varchar=60"`
	Prefs string `tango:"json"`
}
```

What it means:

- **Still text.** The column is ordinary `TEXT` on SQLite and PostgreSQL (`LONGTEXT` on MySQL), and the field is a Go `string` you read and write yourself (`json.Unmarshal([]byte(s.Prefs), &v)`). The text is stored exactly as given: no reformatting, no key reordering, no duplicate-key collapsing. tanGO does not query inside it, index it or check it against a schema.
- **Registration**: `tango:"json"` sets `FieldMeta.JSON`. `json` on a field that is not a `string`, repeated, given a value, or combined with `varchar=n`, `text`, `pk`, `fk`, `unique` or `index` fails `Register` with `model.ErrInvalidFieldTag`. A unique or indexed JSON field would compare text while looking like it compares JSON, so those are refused.
- **Empty and `null`**: the empty string is the unset value and is valid; it is stored as an empty string (a `NULL` written by other means reads back as the empty string too). Whitespace-only text is not valid JSON and is refused. The text `null` is valid JSON, is stored as those four characters and is different from unset. Any single JSON value is accepted: an object, array, string, number, `true`, `false` or `null`.
- **Enforcement**: `Store.Create` and `Store.Update` check every JSON field before any SQL runs and return a `*db.InvalidJSONError` (matching `db.ErrInvalidJSON`) with the model, field and the position of the problem. The error never contains the submitted text, so it is safe to log and to show to a client. The admin, the shell and the JSON accounts API handle it for you.
- **Reads are not checked.** `Get` and `List` return whatever is stored, so a row written by raw SQL, or before the tag existed, can still be opened and repaired. Raw SQL (`Query`, `QueryRow`, or your own `*sql.DB`) is outside the guarantee.
- **Adding the tag to an existing field** changes no column, so it generates no migration and does not look at the rows already stored. Invalid rows stay as they are, and saving one fails until it is fixed. To find them, list the table and check each value; this works the same on both databases:

<!-- snippet: json-field-audit -->
```go
func invalidSettings(ctx context.Context, store *db.Store, meta model.ModelMeta) ([]int64, error) {
	var rows []Settings
	if err := store.List(ctx, meta, db.Query{OrderBy: []string{"ID"}}, &rows); err != nil {
		return nil, err
	}
	var bad []int64
	for _, row := range rows {
		if row.Prefs != "" && !json.Valid([]byte(row.Prefs)) {
			bad = append(bad, row.ID)
		}
	}
	return bad, nil
}
```

  For a large table, page through it with `Limit` and `Offset`. There is no SQL one-liner here because the two databases do not share a JSON-validity function.
- In the admin, a JSON field gets the [JSON editor](admin-registration.md#json-fields) by default.

## Supported field kinds

- `string`, `bool`
- All signed and unsigned integer kinds (`int`, `int8`...`int64`, `uint`...`uint64`)
- `float32`, `float64`
- `time.Time`, a datetime (`TIMESTAMP`, `TIMESTAMPTZ` or `DATETIME(6)`)
- `model.Date`, a calendar date with no time of day and no zone (`DATE`)
- `model.Decimal`, an exact fixed-point number up to 18 digits (`NUMERIC(p,s)` or `DECIMAL(p,s)`); see [money and exact decimals](#money-and-exact-decimals)

A `model.Date` field takes the `unique` and `index` tags. It cannot take `pk`: registration fails with `ErrInvalidFieldTag`, because a zero date is stored as `NULL`. A zero `model.Date` and a zero `time.Time` are both stored as `NULL`, so several unset values do not conflict under a unique constraint. Build dates with `model.NewDate`, `model.MustDate` or `model.ParseDate`; `model.DateOf(t)` takes the calendar date `t` shows in its own location, and returns `ErrInvalidDate` for a year outside 0001 through 9999.

Anything else — including an embedded/anonymous struct field — fails `Register` with a clear error identifying the offending field. Foreign keys are supported with `fk=Model`, and relation fields with `belongs_to=Field` and `has_many=Field`; see [relationships](relationships-and-admin-foreign-keys.md). Joins are written as raw SQL with `Store.Query` or `Store.QueryRow`.

## Money and exact decimals

Use `model.Decimal` for money and any other exact fractional number. It is a fixed-point value, an `int64` of digits and a scale, so it never passes through `float64`, which cannot hold 0.10. The field declares its size with `decimal=precision:scale`:

```go
type Ticket struct {
	ID       int64         `tango:"pk"`
	Price    model.Decimal `tango:"decimal=10:2,notnull,default=0"`
	Currency string        `tango:"varchar=3,notnull,default=CAD"`
}
```

The separator is a colon because a comma already ends a tag option. `decimal=10:2` is a `NUMERIC(10,2)` column on SQLite and PostgreSQL and `DECIMAL(10,2)` on MySQL. The precision is 1 through 18 digits, and the scale is 0 through the precision. A `model.Decimal` field with no `decimal=` tag fails `Register`.

- **Building values.** `model.ParseDecimal("12.50")`, `model.MustDecimal`, `model.NewDecimal(1250, 2)`. Input is plain digits with an optional sign and point: no exponent, separators or currency symbol.
- **Arithmetic is exact or an error.** `Add`, `Sub` and `MulInt` keep every digit and return `ErrInvalidDecimal` on overflow. `Rescale(n)` changes the scale only when no digit is lost; `Round(n)` rounds half away from zero, the usual rule for prices. Multiply before you round: `price.MulInt(qty)`, then `Round`.
- **Compare with `Cmp` and `Equal`, not `==`.** `1.5` and `1.50` are the same amount but differ as Go structs.
- **Writes are checked.** Create and Update refuse a value the column cannot hold exactly (too many places or too many digits) with `db.ErrDecimalOutOfRange`, the same on every dialect, before any SQL. A value is written at the column's scale.
- **Reads and queries.** `Where` takes a `model.Decimal` with `=`, `!=`, `<`, `<=`, `>` and `>=`, and `OrderBy` sorts by value. `Store.SumDecimal` and the sum in `Store.GroupBy` (`Group.DecimalSum`) add the column exactly; `Store.Sum` refuses a decimal field and points to `SumDecimal`.
- **JSON, forms and OpenAPI.** A Decimal is a JSON string (`"12.50"`); a JSON number is also accepted on input. The admin shows a text input and refuses a blank amount (a cleared box never saves as 0), the changelist shows the value, and the OpenAPI schema is a string with a pattern. In the shell, pass a decimal as a string.
- **Defaults.** `default=` takes a whole number (`default=0`); set fractional values in code.
- **No primary key.** A `model.Decimal` cannot be `pk`.
- **Changing the size.** Change the tag and run `makemigrations`. More places and more whole digits (`10:2` to `12:4`) is a widening that keeps every value; the migration cannot be rolled back. Fewer places or fewer whole digits (`10:2` to `8:1`, or `10:2` to `10:4`) is a narrowing: before any DDL, the migration reads every value and fails, naming a row, if one would lose a digit. The database never rounds a value. A narrowing rolls back. A decimal column never changes to or from another type. To change it, add a new field, copy the values with your database's own tools, then remove the old field, each step as its own migration.

SQLite keeps a NUMERIC value that is not a whole number as a 64-bit float, which is exact only to 15 digits. On SQLite a migration therefore refuses a decimal column wider than 15 digits (`db.MaxSQLiteDecimalPrecision`), and `Store.Create` and `Store.Update` refuse a value with more than 15 digits with `db.ErrDecimalOutOfRange`, also for a column you created by hand, so SQLite never rounds an amount. `SumDecimal` and `GroupBy` add whole units at the column's scale there, so a sum is exact however large it grows. PostgreSQL and MySQL are exact for the full 18 digits. Every typed read returns a decimal at its column's scale, so `0.10` reads back as `0.10` on every dialect.

Integer minor units (an `int64` of cents) remain a good choice when you only add, subtract and compare whole units: they sum in SQL with `Store.Sum`. The tradeoff is converting at the edge and keeping the exponent (JPY has none, KWD has three) in one place. Keep the currency in its own field next to either representation, and never add amounts of different currencies.

To show a Decimal with a currency in the changelist, add a synthetic column with `Options.Display`:

```go
admin.Options{
	ListDisplay: []string{"ID", "Price"},
	Display: map[string]admin.DisplayFunc{
		"Price": func(_ context.Context, row any) admin.Display {
			t := row.(*Ticket)
			return admin.Display{Text: t.Price.String() + " " + t.Currency}
		},
	},
}
```

## Naming

`ModelMeta.Name` is the Go type's name exactly as declared (`"Post"`, not `"post"`) — this is the key you pass to `registry.Models().Get(name)` and the value that appears in `tango_migrations.app`-adjacent bookkeeping. Table and column names are a separate, automatic derivation: `db.ColumnName` lowercases and snake_cases both (`Post` → `post` table, `CreatedAt` → `created_at` column). You never see or configure this mapping directly — it's applied consistently by `db.Store` and the migration generator.

## Model ownership (`ModelMeta.App`)

A model is recorded as owned by whichever app's `Register` was running when `Models().Register` was called — set automatically by `Registry.RunRegistration` before each app's `Register` runs. This is what lets `tango makemigrations` group changes by app and write one migration file per app; you never set it yourself.
