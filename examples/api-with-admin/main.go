// Command api-with-admin is a JSON API and the admin over one set of
// models: authors (admin only) and posts (admin and a JSON API), linked by
// a foreign key.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/observability"
	"github.com/angvp/tango/openapi"
	"github.com/angvp/tango/openapi/swaggerui"

	"api-with-admin/apps/authors"
	"api-with-admin/apps/home"
	"api-with-admin/apps/locale"
	"api-with-admin/apps/posts"
	"api-with-admin/migrations"

	_ "modernc.org/sqlite"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dsn, err := tango.LoadDBConfigFromEnv()
	if err != nil {
		return err
	}
	sqlDB, err := sql.Open(dsn.Driver, dsn.Source)
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	store := db.NewStore(sqlDB, dsn.Dialect)
	// The dashboard's activity numbers come from this Window, which also
	// receives every framework metric; Multi would fan out to an exporter too.
	window := observability.NewWindow()
	config := appConfig(store, sqlDB, dsn.Dialect, window)

	if handled, err := admin.HandleCLI(context.Background(), store, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled || err != nil {
		return err
	}
	if handled, err := tango.DispatchFlags(config, sqlDB, dsn.Dialect, migrations.Migrations); handled || err != nil {
		return err
	}

	// Ctrl-C or SIGTERM cancels ctx, and ServeContext shuts down gracefully.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Println("listening on", config.Addr)
	return tango.ServeContext(ctx, config, sqlDB, dsn.Dialect,
		tango.WithRecorder(observability.Multi(window)))
}

// appConfig is the whole application; the tests build the same one.
func appConfig(store *db.Store, sqlDB *sql.DB, dialect db.Dialect, window *observability.Window) tango.Config {
	// The address is TANGO_ADDR, else the PORT hosting platforms set, else :8000.
	config := tango.LoadConfigFromEnv(tango.WithPortFromEnv())
	// The status provider needs the finished config (tango.Status checks
	// registration), so it reads it through this closure.
	var finished tango.Config
	dashboard := admin.DashboardConfig{
		Status:   dashboardStatus(func() tango.Config { return finished }, sqlDB, dialect),
		Activity: window,
	}
	// ADMIN_PATH serves the admin somewhere else than /admin/, the path
	// scanners try first. Unset or empty, it stays at /admin/ and `-check`
	// says so with a warning.
	adminPath := os.Getenv("ADMIN_PATH")
	// The admin and the Spanish catalogs: a request picks its language from
	// ?lang=, then the lang cookie, then Accept-Language (see apps/locale).
	registerCatalogs()
	// Every response carries the strict baseline policy. Its nonce is what
	// the home page's template uses. The admin composes its own policy into
	// its tier, which replaces this one for the admin's pages.
	strict := tango.StrictCSP()
	config.Middleware = []tango.Middleware{
		tango.SecurityHeaders(tango.WithContentSecurityPolicy(strict)),
		i18n.MiddlewareResolver(locale.Resolver()),
	}
	config.InstalledApps = []tango.App{
		posts.New(store),
		authors.New(),
		locale.New(),
		// A public page must not give a chosen path away.
		home.New(adminPath == ""),
		// The API's OpenAPI document at /openapi.json and Swagger UI at
		// /docs/, built from the routes above. Dev serves them only when
		// TANGO_OPENAPI=1, so a production process answers 404. The UI sits
		// under the strict policy with the few relaxations it needs.
		openapi.Dev(openapi.Options{
			Title:   "Posts API",
			Version: "1.0.0",
			UI:      swaggerui.New(swaggerui.WithContentSecurityPolicy(strict)),
		}),
		// admin.New stays last.
		admin.New(store,
			admin.WithPath(adminPath),
			admin.WithDashboard(dashboard),
			admin.WithMiddleware(tango.SecurityHeaders(tango.WithContentSecurityPolicy(admin.ContentSecurityPolicy()))),
		),
	}
	finished = config
	return config
}
