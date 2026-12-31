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
- A `GET` route also [answers `HEAD`](routing-and-reverse-lookup.md#head-requests), without a token. A View registered for `GET` and `POST` must submit on `POST`, never on "not `GET`".
- Any other method must send the same value in the `csrf_token` field or the `X-CSRF-Token` header. A missing cookie, a missing token or a mismatch is a `403` before the view runs. The comparison is constant-time.
- The cookie is `HttpOnly`, `SameSite=Lax`, `Path=/`, lives 12 hours and is `Secure` when the request came over TLS (or a proxy you trust says so, as for every tanGO cookie). Options: `WithCookieName`, `WithPath`, `WithMaxAge`.
- It works before login and with an `accounts` session alike, because it does not look at the session. The token is not tied to a user, so it protects against forged cross-site posts, not against a page that is already compromised by script injection.
- JSON APIs that authenticate with a bearer token need no CSRF token and should not use it.

## Sign the token

An unsigned double-submit token trusts the cookie. A sibling subdomain or a man in the middle on plain HTTP can plant a cookie of its own choosing and then post a form with the same value. `WithSecret` signs the token with HMAC-SHA-256, so a cookie the app did not issue is replaced on the next `GET` and refused on a `POST`. Pass at least 32 random bytes from your config. Rotating the secret makes every outstanding form fail once; the next `GET` repairs it.

When the app has a `Config.SecretKey` ([configuration](configuration.md#environment-and-secret-key)), pass it instead and let the framework derive the signing key:

```go
protect := tango.Use(csrf.Protect(csrf.WithMasterKey(config.SecretKey)))
```

`WithMasterKey` signs with a subkey derived for CSRF from the master key, so the master itself never signs anything and a value signed for another purpose does not verify here. With no key configured it changes nothing and the token stays unsigned, so the option is safe to pass unconditionally. Give `Checker` the same option. Tokens already in browsers stop being accepted when you first set a key; each user's next `GET` issues a signed one.

The `accounts` and `admin` login forms sign their own pre-session cookies the same way, with no option: set `SecretKey` and they do.

## Multipart forms

The middleware does not read a multipart body (it could be a large upload). A form that uploads a file puts the token field first and lets `storage.ReadForm` check it before reading any file:

```go
form, err := storage.ReadForm(store, ctx.Request(), storage.FormOptions{
	TokenField: csrf.FieldName,
	CheckToken: csrf.Checker(ctx.Request(), csrf.WithSecret(secret)),
	// ...
})
```

The [`forms`](forms.md#files) package does this for you with `forms.WithCSRF`.

The middleware refuses a multipart `POST` that has no `X-CSRF-Token` header, so for those routes give `Protect` a `csrf.Exempt` that returns true for the upload path, and let `ReadForm` do the check. `Protect` still issues the cookie on the `GET`.

## Check where the request came from

The token proves the form came from your page. `csrf.WithOriginCheck` adds the browser's own statement of where a request came from, as a second check on every unsafe request, before the token:

```go
csrf.Protect(csrf.WithSecret(secret), csrf.WithOriginCheck("https://app.example.com"))
```

- `Sec-Fetch-Site: same-origin` passes. `cross-site` and `same-site` are refused, so a sibling subdomain cannot post to you.
- Without that header, an `Origin` that is your own scheme and host passes, and any other, `Origin: null` included, is refused.
- A request with neither header passes this check and still needs the token. That is `curl` and a server-to-server client: a browser attacker cannot take the headers off.
- An origin you list passes whatever `Sec-Fetch-Site` says: a single-page app on `https://app.example.com` posting to `https://api.example.com` is `same-site`, and listing it is how it gets in. List each as `scheme://host` or `scheme://host:port`; a malformed entry (`*`, no scheme, a path) makes `Protect` panic when it is built, so a typo cannot quietly leave an origin untrusted.
- Behind a proxy that rewrites the host or ends TLS, the site's own origin as the server sees it is not the one the browser sent. Current browsers send `Sec-Fetch-Site: same-origin` and pass regardless; for the others, list your public origin.
- A request it refuses is a `403` with `"cross-origin request refused"` (`code: invalid_origin` in the JSON body), and `OnFailure` runs for it as for a bad token. `Exempt` skips the check along with the token. `GET` and the other safe methods are never checked: a link from another site must work.

It is off by default, so an existing host changes nothing until it asks. `accounts` and the admin take the same check as an option of their own, `accounts.WithOriginCheck` and `admin.WithOriginCheck`, because they keep their own tokens.

## Webhooks

A payment provider's webhook has no cookie. Exempt it, and authenticate it by its signature:

```go
csrf.Protect(csrf.Exempt(func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/webhooks/") }))
```

## Protect a group, exempt a bearer API

Mount `csrf.Protect` on a group with `tango.WithMiddleware`, and exempt the routes that authenticate with a header instead of a cookie:

```go
bearer := func(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, "/api/") &&
		strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
}
registry.Routes().Include("/", urls,
	tango.WithMiddleware(csrf.Protect(csrf.Exempt(bearer))))
```

A cookie-and-form route in the group is refused without its token. A bearer request is not, because a browser never attaches an `Authorization` header on its own, so there is no ambient credential to forge. Exempt on the pair, as above: a path prefix alone would also exempt a browser post to `/api/` that carries cookies.

### How this relates to `auth.DeriveCSRFToken`

`csrf.Protect` is a double-submit cookie: it needs no session and issues its own cookie. `auth.DeriveCSRFToken` and `auth.VerifyCSRFToken` derive a token from a session or login cookie you already have, for a host that renders its own forms (the [application auth guide](application-auth.md) uses them). Both are supported and neither replaces the other; a host that already uses the helpers need not move. Reach for `csrf.Protect` when you want a whole group guarded without writing the form plumbing.

## Not covered

- A custom `403` page: use `csrf.OnFailure`, or set `Config.ErrorPages` to answer browsers with the project's `403.html` or `4xx.html` (see [error pages for browsers](context-and-binding.md#error-pages-for-browsers)).
- A per-form or per-session token, or a server-side token store. The double-submit cookie needs no storage and covers forged cross-site posts; a host that needs single-use tokens keeps its own store.
- `accounts` and the admin keep their own tokens (the admin derives one from the session, `accounts` uses a cookie scoped to `/accounts/`). Moving them would change cookies in use, so they stay apart.
