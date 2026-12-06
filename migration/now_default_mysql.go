package migration

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// checkMySQLNowDefault refuses, before any DDL, a step that gives a column the
// current-time default on a MySQL server too old to accept an expression
// default, with a message instead of a syntax error.
func checkMySQLNowDefault(ctx context.Context, sqlDB *sql.DB, step Step) error {
	if !stepUsesNowDefault(step) {
		return nil
	}
	var version string
	if err := sqlDB.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		return err
	}
	if !mysqlAllowsExpressionDefault(version) {
		return errMySQLTooOldForNow(version)
	}
	return nil
}

func errMySQLTooOldForNow(version string) error {
	return fmt.Errorf("tango migration: the created and updated tags need MySQL 8.0.13 or newer to default a column to the current time; this server is %s", version)
}

// stepUsesNowDefault reports whether step sets a created/updated default.
func stepUsesNowDefault(step Step) bool {
	switch s := step.(type) {
	case CreateTable:
		for _, c := range s.Columns {
			if isNowKind(c.DefaultKind) {
				return true
			}
		}
	case AddColumn:
		return isNowKind(s.Column.DefaultKind)
	case AlterColumnDefault:
		return isNowKind(s.DefaultKind)
	case AlterColumnNotNull:
		return isNowKind(s.DefaultKind)
	case AlterColumnType:
		return isNowKind(s.DefaultKind)
	}
	return false
}

// mysqlAllowsExpressionDefault reports whether a MySQL server of this VERSION()
// accepts DEFAULT (expression): MySQL 8.0.13 and newer. MariaDB reports its own
// numbering and is let through; its error, if any, is the server's.
func mysqlAllowsExpressionDefault(version string) bool {
	if strings.Contains(strings.ToLower(version), "mariadb") {
		return true
	}
	numeric, _, _ := strings.Cut(version, "-")
	parts := strings.Split(numeric, ".")
	if len(parts) < 3 {
		return false
	}
	var v [3]int
	for i := range v {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return false
		}
		v[i] = n
	}
	switch {
	case v[0] != 8:
		return v[0] > 8
	case v[1] != 0:
		return v[1] > 0
	}
	return v[2] >= 13
}
