package migration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/sqlident"
)

// sqliteColumn is one column of a SQLite table as a rebuild recreates it:
// everything PRAGMA table_info and foreign_key_list report, plus source, the
// expression its value is copied from (the old column, quoted, unless a
// reshape changes it).
type sqliteColumn struct {
	name          string
	declType      string
	notNull       bool
	defaultValue  sql.NullString
	primaryKey    bool
	autoIncrement bool
	references    string
	source        string
}

func (c sqliteColumn) definition() string {
	def := quote(db.SQLite, c.name) + " " + c.declType
	if c.primaryKey {
		def += " PRIMARY KEY"
		if c.autoIncrement {
			def += " AUTOINCREMENT"
		}
	}
	if c.notNull {
		def += " NOT NULL"
	}
	if c.defaultValue.Valid {
		def += " DEFAULT " + c.defaultValue.String
	}
	if c.references != "" {
		def += " REFERENCES " + quote(db.SQLite, c.references)
	}
	return def
}

// sqliteIndex is an index created on the table by CREATE INDEX, recreated
// from its own SQL after the rebuild unless it covers a removed column.
type sqliteIndex struct {
	name    string
	sql     string
	columns []string
}

// rebuildSQLiteTable changes table's columns the way SQLite's own
// documentation prescribes for changes ALTER TABLE cannot make: on one
// connection with foreign key enforcement off, and inside a transaction,
// it creates a new table with the reshaped columns, copies every row
// across, drops the old table, renames the new one into place, recreates
// the old table's indexes, keeps its AUTOINCREMENT counter, and checks
// every foreign key before committing. Each column keeps its type,
// NOT NULL, DEFAULT, primary key and REFERENCES unless reshape changes
// them, and other tables' references to table keep pointing at it. If any
// statement fails, the transaction rolls back and table is left as it was.
func rebuildSQLiteTable(ctx context.Context, sqlDB *sql.DB, table string, reshape func([]sqliteColumn) ([]sqliteColumn, error), afterCopy copyFixup) (err error) {
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	var foreignKeys int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return err
	}
	// Enforcement must be off while the old table is dropped: with it on,
	// SQLite deletes the old table's rows first and rejects the drop if
	// other tables reference them. It cannot change inside a transaction.
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	defer func() {
		if _, restoreErr := conn.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf("PRAGMA foreign_keys = %d", foreignKeys)); restoreErr != nil {
			err = errors.Join(err, restoreErr)
		}
	}()

	return inTx(ctx, conn, func(tx *sql.Tx) error {
		return rebuildInTx(ctx, tx, table, reshape, afterCopy)
	})
}

// rebuildSQLiteColumn rebuilds table with the one column named column
// changed by change; every other column is kept as it is. It fails if the
// table has no such column.
func rebuildSQLiteColumn(ctx context.Context, sqlDB *sql.DB, table, column string, afterCopy copyFixup, change func(*sqliteColumn)) error {
	return rebuildSQLiteTable(ctx, sqlDB, table, func(columns []sqliteColumn) ([]sqliteColumn, error) {
		return reshapeSQLiteColumn(columns, table, column, change)
	}, afterCopy)
}

// reshapeSQLiteColumn applies change to the named column of a rebuild.
func reshapeSQLiteColumn(columns []sqliteColumn, table, column string, change func(*sqliteColumn)) ([]sqliteColumn, error) {
	reshaped := make([]sqliteColumn, len(columns))
	copy(reshaped, columns)
	for i := range reshaped {
		if reshaped[i].name == column {
			change(&reshaped[i])
			return reshaped, nil
		}
	}
	return nil, fmt.Errorf("tango migration: column %q does not exist on table %q", column, table)
}

// copyFixup runs after a rebuild has copied the rows into newTable, before
// the old table is dropped, to rewrite values SQL alone cannot convert
// exactly. It may be nil.
type copyFixup func(ctx context.Context, tx *sql.Tx, oldTable, newTable string, columns []sqliteColumn) error

func rebuildInTx(ctx context.Context, tx *sql.Tx, table string, reshape func([]sqliteColumn) ([]sqliteColumn, error), afterCopy copyFixup) error {
	columns, err := readSQLiteColumns(ctx, tx, table)
	if err != nil {
		return err
	}
	indexes, err := readSQLiteIndexes(ctx, tx, table)
	if err != nil {
		return err
	}
	sequence, hasSequence, err := readSQLiteSequence(ctx, tx, table)
	if err != nil {
		return err
	}

	reshaped, err := reshape(columns)
	if err != nil {
		return err
	}

	for _, index := range indexes {
		if len(index.columns) > 1 && !coversOnly(index.columns, namesOf(reshaped)) {
			return errColumnInIndex(table, firstMissing(index.columns, namesOf(reshaped)), index.name)
		}
	}

	tempTable := table + "_tango_rebuild"
	defs := make([]string, len(reshaped))
	names := make([]string, len(reshaped))
	sources := make([]string, len(reshaped))
	for i, c := range reshaped {
		defs[i] = c.definition()
		names[i] = c.name
		sources[i] = c.source
	}
	for _, statement := range []string{
		fmt.Sprintf("CREATE TABLE %s (%s)", quote(db.SQLite, tempTable), strings.Join(defs, ", ")),
		fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM %s", quote(db.SQLite, tempTable), sqlident.QuoteAll(identStyle(db.SQLite), names), strings.Join(sources, ", "), quote(db.SQLite, table)),
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if afterCopy != nil {
		if err := afterCopy(ctx, tx, table, tempTable, reshaped); err != nil {
			return err
		}
	}
	statements := []string{
		fmt.Sprintf("DROP TABLE %s", quote(db.SQLite, table)),
		fmt.Sprintf("ALTER TABLE %s RENAME TO %s", quote(db.SQLite, tempTable), quote(db.SQLite, table)),
	}
	for _, index := range indexes {
		if coversOnly(index.columns, names) {
			statements = append(statements, index.sql)
		}
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}

	if hasSequence {
		if _, err := tx.ExecContext(ctx, "UPDATE sqlite_sequence SET seq = MAX(seq, $1) WHERE name = $2", sequence, table); err != nil {
			return err
		}
	}
	return checkSQLiteForeignKeys(ctx, tx)
}

func namesOf(columns []sqliteColumn) []string {
	names := make([]string, len(columns))
	for i, c := range columns {
		names[i] = c.name
	}
	return names
}

// firstMissing is the first of wanted that is not in have.
func firstMissing(wanted, have []string) string {
	for _, c := range wanted {
		if !slices.Contains(have, c) {
			return c
		}
	}
	return ""
}

func coversOnly(indexColumns, tableColumns []string) bool {
	for _, c := range indexColumns {
		if !slices.Contains(tableColumns, c) {
			return false
		}
	}
	return true
}

func readSQLiteColumns(ctx context.Context, tx *sql.Tx, table string) ([]sqliteColumn, error) {
	var createSQL string
	if err := tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = $1", table).Scan(&createSQL); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("tango migration: table %q does not exist", table)
		}
		return nil, err
	}
	autoIncrement := strings.Contains(strings.ToUpper(createSQL), "AUTOINCREMENT")

	references, err := readSQLiteReferences(ctx, tx, table)
	if err != nil {
		return nil, err
	}

	rows, err := tx.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", quote(db.SQLite, table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []sqliteColumn
	for rows.Next() {
		var (
			cid, notNull, pk int
			c                sqliteColumn
		)
		if err := rows.Scan(&cid, &c.name, &c.declType, &notNull, &c.defaultValue, &pk); err != nil {
			return nil, err
		}
		c.notNull = notNull != 0
		if c.defaultValue.Valid {
			c.defaultValue.String = sqliteDefaultClause(c.defaultValue.String)
		}
		c.primaryKey = pk != 0
		c.autoIncrement = c.primaryKey && autoIncrement
		c.references = references[c.name]
		c.source = quote(db.SQLite, c.name)
		columns = append(columns, c)
	}
	return columns, rows.Err()
}

// readSQLiteReferences maps each of table's foreign key columns to the
// table it references.
func readSQLiteReferences(ctx context.Context, tx *sql.Tx, table string) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, fmt.Sprintf("PRAGMA foreign_key_list(%s)", quote(db.SQLite, table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	references := make(map[string]string)
	for rows.Next() {
		var (
			id, seq                   int
			target, from              string
			to                        sql.NullString
			onUpdate, onDelete, match string
		)
		if err := rows.Scan(&id, &seq, &target, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return nil, err
		}
		references[from] = target
	}
	return references, rows.Err()
}

// sqliteCreatedIndexesSQL lists the indexes created on a table by
// CREATE INDEX, not the ones SQLite makes for a constraint itself.
const sqliteCreatedIndexesSQL = "SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = $1 AND sql IS NOT NULL"

func readSQLiteIndexes(ctx context.Context, tx *sql.Tx, table string) ([]sqliteIndex, error) {
	rows, err := tx.QueryContext(ctx, sqliteCreatedIndexesSQL, table)
	if err != nil {
		return nil, err
	}
	type named struct{ name, sql string }
	var found []named
	for rows.Next() {
		var n named
		if err := rows.Scan(&n.name, &n.sql); err != nil {
			rows.Close()
			return nil, err
		}
		found = append(found, n)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	indexes := make([]sqliteIndex, len(found))
	for i, n := range found {
		columns, err := sqliteIndexColumns(ctx, tx, n.name)
		if err != nil {
			return nil, err
		}
		indexes[i] = sqliteIndex{name: n.name, sql: n.sql, columns: columns}
	}
	return indexes, nil
}

func sqliteIndexColumns(ctx context.Context, tx *sql.Tx, index string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, fmt.Sprintf("PRAGMA index_info(%s)", quote(db.SQLite, index)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var (
			seqno, cid int
			name       sql.NullString
		)
		if err := rows.Scan(&seqno, &cid, &name); err != nil {
			return nil, err
		}
		columns = append(columns, name.String)
	}
	return columns, rows.Err()
}

// readSQLiteSequence returns table's AUTOINCREMENT counter, so the rebuilt
// table never hands out an id the old one already used.
func readSQLiteSequence(ctx context.Context, tx *sql.Tx, table string) (int64, bool, error) {
	var hasSequenceTable int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'sqlite_sequence'").Scan(&hasSequenceTable); err != nil {
		return 0, false, err
	}
	if hasSequenceTable == 0 {
		return 0, false, nil
	}
	var sequence int64
	err := tx.QueryRowContext(ctx, "SELECT seq FROM sqlite_sequence WHERE name = $1", table).Scan(&sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return sequence, err == nil, err
}

// checkSQLiteForeignKeys fails if any row references a row that does not
// exist, which the rebuild could only cause by losing rows.
func checkSQLiteForeignKeys(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		var (
			table, parent string
			rowid         sql.NullInt64
			fkid          int
		)
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return err
		}
		return fmt.Errorf("tango migration: rebuild left %q row %d referencing a missing %q row", table, rowid.Int64, parent)
	}
	return rows.Err()
}

// dropSQLiteColumn returns a reshape that removes column, failing if table
// has no such column.
func dropSQLiteColumn(table, column string) func([]sqliteColumn) ([]sqliteColumn, error) {
	return func(columns []sqliteColumn) ([]sqliteColumn, error) {
		kept := slices.DeleteFunc(slices.Clone(columns), func(c sqliteColumn) bool { return c.name == column })
		if len(kept) == len(columns) {
			return nil, fmt.Errorf("tango migration: column %q does not exist on table %q", column, table)
		}
		return kept, nil
	}
}

// addSQLiteNowColumn appends c, a column with a "now" default, to a rebuild.
// Existing rows get the current instant, as the default gives a new row.
func addSQLiteNowColumn(table string, c Column) func([]sqliteColumn) ([]sqliteColumn, error) {
	return func(columns []sqliteColumn) ([]sqliteColumn, error) {
		for _, existing := range columns {
			if existing.name == c.Name {
				return nil, fmt.Errorf("tango migration: column %q already exists on table %q", c.Name, table)
			}
		}
		expr := nowDefaultSQL(db.SQLite, c.DefaultKind)
		added := sqliteColumn{
			name:         c.Name,
			declType:     columnTypeSQL(db.SQLite, c),
			notNull:      c.NotNull,
			defaultValue: sql.NullString{String: expr, Valid: true},
			references:   c.References,
			source:       expr,
		}
		return append(slices.Clone(columns), added), nil
	}
}

var (
	sqliteNumericDefault = regexp.MustCompile(`^[+-]?(0[xX][0-9a-fA-F]+|(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?)$`)
	sqliteKeywordDefault = regexp.MustCompile(`(?i)^(NULL|TRUE|FALSE|CURRENT_TIME|CURRENT_DATE|CURRENT_TIMESTAMP)$`)
)

// sqliteDefaultClause is the text to write after DEFAULT for a default that
// PRAGMA table_info reported as raw. table_info strips the parentheses an
// expression default was declared with, but CREATE TABLE only accepts an
// expression (strftime(...), 1+2, 'a'||'b') inside parentheses, so a rebuild
// that wrote raw back would produce SQL SQLite rejects. A literal or keyword
// default is written as it is; anything else is parenthesized.
func sqliteDefaultClause(raw string) string {
	if sqliteNumericDefault.MatchString(raw) || sqliteKeywordDefault.MatchString(raw) ||
		isSQLiteQuotedLiteral(raw) {
		return raw
	}
	return "(" + raw + ")"
}

// isSQLiteQuotedLiteral reports whether s is exactly one string literal
// ('...' with ” as an escaped quote) or blob literal (x'...').
func isSQLiteQuotedLiteral(s string) bool {
	if len(s) >= 3 && (s[0] == 'x' || s[0] == 'X') && s[1] == '\'' {
		return s[len(s)-1] == '\'' && !strings.Contains(s[2:len(s)-1], "'")
	}
	if len(s) < 2 || s[0] != '\'' || s[len(s)-1] != '\'' {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		if s[i] != '\'' {
			continue
		}
		if i+1 >= len(s)-1 || s[i+1] != '\'' {
			return false // a quote that closes the literal before its end
		}
		i++
	}
	return true
}
