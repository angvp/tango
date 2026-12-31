# Tutorial, part 6: accounts and forms

Continuing from [part 5](05-html-pages.md), this part lets people sign up, log in, and write on the board from the browser. You'll install tanGO's `accounts` app for registration and login, give every post an owner, protect pages behind a login, and handle HTML forms safely with CSRF tokens.

## Install `accounts`

`accounts` is an optional app that ships with tanGO: email-and-password sign-up, login, and logout pages, with sessions stored in the database. Install it in `project/project.go`, before `web` (which will look up its model):

```go
// project/project.go (as of part 6)
InstalledApps: []tango.App{
	posts.New(store),
	accounts.New(store),
	web.New(store),
	admin.New(store),
},
```

(import `"github.com/angvp/tango/accounts"`.) It mounts `/accounts/register/`, `/accounts/login/`, and `/accounts/logout/`, and registers three models: `Account`, `AccountSession`, and `AccountToken`, which holds password-reset and verification links if you turn those on. It deliberately stays separate from the admin's own users: an admin account can't log in to the board, and a board account can't open the admin.

## Give posts an owner

A post now belongs to the account that wrote it — another foreign key, this time pointing at a model from a different app:

```go
// apps/posts/models.go (as of part 6)
type Post struct {
	ID        int64 `tango:"pk"`
	Title     string
	Body      string
	AccountID int64 `tango:"fk=Account,index"`
	CreatedAt time.Time `tango:"created"`
}

type Comment struct {
	ID        int64 `tango:"pk"`
	PostID    int64 `tango:"fk=Post,index"`
	Author    string
	Body      string
	CreatedAt time.Time `tango:"created"`
}
```

## Migrate

```sh
tango makemigrations
tango migrate
```

This writes and applies two migrations: the `accounts` tables, and a new `account_id` column on `post`. The posts you created in earlier parts have no owner, so their `account_id` is `NULL`. tanGO fields are never nil: a `NULL` column reads back as the field's zero value, so those posts load with `AccountID` 0. That's the same "unset" a foreign key has when you leave it at zero, which tanGO also stores as `NULL`. The old posts keep working everywhere; they just don't belong to anyone.

## Show who wrote each post

The front page shows a byline under each title. The byline is one more statement for the whole list, as the comment count is: `Related` takes the posts, reads their `AccountID`, and returns each distinct account once, so ten posts by two people cost one account query, not ten.

```go
package posts

import (
	"time"

	"github.com/angvp/tango/accounts"
)

type Post struct {
	ID        int64 `tango:"pk"`
	Title     string
	Body      string
	AccountID int64 `tango:"fk=Account,index"`
	// Account and Comments are read only with Query.Preload, and are never
	// written. They are not columns, so they need no migration. Their JSON
	// tags are "-": a response shapes them itself, so the password hash
	// cannot leave through a post.
	Account   *accounts.Account `tango:"belongs_to=AccountID" json:"-"`
	Comments  []Comment         `tango:"has_many=PostID" json:"-"`
	CreatedAt time.Time         `tango:"created"`
}

type Comment struct {
	ID        int64 `tango:"pk"`
	PostID    int64 `tango:"fk=Post,index"`
	Author    string
	Body      string
	CreatedAt time.Time `tango:"created"`
}
```

Each owner's name comes from `Summaries`, which now takes the account's metadata too:

```go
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
```

The `Account` and `Comments` fields are relations, not columns, so they need no migration. They are filled only when a query asks for them with `Query.Preload`, and `json:"-"` keeps them out of a post's own JSON. The new `GET /posts/recent/` read asks for both, with a page of at most twenty posts, and shapes the response itself so the account's password hash never leaves the server:

```go
// recentPageSize bounds the recent read to one page.
const recentPageSize = 20

// recentPost is one post of the recent read. Its account carries only the
// public fields: the ID and the byline name, never the email or password hash.
type recentPost struct {
	ID        int64          `json:"id"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	CreatedAt time.Time      `json:"created_at"`
	Account   *publicAccount `json:"account"`
	Comments  []Comment      `json:"comments"`
}

type publicAccount struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// listRecent returns the newest page of posts, each with its account and its
// comments, newest first: three statements for the page, whatever its size.
// With ?commented=true it leaves out posts nobody has commented on.
func listRecent(store *db.Store, postMeta model.ModelMeta) tango.View {
	return func(ctx *tango.Context) error {
		query := db.Query{
			OrderBy: []string{"-CreatedAt", "-ID"},
			Limit:   recentPageSize,
			Preload: []string{"Account", "Comments"},
			PreloadQuery: map[string]db.Query{
				"Comments": {OrderBy: []string{"-CreatedAt", "-ID"}},
			},
		}
		if ctx.Query("commented") == "true" {
			commented := db.Has("Comments")
			query.Filter = &commented
		}
		var recent []Post
		if err := store.List(ctx.Context(), postMeta, query, &recent); err != nil {
			return err
		}
		shaped := make([]recentPost, 0, len(recent))
		for _, post := range recent {
			shaped = append(shaped, recentFrom(post))
		}
		return ctx.JSON(http.StatusOK, shaped)
	}
}

func recentFrom(post Post) recentPost {
	out := recentPost{
		ID:        post.ID,
		Title:     post.Title,
		Body:      post.Body,
		CreatedAt: post.CreatedAt,
		Comments:  post.Comments,
	}
	if post.Account != nil {
		out.Account = &publicAccount{ID: post.Account.ID, Name: bylineName(post.Account.Email)}
	}
	return out
}
```

Three statements serve the page: the posts, their accounts, and their comments. `PreloadQuery` orders the comments, and with `?commented=true` `db.Has` keeps only the posts that have one; neither adds a statement. See [loading related rows](../guides/relationships-and-admin-foreign-keys.md#loading-related-rows). The route is one line in `apps/posts/app.go`:

```go
			tango.Path("GET", "/", listPosts(store, postMeta, commentMeta, accountMeta), tango.Name("list")),
			tango.Path("GET", "/recent/", listRecent(store, postMeta), tango.Name("recent")),
```

The home template prints the byline when there is one. A post with no owner has none.

## Who is posting?

The JSON API's `createPost` can no longer create a post without an owner. For now it uses the same login as the browser: `accounts.CurrentAccountID` reads the session cookie and answers with the logged-in account, or `ok == false` if there isn't one:

```go
// apps/posts/views.go (as of part 6)
func createPost(store *db.Store, meta model.ModelMeta) tango.View {
	return func(ctx *tango.Context) error {
		accountID, ok, err := accounts.CurrentAccountID(ctx, store, accounts.DefaultSessionCookieName)
		if err != nil {
			return err
		}
		if !ok {
			return ctx.JSON(http.StatusUnauthorized, map[string]string{"error": "log in to post"})
		}

		var post Post
		if err := ctx.Bind(&post); err != nil {
			return badRequest(ctx, "invalid JSON body")
		}
		if post.Title == "" {
			return badRequest(ctx, "title is required")
		}
		post.ID = 0                // the database assigns IDs, never the client
		post.AccountID = accountID // the poster is whoever is logged in
		post.CreatedAt = time.Time{} // the store stamps it, never the client
		if err := store.Create(ctx.Context(), meta, &post); err != nil {
			return err
		}
		return ctx.JSON(http.StatusCreated, post)
	}
}
```

(add `"github.com/angvp/tango/accounts"` to the imports in `views.go`.) As before, the owner comes from the server's side of the request, never the JSON body — a client sending `"AccountID": 999` is simply overwritten. Using the browser's session cookie for a JSON endpoint is safe here because `accounts` sets it `SameSite=Lax`, so other sites can't make a visitor's browser send it with a cross-site `POST`. [Part 7](07-api-tokens-and-rate-limits.md) gives the API its own tokens, which is what non-browser clients need.

## Sessions and CSRF in the `web` app

Put the login-related helpers in their own file, `apps/web/session.go`:

```go
// apps/web/session.go
package web

import (
	"net/http"
	"strings"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
	"github.com/angvp/tango/auth"
)

const loginPath = "/accounts/login/"

// requireLogin sends visitors without a valid session to the login page,
// with ?next= pointing back at the page they wanted.
func (p *pages) requireLogin(view tango.View) tango.View {
	return accounts.RequireLogin(p.store, accounts.DefaultSessionCookieName, loginPath, view)
}

// sessionToken is the visitor's session cookie value, or "" without one.
func sessionToken(r *http.Request) string {
	cookie, err := r.Cookie(accounts.DefaultSessionCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// csrfToken is derived from the session token, so it's unique per session
// and can only be produced by someone who holds the session cookie.
func csrfToken(ctx *tango.Context) string {
	if token := sessionToken(ctx.Request()); token != "" {
		return auth.DeriveCSRFToken(token)
	}
	return ""
}

// validCSRF reports whether a form's token belongs to the request's session.
func validCSRF(r *http.Request, token string) bool {
	session := sessionToken(r)
	return session != "" && auth.VerifyCSRFToken(token, session)
}

// displayName shows the part of an email before the @, so pages never
// publish anyone's full address.
func displayName(email string) string {
	name, _, _ := strings.Cut(email, "@")
	return name
}
```

`accounts.RequireLogin` is a **View wrapper**: it takes a view and returns a new one that checks the session first and sends visitors without one to the login page. After logging in, they land back on the page they asked for.

Every form that changes something needs a CSRF token — otherwise another site could post a form to your board, and the visitor's browser would helpfully attach their session cookie. The token here is derived from the session token itself, so it's different for every session, can't be guessed without the cookie, and doesn't need to be stored anywhere. `auth.VerifyCSRFToken` recomputes it and compares.

## Every page knows who's logged in

The `page` struct grows the fields every page needs for a logged-in visitor, plus the page's form, which holds what was typed and its errors when it is shown again. `render` fills in the account, CSRF token, and current path for every page, so no view has to remember to:

```go
// apps/web/views.go
// page is what every template receives.
type page struct {
	Title    string
	Posts    []posts.PostSummary
	Post     posts.Post
	Author   string
	Comments []posts.Comment

	// Set by render on every page.
	Account   *accounts.Account // nil when nobody is logged in
	CSRFToken string
	Path      string

	// The page's form, empty or with what was typed and its errors.
	PostForm    *forms.Form[postInput]
	CommentForm *forms.Form[commentInput]
}

func (p *pages) render(ctx *tango.Context, status int, name string, data page) error {
	account, ok, err := accounts.CurrentAccount(ctx, p.store, accounts.DefaultSessionCookieName)
	if err != nil {
		return err
	}
	if ok {
		data.Account = &account
		data.CSRFToken = csrfToken(ctx)
	}
	data.Path = ctx.Request().URL.Path
	return ctx.HTML(status, p.tmpl, name, data)
}
```

The header in `apps/web/templates/layout.gohtml` now shows who's logged in:

```html
{{define "header"}}<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{with .Title}}{{.}} · {{end}}Board</title>
  <link rel="stylesheet" href="/static/board.css">
</head>
<body>
  <header>
    <a class="brand" href="{{url "home"}}">Board</a>
    <nav>
      {{if .Account}}
        <a href="{{url "new_post"}}">New post</a>
        <form method="post" action="/accounts/logout/">
          <button type="submit">Log out {{.Account.Email}}</button>
        </form>
      {{else}}
        <a href="/accounts/login/?next={{.Path}}">Log in</a>
        <a href="/accounts/register/">Sign up</a>
      {{end}}
    </nav>
  </header>
  <main>
{{end}}

{{define "footer"}}
  </main>
</body>
</html>
{{end}}
```

Logging out is a `POST` (a link that logs you out when an image or crawler fetches it would be a bug), so it's a one-button form. The login link carries `next`, so logging in returns you to the page you were reading.

## Declaring the forms

The experimental [`forms`](../guides/forms.md) package reads a form into a struct and checks it from its tags. The board has two, declared next to `page` in `apps/web/views.go` (import `"github.com/angvp/tango/forms"`):

```go
// apps/web/views.go
type postInput struct {
	Title string `form:"title" check:"required,max=200"`
	Body  string `form:"body"`
}

type commentInput struct {
	Body string `form:"body" check:"required,max=2000"`
}

// Both forms carry the session's CSRF token, which Read checks first.
var (
	postForm = forms.Define[postInput](
		forms.WithToken("csrf_token", validCSRF),
		forms.WithMessages(forms.Messages{"title.required": "Give your post a title."}),
	)
	commentForm = forms.Define[commentInput](
		forms.WithToken("csrf_token", validCSRF),
		forms.WithMessages(forms.Messages{"body.required": "Write something first."}),
	)
)
```

`check` says what each field accepts, and the messages map replaces an English default. `WithToken` makes the form check the session's CSRF token before anything else. A mistake in a tag stops the program when it starts.

## Writing posts

The new-post page is a form, `apps/web/templates/new_post.gohtml`:

```html
{{define "new_post"}}
{{template "header" .}}
<h1>New post</h1>
<form method="post" action="{{url "new_post"}}">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  <label>Title {{.PostForm.Input "title"}}</label>
  {{with .PostForm.Error "title"}}<p id="f-title-err" class="error">{{.}}</p>{{end}}
  <label>Body {{.PostForm.Textarea "body" "rows" 6}}</label>
  {{with .PostForm.Error "body"}}<p id="f-body-err" class="error">{{.}}</p>{{end}}
  <button type="submit">Publish</button>
</form>
{{template "footer" .}}
{{end}}
```

`{{.PostForm.Input "title"}}` writes the whole `<input>`: its name, its type, what was typed, and the limits the struct already gives it. The label and the place of the error stay yours.

Two views serve it: `GET /new/` shows the form, and `POST /new/` handles it. Both are wrapped in `requireLogin`, and the routes list in `apps/web/app.go` now reads:

```go
// apps/web/app.go
return registry.Routes().Include("/", tango.URLs{
	tango.Path("GET", "/", p.home, tango.Name("home")),
	tango.Path("GET", "/p/{id}/", p.post, tango.Name("post")),
	tango.Path("GET", "/new/", p.requireLogin(p.newPost), tango.Name("new_post")),
	tango.Path("POST", "/new/", p.requireLogin(p.createPost)),
	tango.Path("POST", "/p/{id}/comments/", p.requireLogin(p.createComment), tango.Name("add_comment")),
	tango.Path("GET", "/static/*", serveStatic(), tango.Name("static")),
})
```

`Read` checks the CSRF token first, and returns an error only when the request is not this form. When a field is refused, the view renders the same page with the form it got, which holds the messages and what the visitor typed, and a `422` — nobody likes retyping a post. On success it redirects to the new post, using the same reverse lookup the templates use:

```go
// apps/web/views.go (as of part 6)
func (p *pages) newPost(ctx *tango.Context) error {
	return p.render(ctx, http.StatusOK, "new_post", page{Title: "New post", PostForm: postForm.New(postInput{})})
}

func (p *pages) createPost(ctx *tango.Context) error {
	form, err := postForm.Read(ctx)
	if err != nil {
		return err
	}
	if !form.Valid() {
		return p.render(ctx, http.StatusUnprocessableEntity, "new_post", page{Title: "New post", PostForm: form})
	}
	accountID, _, err := accounts.CurrentAccountID(ctx, p.store, accounts.DefaultSessionCookieName)
	if err != nil {
		return err
	}

	post := posts.Post{
		Title:     form.Values.Title,
		Body:      form.Values.Body,
		AccountID: accountID,
	}
	if err := p.store.Create(ctx.Context(), p.postMeta, &post); err != nil {
		return err
	}
	target, err := p.url("post", "id", post.ID)
	if err != nil {
		return err
	}
	return ctx.Redirect(target)
}
```

`form.Values` is the `postInput`, with the spaces around each text removed. Redirecting after a successful `POST` means refreshing the page afterwards doesn't submit the post twice.

## Comments from the browser

The post page shows the author and, for logged-in visitors, a comment form. The new `apps/web/templates/post.gohtml`:

```html
{{define "post"}}
{{template "header" .}}
<article>
  <h1>{{.Post.Title}}</h1>
  <p class="meta">{{with .Author}}by {{.}} · {{end}}{{.Post.CreatedAt.Format "Jan 2, 2006"}}</p>
  <p>{{.Post.Body}}</p>
</article>
<section id="comments">
  <h2>Comments</h2>
  {{range .Comments}}
    <div class="comment"><strong>{{.Author}}</strong> {{.Body}}</div>
  {{else}}
    <p>No comments yet.</p>
  {{end}}
  {{if .Account}}
    <form method="post" action="{{url "add_comment" "id" .Post.ID}}">
      <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
      <label>Add a comment {{.CommentForm.Textarea "body" "rows" 3}}</label>
      {{with .CommentForm.Error "body"}}<p id="f-body-err" class="error">{{.}}</p>{{end}}
      <button type="submit">Comment</button>
    </form>
  {{else}}
    <p><a href="/accounts/login/?next={{.Path}}">Log in</a> to comment.</p>
  {{end}}
</section>
<p><a href="{{url "home"}}">← All posts</a></p>
{{template "footer" .}}
{{end}}
```

The comment view follows the same shape; an empty comment shows the post's page again with a message. The author's name comes from their account, not from a form field:

```go
// apps/web/views.go
func (p *pages) createComment(ctx *tango.Context) error {
	form, err := commentForm.Read(ctx)
	if err != nil {
		return err
	}
	if !form.Valid() {
		return p.showPost(ctx, http.StatusUnprocessableEntity, form)
	}
	postID, err := strconv.ParseInt(ctx.Param("id"), 10, 64)
	if err != nil {
		return p.notFound(ctx)
	}
	account, _, err := accounts.CurrentAccount(ctx, p.store, accounts.DefaultSessionCookieName)
	if err != nil {
		return err
	}
	target, err := p.url("post", "id", postID)
	if err != nil {
		return err
	}

	comment := posts.Comment{
		PostID: postID,
		Author: displayName(account.Email),
		Body:   form.Values.Body,
	}
	err = p.store.Create(ctx.Context(), p.commentMeta, &comment)
	if errors.Is(err, db.ErrInvalidForeignKey) {
		return p.notFound(ctx)
	}
	if err != nil {
		return err
	}
	return ctx.Redirect(target + "#comments")
}
```

`showPost` renders the post's page for both views, with a new comment form or a refused one. It looks up the author's account to show their name. That's a second `store.Get`, on a model registered by another app:

```go
// apps/web/views.go
func (p *pages) post(ctx *tango.Context) error {
	return p.showPost(ctx, http.StatusOK, commentForm.New(commentInput{}))
}

// showPost renders a post's page with a comment form, new or refused.
func (p *pages) showPost(ctx *tango.Context, status int, form *forms.Form[commentInput]) error {
	id, err := strconv.ParseInt(ctx.Param("id"), 10, 64)
	if err != nil {
		return p.notFound(ctx)
	}
	var post posts.Post
	err = p.store.Get(ctx.Context(), p.postMeta, id, &post)
	if errors.Is(err, db.ErrNotFound) {
		return p.notFound(ctx)
	}
	if err != nil {
		return err
	}
	var comments []posts.Comment
	err = p.store.List(ctx.Context(), p.commentMeta, db.Query{
		Where:   []db.Condition{{Field: "PostID", Op: db.OpEq, Value: id}},
		OrderBy: []string{"CreatedAt"},
	}, &comments)
	if err != nil {
		return err
	}

	data := page{Title: post.Title, Post: post, Comments: comments, CommentForm: form}
	if post.AccountID != 0 { // 0 means "no owner": posts created before accounts existed
		var author accounts.Account
		if err := p.store.Get(ctx.Context(), p.accountMeta, post.AccountID, &author); err != nil {
			return err
		}
		data.Author = displayName(author.Email)
	}
	return p.render(ctx, status, "post", data)
}
```

`displayName` shows only the part of the email before the `@`, so the board never publishes anyone's address. Add an `accountMeta model.ModelMeta` field to `pages`, and look it up in `New` next to the other two: `p.accountMeta, _ = registry.Models().Get("Account")`. The new views need `strings`, `time`, and `github.com/angvp/tango/accounts` added to the imports in `views.go`.

## Forgotten passwords (optional)

`accounts` can also email password-reset and verification links, but only once you give it a way to send mail. The board doesn't need that yet. To try it locally without an SMTP server, print the emails to the terminal:

```go
accounts.New(store, accounts.WithMail(accounts.MailConfig{
	Sender:  mail.WriterSender(os.Stdout), // development only: prints live links
	From:    "Board <noreply@localhost>",
	BaseURL: "http://localhost:8000",
}))
```

(import `"github.com/angvp/tango/mail"`.) Then `/accounts/password-reset/` asks for an address, and the link appears in the terminal. In production you'd use `mail.SMTPSenderFromEnv()` and your site's `https://` address instead. See [password reset and email verification](../guides/accounts.md#password-reset-and-email-verification).

## Manage accounts in the admin

`accounts` doesn't register its models with the admin for you. Do it in `web`'s `New`, before the routes (add `github.com/angvp/tango/accounts` and `github.com/angvp/tango/admin` to the imports in `apps/web/app.go`):

```go
// apps/web/app.go
// Accounts are managed from the admin like any other model.
if err := registry.Admin().Register(accounts.Account{}, admin.Options{
	ListDisplay: []string{"Email", "Active", "CreatedAt"},
	Search:      []string{"Email"},
	ReadOnly:    []string{"PasswordHash", "CreatedAt"},
	Label:       "Email",
	Filters:     []string{"Active"},
}); err != nil {
	return err
}
```

`ReadOnly` keeps the password hash out of the edit form, and `Label: "Email"` is what the admin shows wherever an account is referenced — including the owner dropdown on the post form. `Filters: []string{"Active"}` adds a filter above the list, so you can show only inactive accounts. Unticking `Active` on an account in the admin logs it out everywhere immediately: `accounts` checks it on every request, not just at login.

A few lines of CSS for the new header and forms, appended to `apps/web/static/board.css`:

```css
header { display: flex; justify-content: space-between; align-items: center; gap: 1rem; }
header .brand { font-weight: 800; font-size: 1.25rem; text-decoration: none; }
nav { display: flex; gap: 0.75rem; align-items: center; }
nav form { margin: 0; }
label { display: block; margin: 0.75rem 0; }
input, textarea { display: block; width: 100%; font: inherit; padding: 0.4rem; box-sizing: border-box; }
.error { color: #b91c1c; }
```

## Try it

```sh
go run .
```

1. Open `http://localhost:8000/` and click **Sign up**. Registering logs you straight in.
2. Click **New post**, submit it with an empty title to see the error, then publish it properly. You land on your post, marked "by" your name.
3. Add a comment. Log out, and the comment form turns into a "Log in to comment" link.
4. Try the API: `curl -X POST http://localhost:8000/posts/ -d '{"title":"x"}'` now answers `401 {"error":"log in to post"}`.

**Part 7** gives the JSON API its own authentication — tokens that a script or a phone app can send — and puts a rate limit in front of it.

Continue: [Tutorial, part 7: API tokens and rate limits](07-api-tokens-and-rate-limits.md)
