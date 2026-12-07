package migration

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

// decimalTypeSQL is a decimal column's type: NUMERIC(p,s) on SQLite and
// PostgreSQL, DECIMAL(p,s) on MySQL.
func decimalTypeSQL(dialect db.Dialect, precision, scale int) string {
	return pick(dialect, "NUMERIC", "NUMERIC", "DECIMAL") + fmt.Sprintf("(%d,%d)", precision, scale)
}

// isDecimalResize reports whether s changes a decimal column's size.
func isDecimalResize(s AlterColumnType) bool {
	return s.From == "decimal" && s.To == "decimal"
}

// decimalNarrows reports whether a value of the old size might not fit the
// new one: fewer places after the point, or fewer whole digits before it.
func decimalNarrows(fromPrecision, fromScale, toPrecision, toScale int) bool {
	return toScale < fromScale || toPrecision-toScale < fromPrecision-fromScale
}

// stepNarrows reports whether applying s must check the data first.
func stepNarrows(s AlterColumnType) bool {
	if isDecimalResize(s) {
		return decimalNarrows(s.FromPrecision, s.FromScale, s.ToPrecision, s.ToScale)
	}
	return isNarrowing(s.From, s.FromLength, s.To, s.ToLength)
}

func decimalLabel(precision, scale int) string {
	return fmt.Sprintf("decimal(%d,%d)", precision, scale)
}

// validateDecimalResize checks the size fields of s: only a decimal end
// carries one, a decimal end's is within what a Decimal holds, and a decimal
// becomes nothing but a decimal.
func validateDecimalResize(s AlterColumnType) error {
	ends := []struct {
		label, typ       string
		precision, scale int
	}{{"from", s.From, s.FromPrecision, s.FromScale}, {"to", s.To, s.ToPrecision, s.ToScale}}
	for _, end := range ends {
		if err := validateDecimal(s.Table, Column{Name: s.Column, Type: end.typ, Precision: end.precision, Scale: end.scale}); err != nil {
			return fmt.Errorf("%w (the %s end of a type change)", err, end.label)
		}
	}
	if (s.From == "decimal") != (s.To == "decimal") {
		return fmt.Errorf("tango migration: %s.%s: a decimal column only changes its precision or scale, not to or from %s", s.Table, s.Column, map[bool]string{true: s.To, false: s.From}[s.From == "decimal"])
	}
	return nil
}

// alterDecimalSize changes a decimal column's precision and scale. A
// narrowing first checks that every value fits; the database never rounds
// or truncates one.
func alterDecimalSize(ctx context.Context, sqlDB *sql.DB, dialect db.Dialect, s AlterColumnType, dataChecked bool) error {
	if !isDecimalResize(s) {
		return validateDecimalResize(s)
	}
	if stepNarrows(s) && !dataChecked {
		if err := preflightDecimalNarrowing(ctx, sqlDB, dialect, s); err != nil {
			return err
		}
	}
	if err := checkDialect(dialect); err != nil {
		return err
	}
	target := decimalTypeSQL(dialect, s.ToPrecision, s.ToScale)
	switch dialect {
	case db.Postgres:
		column := quote(dialect, s.Column)
		return exec(ctx, sqlDB, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s TYPE %s USING %s", quote(dialect, s.Table), column, target, column))
	case db.MySQL:
		info, err := mysqlColumn(ctx, sqlDB, s.Table, s.Column)
		if err != nil {
			return err
		}
		info.columnType = target
		return exec(ctx, sqlDB, mysqlModifyFull(s.Table, s.Column, info, mysqlRestate{
			notNull: !info.nullable, defaultKind: s.DefaultKind, defaultValue: s.DefaultValue,
		}))
	}
	return rebuildSQLiteTable(ctx, sqlDB, s.Table, func(columns []sqliteColumn) ([]sqliteColumn, error) {
		reshaped := append([]sqliteColumn(nil), columns...)
		for i, c := range reshaped {
			if c.name == s.Column {
				reshaped[i].declType = target
				reshaped[i].source = quote(dialect, c.name)
				return reshaped, nil
			}
		}
		return nil, fmt.Errorf("tango migration: column %q does not exist on table %q", s.Column, s.Table)
	}, nil)
}

// preflightDecimalNarrowing fails, before any DDL, when a value in the
// column would lose a digit at the new size. It reads every value as a
// model.Decimal and checks it the way Store writes do.
func preflightDecimalNarrowing(ctx context.Context, sqlDB *sql.DB, dialect db.Dialect, s AlterColumnType) error {
	fail := func(err error) error {
		return fmt.Errorf("tango migration: %s.%s: checking the data before narrowing: %w", s.Table, s.Column, err)
	}
	pk, err := primaryKeyColumn(ctx, sqlDB, dialect, s.Table)
	if err != nil {
		return fail(err)
	}
	rows, err := sqlDB.QueryContext(ctx, fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s IS NOT NULL ORDER BY %s",
		quote(dialect, pk), quote(dialect, s.Column), quote(dialect, s.Table), quote(dialect, s.Column), quote(dialect, pk)))
	if err != nil {
		return fail(err)
	}
	defer rows.Close()
	violations, first := 0, ""
	for rows.Next() {
		var key any
		var value model.Decimal
		if err := rows.Scan(&key, &value); err != nil {
			return fail(err)
		}
		if decimalFits(value, s.ToPrecision, s.ToScale) {
			continue
		}
		if violations == 0 {
			first = describeKey(pk, key) + " (" + value.String() + ")"
		}
		violations++
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	if violations == 0 {
		return nil
	}
	noun := "rows hold values"
	if violations == 1 {
		noun = "row holds a value"
	}
	return fmt.Errorf("tango migration: %s.%s: cannot narrow %s to %s: %d %s that would lose a digit, for example the row with %s; change that data first, then run the migration again",
		s.Table, s.Column, decimalLabel(s.FromPrecision, s.FromScale), decimalLabel(s.ToPrecision, s.ToScale), violations, noun, first)
}

// decimalFits reports whether d is held exactly by a decimal(precision, scale).
func decimalFits(d model.Decimal, precision, scale int) bool {
	exact, err := d.Rescale(scale)
	if err != nil {
		return false
	}
	limit := int64(1)
	for i := 0; i < precision; i++ {
		limit *= 10
	}
	return exact.Unscaled() > -limit && exact.Unscaled() < limit
}

// checkSQLiteDecimals refuses, on SQLite, a step that creates, adds or
// resizes a decimal column wider than db.MaxSQLiteDecimalPrecision digits.
// SQLite keeps such a value as a float and would round it, so the column is
// refused before any DDL rather than corrupt an amount later.
func checkSQLiteDecimals(dialect db.Dialect, steps []Step) error {
	if dialect != db.SQLite {
		return nil
	}
	for _, step := range steps {
		switch s := step.(type) {
		case CreateTable:
			for _, c := range s.Columns {
				if err := sqliteDecimalFits(s.Table, c.Name, c.Type, c.Precision, c.Scale); err != nil {
					return err
				}
			}
		case AddColumn:
			if err := sqliteDecimalFits(s.Table, s.Column.Name, s.Column.Type, s.Column.Precision, s.Column.Scale); err != nil {
				return err
			}
		case AlterColumnType:
			if err := sqliteDecimalFits(s.Table, s.Column, s.To, s.ToPrecision, s.ToScale); err != nil {
				return err
			}
		}
	}
	return nil
}

func sqliteDecimalFits(table, column, columnType string, precision, scale int) error {
	if columnType != "decimal" || precision <= db.MaxSQLiteDecimalPrecision {
		return nil
	}
	return fmt.Errorf("tango migration: %s.%s is %s, but SQLite stores a decimal exactly only up to %d digits; use a precision of %d or less, or another database",
		table, column, decimalLabel(precision, scale), db.MaxSQLiteDecimalPrecision, db.MaxSQLiteDecimalPrecision)
}
