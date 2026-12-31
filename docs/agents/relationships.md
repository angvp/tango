# Agent Recipe: Relationships and Foreign Keys

Use this when one model should reference another model.

Canonical example: `examples/api-with-admin/apps/posts/models.go` references `examples/api-with-admin/apps/authors/models.go`. Human guide: `docs/guides/relationships-and-admin-foreign-keys.md`.

## Do

- Add an integer foreign-key field on the referencing model.
- Tag it with `tango:"fk=TargetModel"`, where `TargetModel` is the Go type name of the registered target model.
- Register both models before running checks/migrations.
- Regenerate migrations and confirm the FK reference appears as expected.
- Register both models with admin when the admin should render a select widget and quick-create affordance.
- Set `admin.Options{Label: "FieldName"}` on the related model when the FK select should show a friendly label.

Tiny shape:

```go
type Book struct {
    ID       int64 `tango:"pk"`
    AuthorID int64 `tango:"fk=Author"`
}
```

To read related rows in the same request, add a relation field next to the foreign key. It is not a column and needs no migration:

```go
type Post struct {
    ID       int64   `tango:"pk"`
    AuthorID int64   `tango:"fk=Author"`
    Author   *Author `tango:"belongs_to=AuthorID" json:"author,omitempty"`
}
```

- Use `belongs_to=FK` on a pointer to a named struct for the one related row, and `has_many=FK` on a slice of named structs for the children. `FK` is the foreign key field, on the owner for `belongs_to` and on the child for `has_many`.
- Load with `db.Query{Preload: []string{"Author"}}` on `Store.List` or `Store.First`. Use dotted names such as `"Comments.Author"` for nested levels, up to three segments and twenty distinct reads per query.
- Narrow or order preloaded children with `PreloadQuery: map[string]db.Query{"Comments": {Where: ..., OrderBy: ...}}`. It takes `has_many` relations that `Preload` names or implies, and only `Where`, `Any`, `Filter` and `OrderBy`.
- Choose rows by a related row with `db.Has("Author", db.Cond("Active", db.OpEq, true))` in `Query.Filter`, and rows without one with `db.Not(db.Has("Comments"))`. It works in `Count`, `Exists`, `Sum` and `GroupBy` too. Index the foreign key.
- Search by words across related tables with one `db.Or(db.Contains("Title", word), db.Has("Author", db.Contains("Name", word)))` per word, joined with `db.And`. Leave `Filter` nil when there are no words, and limit the number of words and the length at the request: the filter holds at most `db.MaxFilterNodes`. The guide has the recipe.
- Never read related rows in a loop over a list: that is a query per row.
- For a count next to each row of a page, use `Store.GroupBy(ctx, commentMeta, "PostID", "", query)` with `db.In("PostID", ids)` in `query.Filter`, then fill the rows from a map of `Group.Key` to `Group.Count`. A row with no children has no group: show 0. A list of the whole table leaves `db.In` out, since it takes at most `db.MaxInValues` keys.
- Use `Store.Related` and `Store.RelatedMany` for batch reads into a caller-owned map, when the related rows are wanted apart from the parent rows.
- `Query.Preload` and `db.Has` need a `Store` that has called `UseModels`. `Related` and `RelatedMany` work on any store.

Canonical relation declarations: `examples/api-with-admin/apps/posts/models.go` (author) and `examples/board/apps/posts/models.go` (account and comments). Read path: `examples/api-with-admin/apps/posts/views.go` (`Preload: []string{"Author"}`), and `listRecent` in `examples/board/apps/posts/views.go` (`PreloadQuery` and `db.Has` on children). `listPosts` in the first one filters by the author's name with `db.Has`.

## Don't

- Do not use an unregistered target model name.
- Do not assume FK fields automatically create custom joins or serializers.
- For "total per foreign key" (tickets sold per event) use `Store.Sum` and `Store.GroupBy` with a `Query`, which respects soft delete; a filter by a related row is `db.Has`; anything else that needs a join is `Store.Query`.
- Do not bypass `db.Store` referential checks unless raw SQL is genuinely needed.
- Do not write a relation field. `Create` and `Update` ignore it; set the foreign key instead.
- Do not combine `belongs_to` or `has_many` with another `tango` option: `Register` refuses it with `model.ErrInvalidRelation`. Do not give a key a named type that differs from the primary key type, such as `type AuthorID int64` for an `int64` key: the startup check refuses it with `model.ErrInvalidRelation`.
- Do not expect lazy loading. A relation is loaded only when a query names it.
- Do not expect `db.Has` to change what `Preload` loads. To return posts with an approved comment and only those comments, put the condition in both.
- Do not expect `Count` or `Exists` to load relations, and do not put `Limit`, `Offset` or `Preload` on `Store.RelatedMany`; it refuses them.
- Do not treat a nil `has_many` slice as "no children". A nil slice means the relation was not requested; a loaded relation with no children is an empty slice.
- Do not use a dotted `Preload` path on SQLite where other writers must not wait: the nested read holds a shared lock and blocks writers for its duration.

## Check

- Compare `Post.AuthorID` in `examples/api-with-admin/apps/posts/models.go`.
- Compare the related `Author` admin label in `examples/api-with-admin/apps/authors/app.go`.
- Compare the `Preload` read in `examples/api-with-admin/apps/posts/views.go` and the batch read and the count per post in `examples/board/apps/posts/queries.go`.
- Continue with `docs/agents/migrations.md` after changing relationships.
- Run the shared checklist: `docs/agents/checklist.md`.
