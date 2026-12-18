package tango

import (
	"context"
	"database/sql"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/migration"
)

// ProjectStatus is a snapshot of a project's registration, database, and
// migration state, produced by Status. It is the payload behind the
// documented "-tango-status" flag convention, which `tango tui` reads.
type ProjectStatus struct {
	RegistrationOK    bool   `json:"registrationOk"`
	RegistrationError string `json:"registrationError,omitempty"`
	MigrationError    string `json:"migrationError,omitempty"`
	DatabaseReachable bool   `json:"databaseReachable"`
	DatabaseError     string `json:"databaseError,omitempty"`
	MigrationsTotal   int    `json:"migrationsTotal"`
	MigrationsApplied int    `json:"migrationsApplied"`
	MigrationsPending int    `json:"migrationsPending"`
}

// Status reports config's registration status, sqlDB's reachability, and
// migrations' applied/pending counts, without writing to the database or
// filesystem. This is the documented convention behind the "-tango-status"
// flag: an app's main.go handling that flag calls Status, JSON-encodes the
// result to stdout, and exits — mirroring "-check" and "-tango-dump-models".
func Status(ctx context.Context, config Config, sqlDB *sql.DB, dialect db.Dialect, migrations []migration.Migration) ProjectStatus {
	identities := uniqueMigrationKeys(migrations)
	status := ProjectStatus{MigrationsTotal: len(identities)}

	if err := Check(config); err != nil {
		status.RegistrationError = err.Error()
	} else {
		status.RegistrationOK = true
	}

	// Validation runs before the database checks, which return early. A
	// conflict must be reported even when the database is unreachable.
	if err := migration.Validate(migrations); err != nil {
		status.MigrationError = err.Error()
	}

	if err := sqlDB.PingContext(ctx); err != nil {
		status.DatabaseError = err.Error()
		return status
	}
	status.DatabaseReachable = true

	applied, err := migration.AppliedMigrations(ctx, sqlDB)
	if err != nil {
		if migration.IsMissingTrackingTable(err) {
			status.MigrationsPending = status.MigrationsTotal
			return status
		}
		status.DatabaseError = err.Error()
		return status
	}

	for _, key := range identities {
		if applied[key] {
			status.MigrationsApplied++
		}
	}
	status.MigrationsPending = status.MigrationsTotal - status.MigrationsApplied

	return status
}

// uniqueMigrationKeys returns each (App, Name) identity once, in registry
// order. A duplicate registration shares one tracking row, so it is one
// migration for counting.
func uniqueMigrationKeys(migrations []migration.Migration) []migration.MigrationKey {
	seen := make(map[migration.MigrationKey]bool, len(migrations))
	keys := make([]migration.MigrationKey, 0, len(migrations))
	for _, m := range migrations {
		key := migration.MigrationKey{App: m.App, Name: m.Name}
		if seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	return keys
}
