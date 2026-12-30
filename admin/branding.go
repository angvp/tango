package admin

import (
	"net"

	"github.com/angvp/tango"
)

// Branding lets an app replace admin's generic sidebar title with its own
// name and logo — the only two named customization slots admin exposes
// beyond field-level Widgets. This surface is best-effort, not a stable
// contract, and grants no access to any other part of admin's
// layout/template.
type Branding struct {
	// Name replaces the sidebar's generic "tanGO Admin" title when set.
	Name string
	// LogoURL replaces the sidebar's generic brand mark with an <img> when
	// set — typically a URL the app already serves via its own embed.FS
	// route.
	LogoURL string
}

// Option configures admin.New.
type Option func(*adminConfig)

type adminConfig struct {
	branding       Branding
	middleware     []tango.Middleware
	trustedProxies []*net.IPNet
	dashboard      DashboardConfig
	// originCheck and trustedOrigins are WithOriginCheck's.
	originCheck    bool
	trustedOrigins []string
	// history is WithHistory's.
	history bool
	// path is WithPath's, and pathSet whether it was given at all.
	path    string
	pathSet bool
}

// WithBranding sets the admin's brand name and logo. Omitting it — calling
// admin.New(store) with no options, as before this existed — leaves the
// sidebar showing tanGO's generic default, unchanged.
func WithBranding(b Branding) Option {
	return func(c *adminConfig) { c.branding = b }
}

// WithOriginCheck refuses a cross-origin post to any admin route, whatever
// its token: a request the browser marks cross-site or same-site, or whose
// Origin is neither the site's own nor one of trusted, gets a 403 before the
// view runs. It covers the login, every form, delete and bulk delete, the
// preferences and the pages a host mounts with RegisterPage; a GET is never
// checked, so a link from another site still loads. A request with neither
// header (curl) passes and still needs its token. trusted lists origins
// (scheme://host[:port]) that may post here, such as the public origin
// behind a TLS-terminating proxy; a malformed entry fails registering the
// admin. Off by default. See csrf.WithOriginCheck for the rules.
func WithOriginCheck(trusted ...string) Option {
	return func(c *adminConfig) {
		c.originCheck = true
		c.trustedOrigins = append(c.trustedOrigins, trusted...)
	}
}

// WithMiddleware wraps every admin route with host-provided Middleware.
// It is scoped to the admin's own route group; global
// tango.Config.Middleware still wraps outside it.
func WithMiddleware(middleware ...tango.Middleware) Option {
	return func(c *adminConfig) {
		c.middleware = append(c.middleware, middleware...)
	}
}

// WithTrustedProxies tells the login limiter which reverse proxies sit in
// front of the application. Without it the limiter counts failed logins per
// connection address and never reads a forwarded header, which is right for
// a direct deployment. Behind a proxy that address is the proxy's, so every
// user would share one limit. Naming the proxy's network here makes the
// limiter use the client address the proxy saw: the rightmost
// X-Forwarded-For entry outside these networks, and only for a request whose
// connection comes from one of them. A header from any other peer is
// ignored. This affects the login limiter and nothing else.
func WithTrustedProxies(proxies ...*net.IPNet) Option {
	return func(c *adminConfig) { c.trustedProxies = append(c.trustedProxies, proxies...) }
}
