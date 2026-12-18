package tango

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/migration"
)

// DispatchFlags handles tanGO's app-side CLI flags. It returns handled=true
// when a flag path ran and the caller should exit after checking err.
//
// The -worker flag serves the application with WithoutHTTPServer until the
// process is interrupted or terminated, then returns handled=true.
func DispatchFlags(config Config, sqlDB *sql.DB, dialect db.Dialect, migrations []migration.Migration) (bool, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return dispatchFlags(ctx, config, sqlDB, dialect, migrations)
}

// dispatchFlags is DispatchFlags, with the context -worker runs until.
func dispatchFlags(ctx context.Context, config Config, sqlDB *sql.DB, dialect db.Dialect, migrations []migration.Migration) (bool, error) {
	flags := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	check := flags.Bool("check", false, "validate app registration and exit")
	dumpModels := flags.Bool("tango-dump-models", false, "print registered models as JSON and exit")
	status := flags.Bool("tango-status", false, "print project status as JSON and exit")
	openAPI := flags.Bool("tango-openapi", false, "print the OpenAPI document of the installed openapi app and exit")
	migrateFlag := flags.Bool("migrate", false, "apply pending migrations and exit")
	down := flags.Bool("down", false, "roll back the last applied migration (with -migrate)")
	worker := flags.Bool("worker", false, "run background work only, with no HTTP server and no jobs, until interrupted")
	if err := flags.Parse(os.Args[1:]); err != nil {
		return true, err
	}

	switch {
	case *dumpModels:
		// Validated before any output so a conflicting registry never yields
		// a model listing that looks like a successful dump.
		if err := migration.Validate(migrations); err != nil {
			return true, fmt.Errorf("check failed: %w", err)
		}
		models, err := DumpModels(config)
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(os.Stdout).Encode(models)
	case *openAPI:
		document, err := DumpOpenAPI(config)
		if err != nil {
			return true, err
		}
		_, err = os.Stdout.Write(document)
		return true, err
	case *check:
		// Both checks run before either error is returned, so one run reports
		// a configuration failure and a migration conflict together.
		if err := errors.Join(CheckTo(config, os.Stdout), migration.Validate(migrations)); err != nil {
			return true, fmt.Errorf("check failed: %w", err)
		}
		fmt.Fprintln(os.Stdout, "check passed")
		return true, nil
	case *status:
		result := Status(context.Background(), config, sqlDB, dialect, migrations)
		return true, json.NewEncoder(os.Stdout).Encode(result)
	case *migrateFlag && *down:
		if err := migration.RollbackLast(context.Background(), sqlDB, dialect, migrations); err != nil {
			return true, err
		}
		fmt.Fprintln(os.Stdout, "rolled back last migration")
		return true, nil
	case *migrateFlag:
		applied, err := applyPendingReporting(context.Background(), sqlDB, dialect, migrations)
		if err != nil {
			return true, err
		}
		fmt.Fprintln(os.Stdout, describeApplied(applied))
		return true, nil
	case *worker:
		// Last, so that combined with any other flag the other one wins and
		// nothing is served.
		return true, ServeContext(ctx, config, sqlDB, dialect, WithoutHTTPServer())
	default:
		return false, nil
	}
}

// applyPendingReporting applies pending migrations and returns the "app/name"
// of each one this call applied, in the order migrations lists them. The
// registry is validated before the first read so a conflict reaches no
// database access; ApplyPending repeats the check for every caller.
func applyPendingReporting(ctx context.Context, sqlDB *sql.DB, dialect db.Dialect, migrations []migration.Migration) ([]string, error) {
	if err := migration.Validate(migrations); err != nil {
		return nil, err
	}
	before, err := migration.AppliedMigrations(ctx, sqlDB)
	if err != nil && !migration.IsMissingTrackingTable(err) {
		return nil, err
	}
	if err := migration.ApplyPending(ctx, sqlDB, dialect, migrations); err != nil {
		return nil, err
	}
	after, err := migration.AppliedMigrations(ctx, sqlDB)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, m := range migrations {
		key := migration.MigrationKey{App: m.App, Name: m.Name}
		if after[key] && !before[key] {
			names = append(names, m.App+"/"+m.Name)
		}
	}
	return names, nil
}

func describeApplied(names []string) string {
	switch len(names) {
	case 0:
		return "no pending migrations"
	case 1:
		return "applied 1 migration: " + names[0]
	default:
		return fmt.Sprintf("applied %d migrations: %s", len(names), strings.Join(names, ", "))
	}
}
