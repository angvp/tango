# Agent Recipe: Routing and Reverse Lookup

Use this when exposing a View over HTTP, mounting an app, or avoiding hard-coded internal URLs.

Canonical example: `examples/api-with-admin/apps/posts/app.go`. Human guide: `docs/guides/routing-and-reverse-lookup.md`.

## Build

- Write a `tango.View`: `func(ctx *tango.Context) error`.
- Declare each endpoint with `tango.Path(method, pattern, view, opts...)`.
- Mount an app's routes once from `App.Register` with `registry.Routes().Include(prefix, urls)`.
- Use `{name}` path parameters and read them with `ctx.Param("name")`.
- For a JSON route, prefer `tango.JSONPath(method, pattern, fn, opts...)` with one input struct: `path:"id"` and `query:"page"` fields come from the request, the rest from the body. Do not parse them by hand.
- Refuse bad values with `check:"required"`, `min=n`, `max=n`, `oneof=a b` or `email`; an optional body field with rules is a pointer. Keep rules between fields in the function. In other Views, `ctx.BindParams(&in)` reads the same tags.
- Put `path` and `query` tags on fields of the input struct itself, or of a struct it embeds by value. Deeper, in a pointer or list input, or beside a `json` name, they make the route panic when it is declared; move the field instead of removing the tag.
- Guard a typed route with `tango.Guard(guard)` or `jwt.RequireToken()`, not by wrapping `tango.JSONView`.
- Give any URL that another View or template must build a `tango.Name("...")`; resolve it through `Reverser.Reverse`, never by repeating a string literal.

Tiny shape:

```go
var URLs = tango.URLs{
    tango.Path(http.MethodGet, "/books/{id}/", Detail, tango.Name("detail")),
}

func New() tango.App {
    return tango.NewApp("books", func(registry *tango.Registry) error {
        return registry.Routes().Include("/books/", URLs)
    })
}
```

The route name above is `books:detail`, because `Include` namespaces names using its prefix.

## Middleware scope

- `Config.Middleware`: every matched route, or the whole router under `Config.MiddlewareScope = tango.MiddlewareScopeAll`.
- `tango.WithMiddleware(...)` on `Include`: one mounted group.
- `tango.Use(...)` on `Path`: one endpoint.

They compose outer-to-inner: global → group → route → View. Use `docs/agents/middleware.md` for the middleware/View-wrapper distinction.

## HEAD

- A `GET` route answers `HEAD` too: same View, middleware, status and headers, no body. Do not register a `HEAD` route just to make `HEAD` work.
- `ctx.Request().Method` is then `HEAD`. In a View registered for `GET` and `POST`, branch on `POST`; never treat "not `GET`" as a submission, because `csrf.Protect` passes `HEAD` without a token.
- To refuse `HEAD` on one path, register a `HEAD` route that answers `405`; an explicit `HEAD` route always wins. Example: `examples/cache/rates.go`.
- A View that streams must flush its headers; that is what ends it on a `HEAD`.

## Unmatched requests

- A request no route answers by path (404) or by method (405) is an Unmatched request. Route and group middleware never run for it; global middleware does only under `MiddlewareScopeAll`.
- To answer them with your own pages, set `Config.NotFound` and `Config.MethodNotAllowed` to Views. They work under either scope; tanGO sets the custom 405's `Allow` header. Under `MiddlewareScopeRoutes` they run without global middleware, so a global `Recoverer` doesn't protect them.

## Don't

- Do not import or expose Chi types.
- Do not mount routes from `init` or by scanning directories.
- Do not use raw request paths as route names; name the route and reverse it when another part of the app owns the link.
- Do not expect router-generated 404/405 responses to run route or group middleware, or global middleware outside `MiddlewareScopeAll`.
- Do not read route parameters in global middleware under `MiddlewareScopeAll`; the route hasn't been dispatched yet.

## Check

- Confirm every `Include` returns its error from `Register`.
- Exercise a path parameter and reverse every named route used by the app.
- Run `docs/agents/checklist.md`.
