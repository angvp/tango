// Package accounts is tanGO's first-party, optional, installable reusable
// app: a ready-made HTML email/password register/login/logout flow, built
// by composing github.com/angvp/tango/auth's primitives rather than adding
// to them. auth stays primitive, unopinionated machinery; accounts is the
// batteries-included convenience layer on top for a project that wants a
// conventional account system without hand-rolling one. Installing it is
// optional and purely additive — a project with custom identity needs
// keeps using auth primitives directly and simply doesn't install this
// package. See docs/guides/accounts.md.
package accounts

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/angvp/tango"
	"github.com/angvp/tango/auth"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/originguard"
	"github.com/angvp/tango/internal/security"
	"github.com/angvp/tango/tasks"
)

// registerRateLimitAttempts and registerRateLimitWindow bound how many
// failed registration attempts a single source IP may make before being
// throttled — the same shape as admin's login limiter, promoted to
// internal/security so both apps share one implementation.
const (
	registerRateLimitAttempts = 5
	registerRateLimitWindow   = time.Minute
)

// createdLimitAccounts and createdLimitWindow are how many accounts one
// client may create, unless WithRegistrationLimit says otherwise.
const (
	createdLimitAccounts = 10
	createdLimitWindow   = time.Hour
)

// Option configures accounts.New.
type Option func(*accountsConfig)

// accountsConfig holds accounts.New's optional configuration.
type accountsConfig struct {
	signupDisabled    bool
	sessionDuration   time.Duration
	sessionCookieName string
	mail              *MailConfig
	tasks             bool
	taskOptions       []tasks.KindOption
	json              *JSONConfig
	now               func() time.Time
	outboxCapacity    int
	trustedProxies    []*net.IPNet
	// passwordCost is the bcrypt cost for new hashes; costSet tells an
	// unset cost from an explicit one so 0 is refused, not defaulted.
	passwordCost int
	costSet      bool
	// createdLimit and createdWindow are WithRegistrationLimit's.
	createdLimit  int
	createdWindow time.Duration
	// originCheck and trustedOrigins are WithOriginCheck's.
	originCheck    bool
	trustedOrigins []string
	// clientKey names the client behind a request for the failed-attempt
	// limiters; New sets it from trustedProxies after the options run.
	clientKey func(*http.Request) string
}

// WithTrustedProxies tells the failed-attempt limiters of login,
// registration, password reset and verification resend which reverse proxies
// sit in front of the application. Without it they count per connection
// address and never read a forwarded header, which is right for a direct
// deployment. Behind a proxy that address is the proxy's, so every user would
// share one limit. Naming the proxy's network here makes them use the client
// address the proxy saw: the rightmost X-Forwarded-For entry outside these
// networks, and only for a request whose connection comes from one of them.
// A header from any other peer is ignored.
func WithTrustedProxies(proxies ...*net.IPNet) Option {
	return func(c *accountsConfig) { c.trustedProxies = append(c.trustedProxies, proxies...) }
}

// WithRegistrationLimit sets how many accounts one client may create within
// window, through the HTML form and the JSON endpoint together. The default is
// 10 an hour. One more is answered 429 with a Retry-After. Attempts that
// create nothing have their own limit and do not count here. n and window must
// be positive, or registering the app fails.
//
// The count is per client address, in memory and per process. Behind a proxy,
// tell tanGO who the client is with WithTrustedProxies or
// tango.ClientIPFromHeader, or every visitor shares one count.
func WithRegistrationLimit(n int, window time.Duration) Option {
	return func(c *accountsConfig) { c.createdLimit, c.createdWindow = n, window }
}

// WithSignupDisabled opts an installation out of self-service registration.
// /accounts/register/ stays mounted and responds with a clear
// closed-registration message — never a bare 404 — while /accounts/login/
// remains fully available. Signup is enabled by default.
func WithSignupDisabled() Option {
	return func(c *accountsConfig) { c.signupDisabled = true }
}

// WithSessionDuration sets how long a created AccountSession stays valid,
// overriding the default (30 days — deliberately longer than admin's fixed
// 24-hour session, since public-user and operator expectations differ).
func WithSessionDuration(d time.Duration) Option {
	return func(c *accountsConfig) { c.sessionDuration = d }
}

// WithPasswordCost sets the bcrypt cost accounts hashes new passwords with,
// at registration and at a password reset. A login that verifies a hash
// made with a lower cost then stores a new one at this cost, so raising it
// strengthens every active account without a forced reset. The cost must be
// within bcrypt.MinCost..bcrypt.MaxCost or registering the app fails; the
// default is bcrypt.DefaultCost. Raise it when a login's time allows: every
// step of the cost doubles the time of each hash and verification.
func WithPasswordCost(cost int) Option {
	return func(c *accountsConfig) { c.passwordCost, c.costSet = cost, true }
}

// WithOriginCheck refuses a cross-origin post to any accounts form, whatever
// its token: a request the browser marks cross-site or same-site, or whose
// Origin is neither the site's own nor one of trusted, gets a 403 before the
// view runs. A request with neither header (curl) passes and still needs its
// token. It covers register, login, logout, password reset and email
// verification; the bearer-only JSON endpoints are not checked, since they
// carry no cookie to forge. trusted lists origins (scheme://host[:port]) that
// may post here, such as a site's own public origin behind a TLS-terminating
// proxy; a malformed entry fails registering the app. Off by default. See
// csrf.WithOriginCheck for the rules.
func WithOriginCheck(trusted ...string) Option {
	return func(c *accountsConfig) {
		c.originCheck = true
		c.trustedOrigins = append(c.trustedOrigins, trusted...)
	}
}

// cost is the bcrypt cost to hash with.
func (c accountsConfig) cost() int {
	if !c.costSet {
		return bcrypt.DefaultCost
	}
	return c.passwordCost
}

// WithSessionCookieName overrides the session cookie's name, which
// defaults to "tango_account_session".
func WithSessionCookieName(name string) Option {
	return func(c *accountsConfig) { c.sessionCookieName = name }
}

// New constructs the accounts application. opts configures optional
// accounts-wide behavior; accounts.New(store) with no options is the
// baseline this milestone establishes and stays valid as later options are
// added.
func New(store *db.Store, opts ...Option) tango.App {
	cfg := accountsConfig{
		sessionDuration:   defaultSessionDuration,
		sessionCookieName: DefaultSessionCookieName,
		now:               time.Now,
		outboxCapacity:    defaultOutboxCapacity,
		createdLimit:      createdLimitAccounts,
		createdWindow:     createdLimitWindow,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	cfg.clientKey = security.ClientKey(cfg.trustedProxies)

	return tango.NewApp("accounts", func(registry *tango.Registry) error {
		registry.SetStore(store)

		if err := registry.Models().Register(Account{}); err != nil {
			return err
		}
		if err := registry.Models().Register(AccountSession{}); err != nil {
			return err
		}
		if err := registry.Models().Register(AccountToken{}); err != nil {
			return err
		}

		if cfg.costSet && (cfg.passwordCost < bcrypt.MinCost || cfg.passwordCost > bcrypt.MaxCost) {
			return fmt.Errorf("accounts: WithPasswordCost(%d): %w (bcrypt allows %d to %d)", cfg.passwordCost, auth.ErrInvalidPasswordCost, bcrypt.MinCost, bcrypt.MaxCost)
		}

		if cfg.createdLimit <= 0 || cfg.createdWindow <= 0 {
			return fmt.Errorf("accounts: WithRegistrationLimit(%d, %v): both must be positive", cfg.createdLimit, cfg.createdWindow)
		}

		if cfg.tasks && cfg.mail == nil {
			return errors.New("accounts: WithTasks needs WithMail")
		}
		var m *mailer
		if cfg.mail != nil {
			var err error
			if m, err = newMailer(registry, store, cfg); err != nil {
				return err
			}
		}

		if cfg.json != nil {
			if err := cfg.json.validate(cfg.mail != nil); err != nil {
				return err
			}
		}

		registration := registerLimits{
			failed:  security.NewRateLimiter(registerRateLimitAttempts, registerRateLimitWindow),
			created: security.NewRateLimiter(cfg.createdLimit, cfg.createdWindow),
		}
		loginLimiter := security.NewRateLimiter(loginRateLimitAttempts, loginRateLimitWindow)
		routes := tango.URLs{
			tango.Path(http.MethodGet, "/accounts/register/", registerView(store, cfg, registration, m), hiddenPage),
			tango.Path(http.MethodPost, "/accounts/register/", registerView(store, cfg, registration, m), hiddenPage),
			tango.Path(http.MethodGet, "/accounts/login/", loginView(store, cfg, loginLimiter), hiddenPage),
			tango.Path(http.MethodPost, "/accounts/login/", loginView(store, cfg, loginLimiter), hiddenPage),
			tango.Path(http.MethodPost, "/accounts/logout/", logoutView(store, cfg), hiddenPage),
		}
		if m != nil {
			routes = append(routes, m.routes()...)
		}
		if key := registry.SecretKey(); key.Len() > 0 {
			keyed := security.KeyMiddleware(security.DeriveKey(key.Bytes(), "accounts-pre-session"))
			for i := range routes {
				tango.Use(keyed)(&routes[i])
			}
		}
		if cfg.originCheck {
			guard, err := originguard.New(cfg.trustedOrigins)
			if err != nil {
				return fmt.Errorf("accounts: WithOriginCheck: %w", err)
			}
			for i := range routes {
				tango.Use(guard)(&routes[i])
			}
		}
		routes = append(tango.URLs{assetRoute()}, routes...)
		if cfg.json != nil {
			api := &jsonAPI{store: store, cfg: cfg, auth: cfg.json.Auth, mail: m, loginLimiter: loginLimiter, registerLimits: registration}
			routes = append(routes, api.routes()...)
		}

		return registry.Routes().Include("/", routes)
	})
}
