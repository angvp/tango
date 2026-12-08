# CSRF protection for your own forms

`accounts` and the admin protect their own forms. A form your app owns (a contact form, a checkout, a "my tickets" page) needs the same, and `csrf.Protect` gives it without a login.

```go
import "github.com/angvp/tango/csrf"

protect := tango.Use(csrf.Protect(csrf.WithSecret(secret))) // a route option, or WithMiddleware on a group
```

Add it to the routes that render or receive the form. Then render the token in the template and nothing else changes in the view:

```html
<form method="post" action="/contact/">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  ...
</form>
```

```go
data := pageData{CSRFToken: csrf.Token(ctx.Context())}
```

## What it does

- A `GET`, `HEAD`, `OPTIONS` or `TRACE` request that has no valid cookie gets one: a random 32-byte token, base64url, in `tango_csrf`. `csrf.Token` returns it for the template. It is empty outside the middleware.
- Any other method must send the same value in the `csrf_token` field or the `X-CSRF-Token` header. A missing cookie, a missing token or a mismatch is a `403` before the view runs. The comparison is constant-time.
- The cookie is `HttpOnly`, `SameSite=Lax`, `Path=/`, lives 12 hours and is `Secure` when the request came over TLS (or a proxy you trust says so, as for every tanGO cookie). Options: `WithCookieName`, `WithPath`, `WithMaxAge`.
- It works before login and with an `accounts` session alike, because it does not look at the session. The token is not tied to a user, so it protects against forged cross-site posts, not against a page that is already compromised by script injection.
- JSON APIs that authenticate with a bearer token need no CSRF token and should not use it.

## Sign the token

An unsigned double-submit token trusts the cookie. A sibling subdomain or a man in the middle on plain HTTP can plant a cookie of its own choosing and then post a form with the same value. `WithSecret` signs the token with HMAC-SHA-256, so a cookie the app did not issue is replaced on the next `GET` and refused on a `POST`. Pass at least 32 random bytes from your config. Rotating the secret makes every outstanding form fail once; the next `GET` repairs it.

## Multipart forms

The middleware does not read a multipart body (it could be a large upload). A form that uploads a file puts the token field first and lets `storage.ReadForm` check it before reading any file:

```go
form, err := storage.ReadForm(store, ctx.Request(), storage.FormOptions{
	TokenField: csrf.FieldName,
	CheckToken: csrf.Checker(ctx.Request(), csrf.WithSecret(secret)),
	// ...
})
```

The middleware refuses a multipart `POST` that has no `X-CSRF-Token` header, so for those routes give `Protect` a `csrf.Exempt` that returns true for the upload path, and let `ReadForm` do the check. `Protect` still issues the cookie on the `GET`.

## Webhooks

A payment provider's webhook has no cookie. Exempt it, and authenticate it by its signature:

```go
csrf.Protect(csrf.Exempt(func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/webhooks/") }))
```

## Not covered

- A custom `403` page: use `csrf.OnFailure`, or set `Config.ErrorPages` to answer browsers with the project's `403.html` or `4xx.html` (see [error pages for browsers](context-and-binding.md#error-pages-for-browsers)).
- A per-form or per-session token, or a server-side token store. The double-submit cookie needs no storage and covers forged cross-site posts; a host that needs single-use tokens keeps its own store.
- `accounts` and the admin keep their own tokens (the admin derives one from the session, `accounts` uses a cookie scoped to `/accounts/`). Moving them would change cookies in use, so they stay apart.
