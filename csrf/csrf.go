// Package csrf protects the HTML forms a host app owns against cross-site
// request forgery, with or without a login.
//
// Protect is a middleware. A safe request (GET, HEAD, OPTIONS, TRACE) gets a
// random token in a cookie, and Token returns it for the template to put in a
// hidden csrf_token field. An unsafe request must send the same token, in that
// field or in the X-CSRF-Token header, or it is refused with 403 before the
// view runs. The check is a double submit: a page on another origin can make
// the browser send the cookie but cannot read it to copy it into the form.
package csrf

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/internal/security"
)

const (
	// FieldName is the form field that carries the token.
	FieldName = "csrf_token"
	// HeaderName is the request header that carries the token for fetch and
	// XHR requests.
	HeaderName = "X-CSRF-Token"

	defaultCookieName = "tango_csrf"
	defaultMaxAge     = 12 * time.Hour
	tokenBytes        = 32
)

type config struct {
	cookieName string
	path       string
	maxAge     time.Duration
	secret     []byte
	exempt     func(*http.Request) bool
	failure    http.Handler
	// checkOrigin turns on the Origin and Sec-Fetch-Site check; trusted
	// holds the origins WithOriginCheck listed, validated by Protect.
	checkOrigin bool
	trusted     []string
}

// Option configures Protect.
type Option func(*config)

// WithCookieName sets the cookie's name. The default is "tango_csrf".
func WithCookieName(name string) Option { return func(c *config) { c.cookieName = name } }

// WithPath scopes the cookie to a path. The default is "/".
func WithPath(path string) Option { return func(c *config) { c.path = path } }

// WithMaxAge sets how long the cookie lives. The default is 12 hours.
func WithMaxAge(d time.Duration) Option { return func(c *config) { c.maxAge = d } }

// WithSecret signs the token with an HMAC-SHA-256 key, so a cookie that
// another page of the site (a sibling subdomain, say) planted is refused
// instead of trusted. Use at least 32 random bytes. Without a secret the
// token is an unsigned random value.
func WithSecret(secret []byte) Option {
	return func(c *config) { c.secret = append([]byte(nil), secret...) }
}

// WithMasterKey signs the token with a key derived from the app's master
// key (tango.Config.SecretKey), under a label of its own, so a cookie another
// page of the site planted is refused. Pass the same option to Checker. An
// empty key changes nothing, so the option is safe to give unconditionally:
// an app with no SecretKey keeps its unsigned tokens. Given with WithSecret,
// the later option wins; an empty key does not undo an earlier WithSecret.
func WithMasterKey(key tango.Secret) Option {
	return func(c *config) {
		if key.Len() > 0 {
			c.secret = security.DeriveKey(key.Bytes(), "csrf")
		}
	}
}

// Exempt skips the check for a request, for a webhook that authenticates
// itself another way. It runs on unsafe requests only.
func Exempt(fn func(*http.Request) bool) Option { return func(c *config) { c.exempt = fn } }

// WithOriginCheck adds a second check on every unsafe request, before the
// token: the browser's own statement of where the request came from. It
// refuses a request that Sec-Fetch-Site calls cross-site or same-site, and one
// whose Origin is neither the site's own scheme and host nor one of trusted,
// "null" included. A request with neither header (curl, a server-to-server
// client) passes this check and still needs the token, and so does a
// same-origin one.
//
// trusted lists origins, each scheme://host or scheme://host:port, that may
// post to this site: a single-page app on another subdomain, or this site's
// own public origin behind a proxy that rewrites the host or terminates TLS.
// A malformed entry makes Protect panic at construction. A request refused
// here gets 403 and the failure handler, like a bad token. Off by default.
func WithOriginCheck(trusted ...string) Option {
	return func(c *config) { c.checkOrigin = true; c.trusted = append(c.trusted, trusted...) }
}

// OnFailure replaces the default 403 response.
func OnFailure(h http.Handler) Option { return func(c *config) { c.failure = h } }

type ctxKey struct{}

// Token returns the request's token, for a hidden csrf_token field. It is
// empty outside a Protect middleware.
func Token(ctx context.Context) string {
	token, _ := ctx.Value(ctxKey{}).(string)
	return token
}

// failureMessage is the default answer to a request that fails the check,
// and originFailureMessage the one for a request the origin check refuses.
const (
	failureMessage       = "invalid or missing CSRF token"
	originFailureMessage = "cross-origin request refused"
)

// refusal is the default 403: the framework's error body when a Config is
// serving it, plain text otherwise.
func refusal(message, code string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tango.WriteError(w, r, &tango.Error{Status: http.StatusForbidden, Message: message, Code: code}) {
			return
		}
		http.Error(w, message, http.StatusForbidden)
	})
}

// Protect returns the middleware.
func Protect(opts ...Option) tango.Middleware {
	cfg := config{cookieName: defaultCookieName, path: "/", maxAge: defaultMaxAge}
	for _, opt := range opts {
		opt(&cfg)
	}
	trusted, err := security.NormalizeOrigins(cfg.trusted)
	if err != nil {
		panic("csrf: WithOriginCheck: " + err.Error())
	}
	cfg.trusted = trusted
	tokenFailure, originFailure := cfg.failure, cfg.failure
	if cfg.failure == nil {
		tokenFailure = refusal(failureMessage, "invalid_csrf_token")
		originFailure = refusal(originFailureMessage, "invalid_origin")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie := cfg.validCookie(r)
			if safeMethod(r.Method) {
				token := cookie
				if token == "" {
					token = cfg.issue(w, r)
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, token)))
				return
			}
			if cfg.exempt != nil && cfg.exempt(r) {
				next.ServeHTTP(w, r)
				return
			}
			if cfg.checkOrigin && !security.OriginAllowed(r, cfg.trusted) {
				originFailure.ServeHTTP(w, r)
				return
			}
			if cookie == "" || !equal(submitted(r), cookie) {
				tokenFailure.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, cookie)))
		})
	}
}

// Checker returns a function that reports whether a value is the request's
// token, for storage.ReadForm's CheckToken. The middleware does not parse a
// multipart body, so a form that uploads a file puts the token field first and
// checks it with this:
//
//	storage.FormOptions{TokenField: csrf.FieldName, CheckToken: csrf.Checker(r)}
//
// Pass the options given to Protect when they change the cookie name or add a
// secret.
func Checker(r *http.Request, opts ...Option) func(string) bool {
	cfg := config{cookieName: defaultCookieName}
	for _, opt := range opts {
		opt(&cfg)
	}
	cookie := cfg.validCookie(r)
	return func(value string) bool { return cookie != "" && equal(value, cookie) }
}

func safeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	}
	return false
}

// submitted is the token an unsafe request sent: the header first, then the
// form field. A multipart body is read only for urlencoded forms here; see
// Checker.
func submitted(r *http.Request) string {
	if v := r.Header.Get(HeaderName); v != "" {
		return v
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		return ""
	}
	return r.PostFormValue(FieldName)
}

func equal(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// validCookie returns the cookie's value when it is present and, with a
// secret, correctly signed; otherwise "".
func (c config) validCookie(r *http.Request) string {
	cookie, err := r.Cookie(c.cookieName)
	if err != nil || cookie.Value == "" {
		return ""
	}
	if len(c.secret) > 0 && !c.verify(cookie.Value) {
		return ""
	}
	return cookie.Value
}

func (c config) issue(w http.ResponseWriter, r *http.Request) string {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		panic("csrf: random source failed: " + err.Error())
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if len(c.secret) > 0 {
		token += "." + c.sign(token)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     c.cookieName,
		Value:    token,
		Path:     c.path,
		MaxAge:   int(c.maxAge.Seconds()),
		HttpOnly: true,
		Secure:   security.IsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	return token
}

func (c config) sign(nonce string) string {
	mac := hmac.New(sha256.New, c.secret)
	mac.Write([]byte(nonce))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (c config) verify(token string) bool {
	nonce, sig, ok := strings.Cut(token, ".")
	return ok && equal(sig, c.sign(nonce))
}
