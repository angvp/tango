package posts

import (
	"context"
	"strings"
	"time"

	"github.com/angvp/tango/accounts"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

// PostSummary is one post plus how many comments it has and the name of
// whoever wrote it. It isn't a registered model — just the shape of one row
// of the list. Byline is the only owner field a reader sees.
type PostSummary struct {
	ID           int64
	Title        string
	CreatedAt    time.Time
	CommentCount int
	Byline       string
}

// Summaries returns every post, newest first, with its comment count and
// byline. The counts are one statement for the whole list, and so are the
// bylines: Related loads each distinct account once, however many posts it
// wrote.
func Summaries(ctx context.Context, store *db.Store, postMeta, commentMeta, accountMeta model.ModelMeta) ([]PostSummary, error) {
	var posts []Post
	if err := store.List(ctx, postMeta, db.Query{OrderBy: []string{"-CreatedAt"}}, &posts); err != nil {
		return nil, err
	}

	// Every post is listed, so every comment is counted. A page of posts
	// would count only its own, with db.In("PostID", ids).
	groups, err := store.GroupBy(ctx, commentMeta, "PostID", "", db.Query{})
	if err != nil {
		return nil, err
	}
	comments := make(map[int64]int, len(groups))
	for _, group := range groups {
		comments[group.Key.(int64)] = int(group.Count)
	}

	owners := make(map[int64]accounts.Account)
	if err := store.Related(ctx, posts, "AccountID", accountMeta, owners); err != nil {
		return nil, err
	}

	summaries := make([]PostSummary, len(posts))
	for i, post := range posts {
		summaries[i] = PostSummary{
			ID:           post.ID,
			Title:        post.Title,
			CreatedAt:    post.CreatedAt,
			CommentCount: comments[post.ID], // 0 for a post with no comments: it has no group
			Byline:       bylineName(owners[post.AccountID].Email),
		}
	}
	return summaries, nil
}

// bylineName is the public name of an account: the part of its email before
// the @. A post with no owner has no byline.
func bylineName(email string) string {
	name, _, _ := strings.Cut(email, "@")
	return name
}
