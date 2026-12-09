# Public page helpers

Three helpers for the pages your own app serves to visitors: static assets with content hashes, links built from route names, and pagination. None of them touches the database or the admin.

## Static assets

`tango.NewAssets` walks an `fs.FS` once at startup and hashes every file. Templates ask it for URLs, and its handler serves both the hashed and the original path.

```go
//go:embed static/*
var staticFiles embed.FS

sub, _ := fs.Sub(staticFiles, "static")
assets, err := tango.NewAssets(sub, tango.AssetBaseURL("/static/"))
// ...
tmpl := template.Must(template.New("page").Funcs(assets.FuncMap()).ParseFS(...))
```

```html
<link rel="stylesheet" href="{{asset_url "site.css"}}" integrity="{{asset_integrity "site.css"}}">
```

- `asset_url "site.css"` gives `/static/site.<hash>.css`. The hashed path is served with `Cache-Control: public, max-age=31536000, immutable`, so a browser never asks again until the file changes and the URL with it. The original path, `/static/site.css`, is served without `immutable`, for the relative `url(...)` references inside a stylesheet.
- A template that names an asset not in the manifest fails to render, so a typo is an error in development, not a broken page in production.
- Mount the handler under the prefix: `registry.Routes().Include("/static/", tango.URLs{tango.Path(http.MethodGet, "/*", assets.View())})`.

### Where templates point and where the server serves

`AssetBaseURL` is where templates point. `AssetMount` is where this server mounts the handler, and it strips that prefix from a request.

- With a local `AssetBaseURL` (`"/static/"`), the mount is the same path and you set nothing else.
- With a full URL, such as a CDN's, the mount defaults to `"/static/"`. Templates emit the CDN's URLs, and the same `Assets` still serves locally, in development or as a fallback. Set `tango.AssetMount("/files/")` when you mount the handler somewhere else.

### A CDN needs `crossorigin`

A cross-origin file with an `integrity` attribute is checked by the browser in CORS mode. Without `crossorigin="anonymous"`, or without an `Access-Control-Allow-Origin` header from the CDN, the browser refuses the file and the page loses its stylesheet or script.

```html
<script src="{{asset_url "app.js"}}" integrity="{{asset_integrity "app.js"}}" crossorigin="anonymous" defer></script>
```

For a local `BaseURL`, `crossorigin` is not needed. `Assets.HashedName` gives the relative hashed path for syncing the files to a bucket.

### Hashes are computed at startup

`NewAssets` reads every file once. With `embed.FS` that is the whole story. With `os.DirFS`, a change to a file is not seen until the process restarts, so restart the server in development. There is no filter: every regular file under the root is hashed, so put source maps and files you do not serve outside the `fs.FS`.

## Links in templates

`tango.URLFunc(reverser)` returns a `template.FuncMap` with a `url` function over `Reverser.Reverse`:

```html
<a href="{{url "catalog:book" "id" .ID}}">{{.Title}}</a>
```

Values are formatted with `fmt.Sprint`. An unknown route name, an odd number of arguments, a key that is not a string or a missing parameter fails the render. The `Reverser` is called at render time, not when the templates are parsed. If you parse templates before the registry exists, pass a small `Reverser` of your own that forwards to the registry once registration is complete, and returns `tango.ErrRegistrationNotComplete` until then.

## Pagination

`tango.Paginate(page, perPage, total)` is a pure helper: it runs no query. It clamps an out-of-range `page` to the last page, so `total == 0` gives one page, and returns `Offset` and `Limit` for your own query plus the state a template needs.

```go
page := tango.Paginate(pageNumber, 20, total)
rows := query(page.Limit, page.Offset)
```

```html
{{range .Page.Links}}
  {{if .Ellipsis}}…{{else if .Current}}<strong>{{.Number}}</strong>{{else}}<a href="?page={{.Number}}">{{.Number}}</a>{{end}}
{{end}}
```

- `Links` is a compact window: the first and last page and two pages either side of the current one, with an ellipsis for each gap. The two-page width is fixed.
- `perPage` must be positive: `Paginate` panics otherwise. Pass a constant, or validate a value that comes from the request first. A `?per_page=0` that reaches it unchecked is a `500`.
- `page` can come straight from the request: any number, including `0` or a negative one, is clamped.
