// The mcp example serves the same routes to HTTP clients and to AI agents.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/auth/jwt"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/mcp"
)

var exampleSecret = []byte("example-only-secret-not-for-production-use")

func main() { os.Exit(run()) }

func run() int {
	subject := flag.String("issue-token", "", "issue a development-only JWT for this subject and exit")
	check := flag.Bool("check", false, "validate app registration and exit")
	flag.Parse()

	tokens, err := newTokens()
	if err != nil {
		return fail(err)
	}
	if *subject != "" {
		token, err := tokens.Issue(*subject, time.Hour)
		if err != nil {
			return fail(err)
		}
		fmt.Println(token)
		return 0
	}
	config := newConfig(tokens)
	if *check {
		if err := tango.Check(config); err != nil {
			return fail(err)
		}
		fmt.Println("check passed")
		return 0
	}

	// Ctrl-C or SIGTERM cancels ctx, and ServeContext shuts down gracefully.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Println("listening on", config.Addr)
	// The example has no database, so ServeContext gets none.
	if err := tango.ServeContext(ctx, config, nil, db.SQLite); err != nil {
		return fail(err)
	}
	return 0
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, err)
	return 1
}

func newTokens() (*jwt.Service, error) {
	return jwt.NewService(jwt.Key{ID: "example-v1", Secret: exampleSecret}, nil, "mcp-example", "mcp-example")
}

func newConfig(tokens *jwt.Service) tango.Config {
	orders := tango.NewApp("orders", func(registry *tango.Registry) error {
		return registry.Routes().Include("/orders", newShop().routes(tokens))
	})
	// The address is TANGO_ADDR, else the PORT hosting platforms set, else :8000.
	config := tango.LoadConfigFromEnv(tango.WithPortFromEnv())
	config.InstalledApps = []tango.App{
		orders,
		mcp.New(mcp.Options{Name: "orders", Version: "1.0.0"}), // POST /mcp
	}
	return config
}
