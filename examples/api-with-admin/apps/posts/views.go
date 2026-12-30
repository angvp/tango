package posts

import (
	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

func listPosts(store *db.Store, meta model.ModelMeta) tango.View {
	return func(ctx *tango.Context) error {
		query := db.Query{OrderBy: []string{"-CreatedAt"}, Preload: []string{"Author"}}
		var filter listFilter
		if err := ctx.BindParams(&filter); err != nil {
			return err
		}
		if filter.AuthorID != 0 {
			query.Where = []db.Condition{{Field: "AuthorID", Op: db.OpEq, Value: filter.AuthorID}}
		}
		// ?author= filters by a field of the related row: the posts that have
		// an Author with this name. It adds no statement and repeats no post.
		if filter.Author != "" {
			byName := db.Has("Author", db.Cond("Name", db.OpEq, filter.Author))
			query.Filter = &byName
		}
		// ?q= searches Title/Body as one OR group (db.Query.Any), ANDed with
		// the author_id filter above when both are present — the same
		// Where+Any composition admin's own search uses (see admin/list.go).
		if filter.Search != "" {
			pattern := "%" + filter.Search + "%"
			query.Any = []db.Condition{
				{Field: "Title", Op: db.OpLike, Value: pattern},
				{Field: "Body", Op: db.OpLike, Value: pattern},
			}
		}
		var posts []Post
		if err := store.List(ctx.Context(), meta, query, &posts); err != nil {
			return err
		}
		return ctx.JSON(200, posts)
	}
}

func getPost(store *db.Store, meta model.ModelMeta) tango.View {
	return func(ctx *tango.Context) error {
		var post Post
		if err := store.Get(ctx.Context(), meta, ctx.Param("id"), &post); err != nil {
			return err
		}
		return ctx.JSON(200, post)
	}
}

func createPost(store *db.Store, meta model.ModelMeta) tango.View {
	return func(ctx *tango.Context) error {
		var post Post
		if err := ctx.Bind(&post); err != nil {
			return err
		}
		// A relation is read, never written: a client-sent author object is
		// dropped, so the response cannot echo it back.
		post.Author = nil
		if err := store.Create(ctx.Context(), meta, &post); err != nil {
			return err
		}
		return ctx.JSON(201, post)
	}
}
