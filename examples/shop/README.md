# Shop

A small product catalog that shows three things a model can opt into:

- **`model.Decimal` for money.** `Price` is `tango:"decimal=10:2"`, a `NUMERIC(10,2)` column on SQLite and PostgreSQL and `DECIMAL(10,2)` on MySQL. It never passes through a float: the API sends and receives it as a JSON string, `Store.SumDecimal` adds it exactly, and a price the column cannot hold (`1.005`, or more than 10 digits) is refused with `db.ErrDecimalOutOfRange`, which the `POST` route answers with `422`. See [money and exact decimals](../../docs/guides/models-and-tags.md#money-and-exact-decimals).
- **`created` and `updated` timestamps.** `CreatedAt` and `UpdatedAt` are filled by `Store.Create` and `Store.Update` in UTC, so no handler sets them and the admin form leaves them out until the row is stored.
- **Soft delete.** `DeletedAt` is tagged `deleted`, so `Store.Delete` marks the row, lists and sums leave it out, and the admin offers a trash view with Restore. See [models and tags](../../docs/guides/models-and-tags.md).

## Run locally

```sh
git clone https://github.com/angvp/tango
cd tango/examples/shop
go run . -check
go run . -migrate
go run . -tango-admin-create=admin
go run .
```

Try the JSON API:

```sh
curl -X POST http://localhost:8000/api/products/ \
  -H 'Content-Type: application/json' \
  -d '{"Name":"Cake","Price":"19.99"}'

curl -X POST http://localhost:8000/api/products/ \
  -H 'Content-Type: application/json' \
  -d '{"Name":"Tea","Price":"0.10"}'

curl http://localhost:8000/api/products/
curl http://localhost:8000/api/products/total/   # {"total":"20.09"}
```

`TANGO_DB_DSN` picks the database and defaults to `sqlite://app.db`. To use PostgreSQL or MySQL, import that database's driver in `main.go` and set the DSN; the migrations are the same.

## Tests

`go test ./...` runs against SQLite. Set `TANGO_TEST_DSN` (for example `postgres://user:pass@localhost:5432/db` or `mysql://user:pass@localhost:3306/db`) to run the same tests against another database.
