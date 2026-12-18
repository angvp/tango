package tango

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/angvp/tango/db"
)

const defaultAddr = ":8000"

// Config is the minimal application configuration.
type Config struct {
	InstalledApps []App
	Addr          string
	// Environment names the deployment tier: Production, Development,
	// Staging or any name of the app's own. Only Production (compared
	// case-insensitively) turns the production audit of `tango check` on.
	// LoadConfigFromEnv reads TANGO_ENV.
	Environment string
	// SecretKey is the app's master key. Keys for signed cookies are
	// derived from it, one per purpose; it is never printed or logged.
	// LoadConfigFromEnv reads TANGO_SECRET_KEY, its length counted in bytes
	// of text.
	SecretKey  Secret
	Middleware []Middleware
	// MiddlewareScope decides what Middleware wraps: each matched route,
	// or the whole router, Unmatched requests included. The zero value is
	// the framework's default, MiddlewareScopeRoutes.
	MiddlewareScope MiddlewareScope
	// NotFound, if set, answers requests whose path no route matches, in
	// place of the router's plain-text 404. MethodNotAllowed, if set,
	// answers requests whose path a route matches but not their method, in
	// place of the router's empty 405; tanGO sets the Allow header before
	// it runs. Both run like any View (an error gets the generic 500).
	// Under MiddlewareScopeAll they run inside Middleware and are observed
	// as route "(unmatched)"; under MiddlewareScopeRoutes they run outside
	// it and are not observed.
	NotFound         View
	MethodNotAllowed View

	// ErrorPages, if set, turns on HTML error pages for browsers; without
	// it every error response is JSON.
	ErrorPages *ErrorPages
}

// MiddlewareScope is what Config.Middleware wraps.
type MiddlewareScope int

const (
	// MiddlewareScopeDefault is the framework's default scope, currently
	// MiddlewareScopeRoutes. A later release may change the default, with a
	// minor release's notice in the changelog; set a scope explicitly to
	// keep it.
	MiddlewareScopeDefault MiddlewareScope = iota
	// MiddlewareScopeRoutes wraps each matched route. Unmatched requests,
	// which the router answers itself with 404 or 405, pass no global
	// middleware and are neither logged nor counted.
	MiddlewareScopeRoutes
	// MiddlewareScopeAll wraps the whole router, so Unmatched requests pass
	// global middleware too. A request's route is resolved before global
	// middleware runs, from the request as it arrived: an Unmatched request
	// is reported as route "(unmatched)". Middleware that rewrites the method
	// or path so the router dispatches elsewhere is unsupported, and global
	// middleware sees no route parameters: the router hasn't dispatched yet.
	MiddlewareScopeAll
)

// resolve returns the scope s stands for: MiddlewareScopeDefault becomes
// the framework's default.
func (s MiddlewareScope) resolve() (MiddlewareScope, error) {
	switch s {
	case MiddlewareScopeDefault:
		return MiddlewareScopeRoutes, nil
	case MiddlewareScopeRoutes, MiddlewareScopeAll:
		return s, nil
	}
	return 0, fmt.Errorf("tango: unknown MiddlewareScope %d", int(s))
}

// ConfigOption changes how LoadConfigFromEnv reads the environment.
type ConfigOption func(*envConfig)

type envConfig struct {
	portFromEnv bool
}

// WithPortFromEnv makes LoadConfigFromEnv fall back to the PORT variable
// that hosting platforms (Railway, Heroku, Cloud Run, ...) set: the
// address is TANGO_ADDR if set, else ":"+PORT if PORT is set, else :8000.
func WithPortFromEnv() ConfigOption {
	return func(c *envConfig) { c.portFromEnv = true }
}

// LoadConfigFromEnv returns a Config populated from environment variables:
// Environment is TANGO_ENV and SecretKey is TANGO_SECRET_KEY, both unset by
// default. Addr is TANGO_ADDR, defaulting to :8000. WithPortFromEnv adds PORT as a
// fallback before the default.
func LoadConfigFromEnv(opts ...ConfigOption) Config {
	var env envConfig
	for _, opt := range opts {
		opt(&env)
	}
	config := Config{
		Addr: defaultAddr,
	}

	if addr := os.Getenv("TANGO_ADDR"); addr != "" {
		config.Addr = addr
	} else if port := os.Getenv("PORT"); env.portFromEnv && port != "" {
		config.Addr = ":" + port
	}

	config.Environment = strings.TrimSpace(os.Getenv("TANGO_ENV"))
	config.SecretKey = Secret(os.Getenv("TANGO_SECRET_KEY"))

	return config
}

// defaultDBDSN is the database an app opens when TANGO_DB_DSN is unset.
const defaultDBDSN = "sqlite://app.db"

// LoadDBConfigFromEnv parses TANGO_DB_DSN with db.ParseDSN and returns the
// dialect, database/sql driver name, and driver data source name to open
// the app's database with. It defaults to sqlite://app.db when TANGO_DB_DSN is unset.
// The app still imports and registers the driver itself.
//
// It fails when the retired TANGO_DB_DIALECT is set, so a deployment that
// still relies on it stops at startup instead of opening the wrong database.
func LoadDBConfigFromEnv() (db.DSN, error) {
	if os.Getenv("TANGO_DB_DIALECT") != "" {
		return db.DSN{}, errors.New("tango: TANGO_DB_DIALECT was removed; put the scheme in TANGO_DB_DSN (e.g. postgres://…)")
	}
	dsn := os.Getenv("TANGO_DB_DSN")
	if dsn == "" {
		dsn = defaultDBDSN
	}
	parsed, err := db.ParseDSN(dsn)
	if err != nil {
		return db.DSN{}, fmt.Errorf("tango: TANGO_DB_DSN: %w", err)
	}
	return parsed, nil
}

// LoadEnvFile loads simple KEY=VALUE lines from path into the process
// environment without overriding variables that are already set.
func LoadEnvFile(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for lineNumber, rawLine := range strings.Split(string(content), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("tango: %s:%d: expected KEY=VALUE", path, lineNumber+1)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if unquoted, err := strconv.Unquote(value); err == nil {
				value = unquoted
			}
		}
		if os.Getenv(key) == "" {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return nil
}

// BuildRegistry registers Config.InstalledApps into a new Registry.
func BuildRegistry(config Config) (*Registry, error) {
	scope, err := config.MiddlewareScope.resolve()
	if err != nil {
		return nil, err
	}
	pages, err := newErrorPages(config.ErrorPages)
	if err != nil {
		return nil, err
	}
	registry := NewRegistry()
	registry.environment = config.Environment
	registry.secretKey = config.SecretKey
	registry.Routes().setRouterConfig(routerConfig{
		errorPages:       pages,
		middleware:       config.Middleware,
		scope:            scope,
		notFound:         config.NotFound,
		methodNotAllowed: config.MethodNotAllowed,
	})

	for _, app := range config.InstalledApps {
		if err := registry.Register(app); err != nil {
			return nil, err
		}
	}

	return registry, nil
}

// Serve builds and runs config's registry using sqlDB-backed persistence.
// dialect must match whatever dialect sqlDB was opened with — callers that
// also invoke DispatchFlags should pass the same dialect value to both.
//
// Serve blocks forever: it delegates to ServeContext with a background
// context, which never cancels, so there is no caller-triggered shutdown
// path. Callers that want graceful shutdown call ServeContext directly with
// a cancelable context (e.g. one built from signal.NotifyContext).
func Serve(config Config, sqlDB *sql.DB, dialect db.Dialect) error {
	return ServeContext(context.Background(), config, sqlDB, dialect)
}
