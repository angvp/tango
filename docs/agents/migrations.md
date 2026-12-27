# Agent Recipe: Migrations

Use this after adding or changing models.

Canonical examples: `examples/api-with-admin/migrations/0001_auto.go`, `examples/api-with-admin/migrations/0005_add_admin_staff_and_superuser.go`, and `examples/api-with-admin/migrations/migrations.go`. Human guide: `docs/guides/migrations.md`.

## Do

- Run the project's makemigrations workflow after model changes.
- Inspect the generated migration before applying it.
- Confirm the migration's `App` and `Name` are correct.
- Confirm generated columns, indexes, uniqueness, and foreign-key references match the Go structs.
- Apply migrations through the project's migrate workflow only after review.
- When `tango check`, `-migrate`, `-tango-dump-models`, `tango makemigrations` or the status output reports `conflicting migration names`, renumber one of the conflicting migrations (rename its file and `Name` to the next free number in its app), then run `tango makemigrations` and `tango check` again. Renumber only a migration that no database has applied. The conflict text names the migrations involved.

Typical project commands:

```sh
go run . -tango-dump-models
tango makemigrations
go run . -migrate
```

Use the actual project workflow if it wraps these commands differently.

- A composite index or unique tuple makes `CreateCompositeIndex`, `DropCompositeIndex` and `RenameCompositeIndex` steps. Never hand-write a `DropColumn` on a column a multi-column index holds: it is refused; drop the index first. A new unique tuple is checked against existing rows before any DDL.

- Changing `notnull`, `default=` or an explicit index name makes `AlterColumnNotNull`, `AlterColumnDefault` or `RenameIndex` steps. Adding `notnull` fails at apply time if a row holds `NULL`, and a new `notnull` field on an existing table needs `default=`. See [exact-schema changes](../guides/migrations.md#exact-schema-changes).
- To change rows, such as merging duplicates before a unique key, run `tango makemigrations --data app.name` and write the function in the file it creates. Use SQL on the given `tx` only: no models, no schema change, no commit. It is the only step of its migration and must have a lower number than the schema change that needs it. The name cannot end in `_test` or in a platform such as `_windows`. See [changing rows](../guides/migrations.md#changing-rows).
- `tango migrate down` rolls back the most recently applied migration, and refuses an irreversible one.

## Don't

- Do not hand-edit generated migration files unless the change is intentional and reviewed.
- Do not leave an accidental migration diff after exploratory model changes.
- Do not assume `makemigrations` applied anything; generation and application are separate steps.
- When a field or model was renamed, pass `--rename app.Model.Field=NewField` or `--rename app.Model=NewModel` so its data is kept; never `--allow-drop` it. Name a renamed model's fields by the model's old name.
- The only type changes generated are widenings (`integer`→`real`/`text`, `real`→`text`, `boolean`→`integer`/`text`, `varchar(n)`→`text` or a larger `varchar`, removing `int4` or `naive`) and string narrowings (`text`→`varchar(n)` or a smaller `varchar`). A narrowing checks the data first and fails without changing anything if a value is too long: shorten that data, then migrate again. A narrowing-only migration is reversible; any widening makes the migration irreversible. For any other change, add a new field, copy the data, then rename and drop, rather than editing the generated migration.
- Do not look for a way around a `conflicting migration names` error. There is no bypass flag, environment variable or option, and `-migrate` refuses by design. Do not delete a migration file that another branch registers, do not edit `tango_migrations`, and do not hand-edit `migrations.go` to hide a duplicate. Renumber one migration.
- Do not pass `--allow-drop` to get past a refused run unless the model or field really should be deleted with its data; each `--allow-drop` names exactly one `app.Model` or `app.Model.Field`.

## Check

- Compare migration structure with `examples/api-with-admin/migrations/`.
- Run the shared checklist: `docs/agents/checklist.md`.
