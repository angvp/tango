# Guide: `Context` responses and request binding

Every `View` is `func(*tango.Context) error`. `Context` wraps one request/response pair.

## Reading the request

- **`Param(name string) string`** — a named path parameter (from the route pattern's `{name}` placeholders), or `""` if absent.
- **`Query(name string) string`** — a named URL query parameter, or `""` if absent.
- **`Bind(dst any) error`** — decodes the request body as JSON into `dst`. A malformed body (a JSON syntax or type error, or an end-of-input error — `io.EOF` or `io.ErrUnexpectedEOF` — anywhere in the error chain, from the decoder, a custom `UnmarshalJSON`, or the body reader) returns an error matching `tango.ErrInvalidBody`; returned unhandled from a View, it is answered `400`. There is no other content-type support (form values, multipart); read `ctx.Request()` directly for that.

## Writing the response

- **`JSON(status int, payload any) error`** — sets `Content-Type: application/json`, writes `status`, and JSON-encodes `payload`.
- **`Redirect(url string) error`** — writes an HTTP redirect (`302 Found`) to `url`.
- **`HTML(status int, tmpl *template.Template, name string, data any) error`** — renders `tmpl`'s named template `name` (via `tmpl.ExecuteTemplate`) against `data` and writes it as `text/html; charset=utf-8`. The render is buffered: nothing reaches the response unless execution fully succeeds, so a template error comes back as an ordinary returned `error` — the same fixed-500 path any other view's error takes — rather than a response that already committed a status code followed by a truncated or malformed body.

## Server-rendered HTML apps

`HTML` has no opinion on where templates come from or how they're parsed — that's ordinary Go, not a tanGO concern. A typical shape: embed templates once at package init, parse them into one `*template.Template`, and call `ctx.HTML` per request with whichever named template that request needs:

```go
//go:embed templates/*.gohtml
var templatesFS embed.FS

var tmpl = template.Must(template.ParseFS(templatesFS, "templates/*.gohtml"))

func bookDetail(store *db.Store, meta model.ModelMeta) tango.View {
	return func(ctx *tango.Context) error {
		var book Book
		if err := store.Get(ctx.Context(), meta, ctx.Param("id"), &book); err != nil {
			return err
		}
		return ctx.HTML(http.StatusOK, tmpl, "book_detail", book)
	}
}
```

A shared base layout composes the same way any `html/template` set does — a `{{define "layout"}}...{{end}}` template that other defined templates invoke via `{{template "layout" .}}`, all parsed together into the one `*template.Template` passed to every `ctx.HTML` call.

## Answering with a status

A View that returns an error answers `500` with `{"error": "internal error"}` and logs the error. To answer with another status, return a status error, `*tango.Error`:

```go
book, err := store.Get(ctx.Context(), bookMeta, id)
if errors.Is(err, db.ErrNotFound) {
	return &tango.Error{Status: http.StatusNotFound, Message: "no such book"}
}
```

The client reads the Error body: `{"error": "no such book"}`. Its members:

- `error` is `Message`, or the status text (`"Not Found"`) when `Message` is empty. Write it for the client: it is sent as is.
- `code` is `Code` when set: a stable token a client can branch on, such as `"out_of_stock"`.
- `fields` is `Fields` when set: a map from a field's name to its message, for a form or a JSON body the client can correct.

`Err` is the cause. It is logged with the request's View-error event and never sent, so a database message or a file path stays on the server. A `5xx` is logged at error level and a `4xx` at info, each with the status in a `status` attribute.

tanGO looks for a status error anywhere in the returned error's chain, so `fmt.Errorf("load: %w", statusErr)` works; the outermost one wins. A `Status` outside 400-599 answers `500`. Any other error keeps the generic `500`.

### Error pages for browsers

Error responses are JSON by default. Set `Config.ErrorPages` to answer browsers with an HTML page instead:

```go
//go:embed errors/*.html
var errorTemplates embed.FS

sub, _ := fs.Sub(errorTemplates, "errors")
config := tango.Config{
	InstalledApps: apps,
	ErrorPages:    &tango.ErrorPages{Templates: sub},
}
```

- A request gets the page when its `Accept` header takes `text/html` and does not prefer `application/json`. A browser's navigation does; `fetch`, `curl` and API clients get the Error body as before.
- The page for a status is `<status>.html` (such as `404.html`), else `4xx.html` or `5xx.html`, else a minimal built-in page with no script or style, which the strict [content security policy](content-security-policy.md) allows as is. `&tango.ErrorPages{}` uses the built-in page for every status. Set `TemplateSet` to reuse the site's shared `*template.Template` layout, and `Data` to supply per-request template data (the built-in fallback page always receives `ErrorPageData`). `TemplateSet` and `Templates` are searched together and the most specific name wins whichever holds it: a `404.html` in `Templates` beats a `4xx.html` in `TemplateSet`, and at the same name `TemplateSet` goes first.
- A template receives `tango.ErrorPageData`: `Status`, `StatusText`, `Message`, `Code`, `Fields`, and the response's CSP `Nonce` for an inline style or script. It never receives the cause.
- Templates are parsed by `BuildRegistry`, so a broken one fails start-up. A template that fails while rendering falls back to the built-in page.
- Pages cover the errors a View returns (status errors, the generic `500`, and the request-body `400` and `413`), an Unmatched `404` or `405` when `Config.NotFound` or `MethodNotAllowed` is unset (codes `not_found` and `method_not_allowed`, the `405` keeping its `Allow` header), the `csrf` failure `403` when `OnFailure` is unset (code `invalid_csrf_token`), and the `ratelimit` `429` when no `LimitedHandler` is set (code `rate_limited`, keeping `Retry-After`). A host's own handlers win. The `413` that `MaxBodySize` answers before the View and the `500` `Recoverer` answers for a panic are pages too. The admin keeps its own pages.
- Your own middleware can answer the same way with `tango.WriteError(w, r, &tango.Error{...})`: it writes the page or the Error body and reports `true` when `ErrorPages` is set, and writes nothing and reports `false` otherwise.

### Store errors

`tango.StoreError(err)` turns the `Store` errors a client can cause into status errors, with the `Store`'s error as the cause:

| `Store` error | Status | `code` | `fields` |
|---|---|---|---|
| `db.ErrNotFound` | 404 | `not_found` | |
| `*db.ValueTooLongError` | 422 | `value_too_long` | the field |
| `*db.InvalidJSONError` | 422 | `invalid_json` | the field |
| `*db.DecimalRangeError` | 422 | `decimal_out_of_range` | the field |
| `db.ErrInvalidForeignKey` | 422 | `invalid_foreign_key` | |
| a unique-constraint violation | 409 | `unique` | |
| `db.ErrHasDependents` | 409 | `has_dependents` | |

A field is named by its Go name, as the `Store` reports it. A unique violation names no field, because the databases do not report its columns the same way. Every other error, a lost connection, a deadlock or a lock timeout among them, comes back unchanged and answers the generic `500`. `nil` stays `nil`.

```go
if err := store.Create(ctx.Context(), bookMeta, &book); err != nil {
	return tango.StoreError(err)
}
```

A View that returns a `Store` error without `StoreError` answers `500`, as before.

## Typed JSON routes

`tango.JSONPath` declares a JSON route from a function that takes the decoded body and returns the response value:

```go
type NewBook struct {
	Title string `json:"title"`
}

func createBook(store *db.Store, meta model.ModelMeta) func(*tango.Context, NewBook) (Book, error) {
	return func(ctx *tango.Context, in NewBook) (Book, error) {
		if in.Title == "" {
			return Book{}, &tango.Error{Status: http.StatusUnprocessableEntity, Message: "title is required", Fields: map[string]string{"title": "required"}}
		}
		book := Book{Title: in.Title}
		return book, store.Create(ctx.Context(), meta, &book)
	}
}

var urls = tango.URLs{
	tango.JSONPath(http.MethodPost, "/books/", createBook(store, bookMeta), tango.SuccessStatus(http.StatusCreated), tango.Name("create")),
}
```

- The body is bound into `In` with `Bind`, so a malformed body answers the usual `400`. When `In` is `struct{}`, the body is not read: use it for a `GET`.
- `Out` is written as JSON with `200`, or the status from `tango.SuccessStatus(n)` (200-299). `204` writes no body.
- An error from the function is answered like any View error, so a [status error](#answering-with-a-status) chooses the status.
- `tango.Strict()` refuses a body with a member `In` does not have: `400` with `{"error": "invalid request body", "code": "invalid_body"}`. Without it, unknown members are ignored, as with `Bind`.
- Unless the route's `tango.Doc` sets them, the [OpenAPI](openapi.md) request body comes from `In` and the response from `Out` at the success status.

`tango.JSONView(fn, opts...)` is the same View without the route, for wrapping, such as `jwt.Require(tango.JSONView(me))`. It takes only `SuccessStatus` and `Strict`; route options go on `Path`.

## Escape hatches

- **`Request() *http.Request`** and **`ResponseWriter() http.ResponseWriter`** — the raw request/response pair, for anything the helpers above don't cover (custom headers, streaming, cookies).
- **`Context() context.Context`** — the wrapped request's standard `context.Context` (for cancellation, deadlines, and passing to `db.Store` methods, which all take a `context.Context` as their first argument). Note `*tango.Context` itself does **not** implement `context.Context` — call `ctx.Context()` explicitly wherever a `context.Context` is expected.

```go
func createPost(store *db.Store, meta model.ModelMeta) tango.View {
	return func(ctx *tango.Context) error {
		var post Post
		if err := ctx.Bind(&post); err != nil {
			return err
		}
		if err := store.Create(ctx.Context(), meta, &post); err != nil {
			return err
		}
		return ctx.JSON(201, post)
	}
}
```
