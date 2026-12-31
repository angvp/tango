package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/angvp/tango/internal/lifecycle"
	"github.com/angvp/tango/internal/modelmeta"
	"github.com/angvp/tango/internal/sqlident"
	"github.com/angvp/tango/internal/storeexec"
	"github.com/angvp/tango/model"
)

// ErrValueTooLong is matched (with errors.Is) by the error Create and Update
// return when a bounded string field, tagged tango:"varchar=n", holds more
// than n runes. Use errors.As with *ValueTooLongError for the details.
var ErrValueTooLong = errors.New("tango db: value too long")

// ValueTooLongError says which bounded string field was too long, and by how
// much. Length is counted in runes (utf8.RuneCountInString): each byte of
// invalid UTF-8 counts as one rune, and a letter with a combining accent is
// two. It is the same rule on every dialect; raw SQL is outside it.
type ValueTooLongError struct {
	Model string
	Field string
	Max   int // the most runes the field may hold
	Got   int // the runes the value holds
}

func (e *ValueTooLongError) Error() string {
	return fmt.Sprintf("%v: %s.%s has %d characters, at most %d are allowed", ErrValueTooLong, e.Model, e.Field, e.Got, e.Max)
}

// Is reports whether target is ErrValueTooLong.
func (e *ValueTooLongError) Is(target error) bool { return target == ErrValueTooLong }

// ErrInvalidJSON is matched (with errors.Is) by the error Create and Update
// return when a JSON field, tagged tango:"json", holds text that is not one
// valid JSON document. Use errors.As with *InvalidJSONError for the details.
var ErrInvalidJSON = errors.New("tango db: invalid JSON")

// InvalidJSONError says which JSON field was refused and where the syntax
// went wrong. Err carries only the byte offset of the problem, never any of
// the submitted text, so the error is safe to log and to show to a client.
// The check runs only in Create and Update: reads return stored text as it is,
// and raw SQL is outside the guarantee.
type InvalidJSONError struct {
	Model string
	Field string
	Err   error
}

func (e *InvalidJSONError) Error() string {
	return fmt.Sprintf("%v: %s.%s is not valid JSON (%v)", ErrInvalidJSON, e.Model, e.Field, e.Err)
}

// Is reports whether target is ErrInvalidJSON.
func (e *InvalidJSONError) Is(target error) bool { return target == ErrInvalidJSON }

// Unwrap returns the syntax problem.
func (e *InvalidJSONError) Unwrap() error { return e.Err }

// ErrNotFound is returned by Get, Update, and Delete when no row matches
// the given primary key.
var ErrNotFound = errors.New("tango db: not found")

// ErrInvalidForeignKey is returned by Create and Update when a set (non-zero)
// foreign key field does not reference an existing row of its related model.
// This is referential-integrity validation: a preflight SELECT, not run
// inside a shared transaction with the write it guards, and only performed
// when UseModels has been called. It is distinct from
// model.ErrUnknownForeignKeyTarget, which validates that the related *model*
// exists at all, once, at registration time.
var ErrInvalidForeignKey = errors.New("tango db: invalid foreign key")

// Op is a supported comparison in a Query condition.
type Op string

const (
	OpEq   Op = "="
	OpNe   Op = "<>"
	OpGt   Op = ">"
	OpGte  Op = ">="
	OpLt   Op = "<"
	OpLte  Op = "<="
	OpLike Op = "LIKE"
	// OpContains, OpStartsWith and OpEndsWith find a literal text and ignore
	// case. See Contains.
	OpContains   Op = "CONTAINS"
	OpStartsWith Op = "STARTS WITH"
	OpEndsWith   Op = "ENDS WITH"
	// OpIn matches any value of a slice or array Value; an empty list matches
	// nothing. See In.
	OpIn Op = "IN"
	// OpIsNull and OpIsNotNull test for SQL NULL and take no Value. They are
	// how to find an unset foreign key: see Condition.
	OpIsNull    Op = "IS NULL"
	OpIsNotNull Op = "IS NOT NULL"
)

// Condition compares one model field with a non-nil value. OpLike accepts a
// SQL LIKE pattern on string fields, including % and _ wildcards; to search
// for what a person typed, use OpContains, OpStartsWith or OpEndsWith, which
// read it literally. OpIsNull and OpIsNotNull take no Value.
//
// An unset foreign key (zero in Go) is stored as NULL, so a condition such as
// {Field: "OwnerID", Op: OpEq, Value: 0} never matches any row; the SQL is
// left exactly as written. Use OpIsNull to find unset foreign keys and
// OpIsNotNull for set ones. Comparisons with NULL are never true, so
// OpNe and Not(...) also leave NULL rows out; add an IS NULL alternative to
// include them.
type Condition struct {
	Field string
	Op    Op
	Value any
}

// Query carries filtering, pagination, and ordering options for List.
// Where conditions are ANDed; Any conditions are ORed as one group, which
// is ANDed with Where when both are present, and Filter, when set, is ANDed
// with both.
type Query struct {
	Where []Condition
	Any   []Condition
	// Filter is an optional boolean tree of conditions, ANDed with Where and
	// Any. A nil Filter restricts nothing.
	Filter  *Expr
	Limit   int
	Offset  int
	OrderBy []string
	// Preload names relation fields to load onto each returned row, one
	// bounded read per relation. List and First honour it; Count and Exists
	// ignore it. A name that is not a declared relation, or is repeated, is a
	// *QueryError before any SQL, as is any request on a Store without
	// UseModels.
	Preload []string
	// PreloadQuery narrows and orders the children a has_many relation loads.
	// Each key is a path Preload names or implies, and its Where, Any, Filter
	// and OrderBy apply to the related rows; the other options, and a key that
	// is not such a relation, are a *QueryError before any SQL. It does not
	// change which rows List and First return: use Has for that. Count and
	// Exists ignore it.
	PreloadQuery map[string]Query
	// Deleted says how a model with a tango:"deleted" field treats its
	// soft-deleted rows. The zero value, ExcludeDeleted, leaves them out of
	// every read; IncludeDeleted returns live and deleted rows together;
	// OnlyDeleted returns the deleted rows alone. A model without the tag
	// ignores IncludeDeleted and refuses OnlyDeleted with a *QueryError.
	// Relations loaded by Preload always leave deleted rows out.
	Deleted DeletedMode
}

// Store is tanGO's persistence boundary over a database/sql connection.
type Store struct {
	db      *sql.DB
	tx      *sql.Tx // set on the Store InTx hands its callback
	dialect Dialect
	models  *model.Registry
	clock   func() time.Time // nil means time.Now
}

// conn is where the Store's statements run: the transaction on a Store
// bound to one, otherwise the connection pool.
func (s *Store) conn() interface {
	execer
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
} {
	if s.tx != nil {
		return s.tx
	}
	return s.db
}

// InTx runs fn in one database transaction. tx is a Store bound to it, so
// every method works on it, with the same validation: it commits when fn
// returns nil, rolls back when fn returns an error (returned as is), and on
// a panic rolls back and re-panics with the same value, so a programmer
// error is never turned into a returned error.
//
// InTx on a Store that is already bound to a transaction joins it: there are
// no savepoints. An error from the inner callback rolls the work back only if
// it propagates out of the outermost callback; an outer callback that
// swallows it can still commit the inner writes. Operations that open their
// own transaction when called directly (a PostgreSQL insert with an explicit
// ID, which locks the table, and a cascading Delete) run on the enclosing one,
// so the lock is held until it ends.
func (s *Store) InTx(ctx context.Context, fn func(tx *Store) error) (err error) {
	if s.tx != nil {
		return fn(s)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			panic(r)
		}
	}()
	bound := &Store{db: s.db, tx: tx, dialect: s.dialect, models: s.models, clock: s.clock}
	if err := fn(bound); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// NewStore wraps sqlDB in a Store that generates SQL for dialect. It panics
// on a Dialect value this release does not define, rather than generating
// another dialect's SQL.
func NewStore(sqlDB *sql.DB, dialect Dialect) *Store {
	checkDialect(dialect)
	return &Store{db: sqlDB, dialect: dialect}
}

// UseModels attaches the model registry Delete needs to cascade: when set,
// deleting a row also deletes, recursively, every row of every other
// registered model that references it through a foreign key field (a
// tango:"fk=X" tag). This is
// application-level cascade, not a database ON DELETE CASCADE constraint.
// Without calling UseModels, Delete only removes the target row, exactly as
// before this method existed. tango.Registry.SetStore calls this
// automatically with its own Models(), so apps using the standard
// Registry/Serve flow get cascading deletes with no code change.
func (s *Store) UseModels(models *model.Registry) {
	s.models = models
}

// UseClock sets the clock Store reads for the created, updated and deleted
// lifecycle tags, so a test can make them deterministic. A nil clock restores
// time.Now. Store converts what the clock returns to UTC and truncates it to
// microseconds, the precision of every dialect's time column.
func (s *Store) UseClock(clock func() time.Time) {
	s.clock = clock
}

// now is the instant a lifecycle tag records: the Store's clock in UTC,
// truncated to microseconds.
func (s *Store) now() time.Time {
	read := s.clock
	if read == nil {
		read = time.Now
	}
	return read().UTC().Truncate(time.Microsecond)
}

// execer is the subset of *sql.DB / *sql.Tx that Delete's cascade needs, so
// the same query-building code runs whether or not a transaction is active.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// ident returns the quoted SQL identifier for a model or field name: its
// ColumnName, quoted for s's dialect. Every table and column name Store puts
// in a statement goes through it, so a model or field named after a reserved
// word ("User", "Order", "Group") works. SQL passed to Query and QueryRow is
// the caller's own and is not rewritten.
func (s *Store) ident(name string) string {
	var style sqlident.Style
	switch s.dialect {
	case SQLite, MySQL:
		style = sqlident.Backtick
	case Postgres:
		style = sqlident.DoubleQuote
	default:
		panic(unsupportedDialect(s.dialect))
	}
	return sqlident.Quote(style, ColumnName(name))
}

// validateJSON checks every JSON field of structValue, in declaration order,
// returning a *InvalidJSONError for the first one whose text is not one valid
// JSON document. The empty string is the unset value and is always valid;
// whitespace-only text is not. It runs before any SQL.
func validateJSON(meta model.ModelMeta, structValue reflect.Value) error {
	for _, field := range meta.Fields {
		if !field.JSON {
			continue
		}
		fieldValue := structValue.FieldByName(field.Name)
		if !fieldValue.IsValid() || fieldValue.Kind() != reflect.String {
			continue
		}
		if problem := jsonTextProblem(fieldValue.String()); problem != nil {
			return &InvalidJSONError{Model: meta.Name, Field: field.Name, Err: problem}
		}
	}
	return nil
}

// jsonTextProblem returns nil when text is empty (unset) or one valid JSON
// document, and otherwise describes the problem using only a position. The
// standard library's own messages quote the offending character, which would
// copy a piece of the submitted text into the error. Invalid UTF-8 is refused
// too: encoding/json accepts it inside a string, but PostgreSQL rejects it in
// a TEXT column, so accepting it would make the dialects disagree.
func jsonTextProblem(text string) error {
	if text == "" {
		return nil
	}
	if !utf8.ValidString(text) {
		return errors.New("not valid UTF-8")
	}
	if json.Valid([]byte(text)) {
		return nil
	}
	var raw json.RawMessage
	var syntax *json.SyntaxError
	if err := json.Unmarshal([]byte(text), &raw); errors.As(err, &syntax) && syntax.Offset < int64(len(text)) {
		return fmt.Errorf("syntax error at byte %d", syntax.Offset)
	}
	return errors.New("unexpected end of input")
}

// validateLengths checks every bounded string field of structValue against its
// declared maximum, returning a *ValueTooLongError for the first one, in
// declaration order, that holds too many runes. It runs before any SQL, so it
// is the guarantee on dialects that do not enforce the length themselves.
func validateLengths(meta model.ModelMeta, structValue reflect.Value, dialect Dialect) error {
	for _, field := range meta.Fields {
		maxLength := effectiveMaxLength(field, dialect)
		if maxLength == 0 {
			continue
		}
		fieldValue := structValue.FieldByName(field.Name)
		if !fieldValue.IsValid() || fieldValue.Kind() != reflect.String {
			continue
		}
		if got := utf8.RuneCountInString(fieldValue.String()); got > maxLength {
			return &ValueTooLongError{Model: meta.Name, Field: field.Name, Max: maxLength, Got: got}
		}
	}
	return nil
}

// effectiveMaxLength is the most runes field may hold on dialect: its declared
// bound, or, for an otherwise unbounded unique, indexed or primary-key string on a dialect
// that cannot index unbounded text, that dialect's implicit bound. 0 means
// unbounded.
func effectiveMaxLength(field model.FieldMeta, dialect Dialect) int {
	if field.MaxLength > 0 {
		return field.MaxLength
	}
	if field.Type != nil && field.Type.Kind() == reflect.String && (field.Unique || field.Indexed || field.PrimaryKey) && !field.JSON {
		return dialect.implicitStringBound()
	}
	return 0
}

// validateForeignKeys checks that every set (non-zero) foreign key field on
// structValue references an existing row of its related model, returning
// ErrInvalidForeignKey for the first one that doesn't. A no-op unless
// UseModels has been called. See ErrInvalidForeignKey.
func (s *Store) validateForeignKeys(ctx context.Context, meta model.ModelMeta, structValue reflect.Value) error {
	if s.models == nil {
		return nil
	}

	for _, field := range meta.Fields {
		if field.ForeignKey == "" {
			continue
		}

		fieldValue := structValue.FieldByName(field.Name)
		if !fieldValue.IsValid() || fieldValue.IsZero() {
			continue // zero-value foreign key fields are treated as unset, not a reference to PK 0
		}

		relatedMeta, ok := s.models.Get(field.ForeignKey)
		if !ok {
			continue // schema validation (Registry.ValidateForeignKeys) already covers an unregistered target
		}
		relatedPKField, err := findPrimaryKeyField(relatedMeta)
		if err != nil {
			continue
		}

		query := fmt.Sprintf(
			"SELECT 1 FROM %s WHERE %s = %s",
			s.ident(relatedMeta.Name),
			s.ident(relatedPKField.Name),
			placeholder(s.dialect, 1),
		)
		if live, tagged := s.liveCondition(relatedMeta); tagged {
			query += " AND " + live // a soft-deleted parent counts as missing
		}

		var exists int
		err = s.conn().QueryRowContext(ctx, query, fieldValue.Interface()).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %s.%s references nonexistent %s %v", ErrInvalidForeignKey, meta.Name, field.Name, field.ForeignKey, fieldValue.Interface())
		}
		if err != nil {
			return err
		}
	}

	return nil
}

// Create inserts dest using metadata-derived table and column names. A zero
// primary key is generated by the database and backfilled into dest; a set
// one is inserted as given, and on PostgreSQL the column's sequence is
// advanced past it so later Creates without an ID don't collide with it.
func (s *Store) Create(ctx context.Context, meta model.ModelMeta, dest any) error {
	value := reflect.ValueOf(dest)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return fmt.Errorf("tango db: Create destination must be a non-nil pointer")
	}

	structValue := value.Elem()

	if err := s.validateForWrite(ctx, meta, structValue); err != nil {
		return err
	}
	if err := fillCreateTimestamps(meta, structValue, s.now()); err != nil {
		return err
	}

	tableName := s.ident(meta.Name)

	var primaryKeyField model.FieldMeta
	var primaryKeyValue reflect.Value
	var columns []string
	var placeholders []string
	var args []any

	for _, field := range meta.Fields {
		fieldValue := structValue.FieldByName(field.Name)
		if !fieldValue.IsValid() {
			return fmt.Errorf("tango db: field %q not found on %s", field.Name, meta.Name)
		}

		if field.PrimaryKey {
			primaryKeyField = field
			primaryKeyValue = fieldValue
			if fieldValue.IsZero() {
				continue
			}
		}

		columns = append(columns, s.ident(field.Name))
		placeholders = append(placeholders, placeholder(s.dialect, len(placeholders)+1))
		args = append(args, columnValue(field, fieldValue, s.dialect))
	}

	needsBackfill := primaryKeyField.Name != "" && primaryKeyValue.IsZero()

	if s.dialect.returnsInsertedKey() && needsBackfill {
		query := fmt.Sprintf(
			"INSERT INTO %s (%s) VALUES (%s) RETURNING %s",
			tableName,
			strings.Join(columns, ", "),
			strings.Join(placeholders, ", "),
			s.ident(primaryKeyField.Name),
		)

		var id int64
		if err := s.conn().QueryRowContext(ctx, query, args...).Scan(&id); err != nil {
			return err
		}

		return setPrimaryKeyValue(primaryKeyValue, id)
	}

	query := fmt.Sprintf(
		"INSERT INTO %s (%s) VALUES (%s)",
		tableName,
		strings.Join(columns, ", "),
		strings.Join(placeholders, ", "),
	)

	if s.dialect.returnsInsertedKey() && primaryKeyField.Name != "" {
		if id, ok := explicitIntegerID(primaryKeyValue); ok {
			return s.insertWithExplicitID(ctx, meta, primaryKeyField, id, func(tx execer) error {
				_, err := tx.ExecContext(ctx, query, args...)
				return err
			})
		}
	}

	result, err := s.conn().ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}

	if !needsBackfill {
		return nil
	}

	id, err := result.LastInsertId()
	if err != nil {
		return err
	}

	return setPrimaryKeyValue(primaryKeyValue, id)
}

// advanceSequenceSQL moves a PostgreSQL column's serial sequence up to $3
// when that is past the sequence's last handed-out value, and never moves it
// backwards. $1 is the table name as PostgreSQL parses it (quoted, so a
// reserved-word table works) and $2 the column name, which
// pg_get_serial_sequence takes literally. A column with no sequence (not
// BIGSERIAL) is left alone.
const advanceSequenceSQL = `SELECT setval(seq, $3)
FROM (SELECT pg_get_serial_sequence($1, $2)::regclass AS seq) AS s
WHERE seq IS NOT NULL AND $3 > COALESCE(pg_sequence_last_value(seq), 0)`

// insertWithExplicitID runs insert, a PostgreSQL insert whose integer primary key
// the caller supplied, then advances the column's sequence past it, so a
// later Create without an ID cannot be handed the same value (SQLite's
// AUTOINCREMENT already does this). The table lock, held until commit, keeps
// any other insert into the table from drawing a sequence value between
// reading the sequence and setting it, so the sequence never moves
// backwards. Only this path takes it: Creates without an ID use the
// sequence alone and are not serialised.
func (s *Store) insertWithExplicitID(ctx context.Context, meta model.ModelMeta, pkField model.FieldMeta, id int64, insert func(tx execer) error) error {
	return s.withTx(ctx, func(tx execer) error {
		tableName := s.ident(meta.Name)
		if _, err := tx.ExecContext(ctx, "LOCK TABLE "+tableName+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return fmt.Errorf("tango db: lock %s for explicit-ID insert: %w", meta.Name, err)
		}
		if err := insert(tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, advanceSequenceSQL, tableName, ColumnName(pkField.Name), id); err != nil {
			return fmt.Errorf("tango db: advance %s.%s sequence: %w", meta.Name, pkField.Name, err)
		}
		return nil
	})
}

// withTx runs fn in a transaction of its own, or, on a Store already bound to
// one (see InTx), on that transaction, leaving its commit to the owner.
func (s *Store) withTx(ctx context.Context, fn func(tx execer) error) error {
	if s.tx != nil {
		return fn(s.tx)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

// explicitIntegerID returns a caller-supplied integer primary key as an
// int64, the only kind of key a sequence can be advanced to. It reports
// false for any other kind and for a uint too large for a BIGINT column
// (the insert itself rejects that).
func explicitIntegerID(value reflect.Value) (int64, bool) {
	if !value.IsValid() {
		return 0, false
	}
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if value.Uint() > math.MaxInt64 {
			return 0, false
		}
		return int64(value.Uint()), true
	}
	return 0, false
}

// Get selects the row matching pk and scans it into dest.
func (s *Store) Get(ctx context.Context, meta model.ModelMeta, pk any, dest any) error {
	value := reflect.ValueOf(dest)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return fmt.Errorf("tango db: Get destination must be a non-nil pointer")
	}
	structValue := value.Elem()

	primaryKeyField, err := findPrimaryKeyField(meta)
	if err != nil {
		return err
	}

	columns := make([]string, len(meta.Fields))
	for i, field := range meta.Fields {
		columns[i] = s.ident(field.Name)
	}

	query := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = %s",
		strings.Join(columns, ", "),
		s.ident(meta.Name),
		s.ident(primaryKeyField.Name),
		placeholder(s.dialect, 1),
	)
	if live, ok := s.liveCondition(meta); ok {
		query += " AND " + live
	}

	row := s.conn().QueryRowContext(ctx, query, pk)
	if err := scanFieldsInto(row, structValue, meta.Fields); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %v", ErrNotFound, pk)
		}
		return err
	}

	return nil
}

// Update writes dest's current field values to the row matching its
// primary key. It never writes a tango:"created" field or the
// tango:"deleted" mark, and a soft-deleted row is ErrNotFound: only Delete
// and Restore move the mark.
func (s *Store) Update(ctx context.Context, meta model.ModelMeta, dest any) error {
	value := reflect.ValueOf(dest)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return fmt.Errorf("tango db: Update destination must be a non-nil pointer")
	}
	structValue := value.Elem()

	if err := s.validateForWrite(ctx, meta, structValue); err != nil {
		return err
	}
	if err := fillUpdateTimestamp(meta, structValue, s.now()); err != nil {
		return err
	}

	primaryKeyField, err := findPrimaryKeyField(meta)
	if err != nil {
		return err
	}
	primaryKeyValue := structValue.FieldByName(primaryKeyField.Name).Interface()

	var assignments []string
	var args []any
	for _, field := range meta.Fields {
		if field.PrimaryKey || field.Created || field.Deleted {
			continue // a creation time is written once, by Create; the deleted mark only by Delete and Restore
		}
		fieldValue := structValue.FieldByName(field.Name)
		if !fieldValue.IsValid() {
			return fmt.Errorf("tango db: field %q not found on %s", field.Name, meta.Name)
		}
		assignments = append(assignments, s.ident(field.Name)+" = "+placeholder(s.dialect, len(assignments)+1))
		args = append(args, columnValue(field, fieldValue, s.dialect))
	}
	args = append(args, primaryKeyValue)

	query := fmt.Sprintf(
		"UPDATE %s SET %s WHERE %s = %s",
		s.ident(meta.Name),
		strings.Join(assignments, ", "),
		s.ident(primaryKeyField.Name),
		placeholder(s.dialect, len(assignments)+1),
	)
	if live, tagged := s.liveCondition(meta); tagged {
		query += " AND " + live // a soft-deleted row is not found
	}

	result, err := s.conn().ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: %v", ErrNotFound, primaryKeyValue)
	}

	return nil
}

// Delete removes the row matching pk. If UseModels has been called, it first
// cascades: every row of every other registered model that references this
// one via a foreign key field is deleted first (recursively), all inside one
// transaction, before the target row itself is removed. See UseModels.
//
// A model with a tango:"deleted" field is soft-deleted instead: the row is
// marked, not removed, and the cascade marks the rows that reference it. See
// softDelete, Restore and HardDelete.
func (s *Store) Delete(ctx context.Context, meta model.ModelMeta, pk any) error {
	if field, tagged := lifecycle.Deleted(meta); tagged {
		return s.softDelete(ctx, meta, field, pk)
	}
	return s.hardDelete(ctx, meta, pk)
}

// hardDelete is the physical delete Delete has always done: the row and, with
// UseModels, every row that references it, whether or not it is soft-deleted.
func (s *Store) hardDelete(ctx context.Context, meta model.ModelMeta, pk any) error {
	pkField, err := findPrimaryKeyField(meta)
	if err != nil {
		return err
	}

	if s.models == nil {
		return s.execDelete(ctx, s.conn(), meta, pkField, pk, true)
	}

	return s.withTx(ctx, func(tx execer) error {
		visited := map[string]bool{cascadeKey(meta.Name, pk): true}
		if err := s.cascadeDependents(ctx, tx, meta, pk, visited, storeexec.Cascaded(ctx, pk)); err != nil {
			return err
		}
		return s.execDelete(ctx, tx, meta, pkField, pk, true)
	})
}

// cascadeDependents deletes, recursively, every row of every other
// registered model that references (meta, pk) through a foreign key field —
// but not (meta, pk) itself, which the caller deletes once every dependent
// is gone. visited guards against circular or self-referential foreign keys
// looping forever. observe is told of each dependent before it changes.
func (s *Store) cascadeDependents(ctx context.Context, tx execer, meta model.ModelMeta, pk any, visited map[string]bool, observe func(model.ModelMeta, any) error) error {
	for _, other := range s.models.All() {
		otherPKField, err := findPrimaryKeyField(other)
		if err != nil {
			continue // a model with no primary key can't be deleted from at all
		}

		for _, field := range other.Fields {
			if field.ForeignKey != meta.Name {
				continue
			}

			childPKs, err := s.referencingPrimaryKeys(ctx, tx, other, otherPKField, field, pk)
			if err != nil {
				return err
			}

			for _, childPK := range childPKs {
				key := cascadeKey(other.Name, childPK)
				if visited[key] {
					// A circular reference back to a row this cascade is
					// already deleting. Clear it, or the database's
					// REFERENCES constraint rejects deleting (meta, pk).
					if err := s.clearReference(ctx, tx, other, otherPKField, field, childPK); err != nil {
						return err
					}
					continue
				}
				visited[key] = true

				if err := observe(other, childPK); err != nil {
					return err
				}
				if err := s.cascadeDependents(ctx, tx, other, childPK, visited, observe); err != nil {
					return err
				}
				if err := s.execDelete(ctx, tx, other, otherPKField, childPK, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// clearReference sets fkField to NULL on the row of model other whose
// primary key is pk. The cascade uses it only on rows it is about to delete
// anyway, and NULL is how an unset foreign key is stored (see columnValue).
func (s *Store) clearReference(ctx context.Context, tx execer, other model.ModelMeta, otherPKField model.FieldMeta, fkField model.FieldMeta, pk any) error {
	query := fmt.Sprintf(
		"UPDATE %s SET %s = NULL WHERE %s = %s",
		s.ident(other.Name),
		s.ident(fkField.Name),
		s.ident(otherPKField.Name),
		placeholder(s.dialect, 1),
	)
	_, err := tx.ExecContext(ctx, query, pk)
	return err
}

// referencingPrimaryKeys returns the primary key of every row in model other
// whose foreign key field equals pk.
func (s *Store) referencingPrimaryKeys(ctx context.Context, tx execer, other model.ModelMeta, otherPKField model.FieldMeta, fkField model.FieldMeta, pk any) ([]any, error) {
	query := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = %s",
		s.ident(otherPKField.Name),
		s.ident(other.Name),
		s.ident(fkField.Name),
		placeholder(s.dialect, 1),
	)
	rows, err := tx.QueryContext(ctx, query, pk)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pks []any
	for rows.Next() {
		var v any
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		pks = append(pks, v)
	}
	return pks, rows.Err()
}

// execDelete issues one DELETE statement via exec (either s.db or an active
// transaction). When checkAffected is true, it returns ErrNotFound if no row
// matched — used only for the caller-specified target row; cascaded rows
// are known to exist (found by referencingPrimaryKeys) so skip the check.
func (s *Store) execDelete(ctx context.Context, exec execer, meta model.ModelMeta, pkField model.FieldMeta, pk any, checkAffected bool) error {
	query := fmt.Sprintf(
		"DELETE FROM %s WHERE %s = %s",
		s.ident(meta.Name),
		s.ident(pkField.Name),
		placeholder(s.dialect, 1),
	)

	result, err := exec.ExecContext(ctx, query, pk)
	if err != nil {
		return err
	}
	if !checkAffected {
		return nil
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: %v", ErrNotFound, pk)
	}
	return nil
}

func cascadeKey(modelName string, pk any) string {
	return modelName + ":" + fmt.Sprint(pk)
}

// List selects rows into dest (a pointer to a slice of the model struct),
// applying query's Where, Any, Limit, Offset, and OrderBy.
func (s *Store) List(ctx context.Context, meta model.ModelMeta, query Query, dest any) error {
	value := reflect.ValueOf(dest)
	if value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Kind() != reflect.Slice {
		return fmt.Errorf("tango db: List destination must be a non-nil pointer to a slice")
	}
	tree, err := s.resolvePreload(meta, query)
	if err != nil {
		return err
	}
	return s.withPreloadTx(ctx, tree, func(read *Store) error {
		return read.listInto(ctx, meta, query, value.Elem(), tree)
	})
}

// listInto runs the read List makes and assigns sliceValue only after every
// relation in tree has loaded. s is the Store the read runs on, which is the
// transaction a dotted request reads in.
func (s *Store) listInto(ctx context.Context, meta model.ModelMeta, query Query, sliceValue reflect.Value, tree preloadTree) error {
	elementType := sliceValue.Type().Elem()

	sqlQuery, args, err := s.selectSQL(meta, query)
	if err != nil {
		return err
	}

	rows, err := s.conn().QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	result := reflect.MakeSlice(sliceValue.Type(), 0, 0)
	for rows.Next() {
		element := reflect.New(elementType).Elem()
		if err := scanFieldsInto(rows, element, meta.Fields); err != nil {
			return err
		}
		result = reflect.Append(result, element)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// The row read must close before any relation read starts on the same
	// connection; the caller's slice is assigned only after every relation loads.
	if err := rows.Close(); err != nil {
		return err
	}
	if err := s.preloadRows(ctx, meta, result, tree.roots); err != nil {
		return err
	}

	sliceValue.Set(result)

	return nil
}

// Count returns the number of rows matching query's Where and Any conditions.
// Limit, Offset, and OrderBy do not affect the total.
func (s *Store) Count(ctx context.Context, meta model.ModelMeta, query Query) (int, error) {
	whereSQL, args, err := s.whereClause(meta, query)
	if err != nil {
		return 0, err
	}
	sqlQuery := "SELECT COUNT(*) FROM " + s.ident(meta.Name) + whereSQL
	var count int
	if err := s.conn().QueryRowContext(ctx, sqlQuery, args...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// rowScanner is satisfied by both *sql.Row and *sql.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

// scanFieldsInto scans one row's columns, in meta.Fields order, into the
// corresponding fields of structValue.
func scanFieldsInto(scanner rowScanner, structValue reflect.Value, fields []model.FieldMeta) error {
	targets := make([]reflect.Value, len(fields))
	for i, field := range fields {
		fieldValue := structValue.FieldByName(field.Name)
		if !fieldValue.IsValid() {
			return fmt.Errorf("tango db: field %q not found on %s", field.Name, structValue.Type())
		}
		targets[i] = fieldValue
	}

	if err := scanNullAsZero(scanner, targets); err != nil {
		return err
	}
	atFieldScale(structValue, fields)
	return nil
}

// columnValue is the value written for field. A foreign key field left at
// its zero value is unset, so it is written as NULL: the database's
// REFERENCES constraint accepts NULL but would reject a reference to a
// nonexistent row 0.
func columnValue(field model.FieldMeta, fieldValue reflect.Value, dialect Dialect) any {
	if field.ForeignKey != "" && fieldValue.IsZero() {
		return nil
	}
	if field.Type == decimalType {
		// validateDecimals has already refused a value that does not fit, so
		// this writes the number at the column's scale: "12.50" for 12.5.
		if exact, fits := columnDecimal(field, fieldValue.Interface().(model.Decimal)); fits {
			return exact.String()
		}
	}
	return argumentValue(dialect, fieldValue.Interface())
}

// argumentValue is value as the dialect's driver should receive it. A zero
// time.Time is written as NULL on every dialect, so an unset time has one
// stored form, and NULL reads back as the zero time. A zero time is not a
// year-0001 instant: the zero value and NULL mean the same thing.
func argumentValue(dialect Dialect, value any) any {
	if t, ok := value.(time.Time); ok && t.IsZero() {
		return nil
	}
	return value
}

// scanNullAsZero scans one row into fields, reading SQL NULL as the field's
// Go zero value. tanGO has no nullable field type, so NULL and zero mean
// the same thing: an unset foreign key is stored as NULL, and a column
// added to a table that already had rows is NULL in those rows.
//
// Each field is scanned through a pointer-to-pointer, which database/sql
// sets to nil for NULL and allocates otherwise, applying its usual type
// conversions. Pointer fields already have a NULL representation (nil), so
// they are scanned into directly.
func scanNullAsZero(scanner rowScanner, fields []reflect.Value) error {
	holders := make([]reflect.Value, len(fields))
	pointers := make([]any, len(fields))
	for i, field := range fields {
		if field.Kind() == reflect.Pointer {
			pointers[i] = field.Addr().Interface()
			continue
		}
		holders[i] = reflect.New(reflect.PointerTo(field.Type()))
		pointers[i] = holders[i].Interface()
	}

	if err := scanner.Scan(pointers...); err != nil {
		return err
	}

	for i, holder := range holders {
		if !holder.IsValid() {
			normalizeTimePointer(fields[i])
			continue
		}
		if value := holder.Elem(); value.IsNil() {
			fields[i].SetZero()
		} else {
			fields[i].Set(value.Elem())
			normalizeTime(fields[i])
		}
	}
	return nil
}

var timeType = reflect.TypeFor[time.Time]()

// normalizeTime converts a scanned time.Time field to UTC. Drivers disagree
// on the zone they read a time back in (pgx uses the process's local zone
// for TIMESTAMPTZ, modernc.org/sqlite the zone stored in the text), so
// without this the same stored instant would come back, and serialise,
// differently per dialect and per machine.
func normalizeTime(field reflect.Value) {
	if field.Type() == timeType {
		field.Set(reflect.ValueOf(field.Interface().(time.Time).UTC()))
	}
}

// normalizeTimePointer is normalizeTime for a non-nil *time.Time field.
func normalizeTimePointer(field reflect.Value) {
	if field.Type().Elem() != timeType || field.IsNil() {
		return
	}
	utc := field.Elem().Interface().(time.Time).UTC()
	field.Set(reflect.ValueOf(&utc))
}

// findPrimaryKeyField returns the FieldMeta flagged PrimaryKey in meta.
func findPrimaryKeyField(meta model.ModelMeta) (model.FieldMeta, error) {
	if field, ok := modelmeta.PrimaryKey(meta); ok {
		return field, nil
	}
	return model.FieldMeta{}, fmt.Errorf("tango db: model %s has no primary key field", meta.Name)
}

func setPrimaryKeyValue(value reflect.Value, id int64) error {
	if !value.CanSet() {
		return fmt.Errorf("tango db: primary key field cannot be set")
	}

	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if value.OverflowInt(id) {
			return fmt.Errorf("tango db: generated id %d overflows %s", id, value.Type())
		}
		value.SetInt(id)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if id < 0 || value.OverflowUint(uint64(id)) {
			return fmt.Errorf("tango db: generated id %d overflows %s", id, value.Type())
		}
		value.SetUint(uint64(id))
	case reflect.String:
		value.SetString(strconv.FormatInt(id, 10))
	default:
		return fmt.Errorf("tango db: cannot backfill generated id into %s", value.Type())
	}

	return nil
}

// QueryRow executes sql with args and scans the single resulting row into
// dest (a pointer to a struct), matching returned columns to struct fields
// by name (case-insensitively). It returns an error wrapping ErrNotFound
// when the query yields no rows.
//
// sqlQuery must use the placeholder syntax matching this Store's configured
// Dialect ("?" for SQLite, "$1", "$2", ... for Postgres) — QueryRow does not
// translate or validate placeholder syntax between dialects.
func (s *Store) QueryRow(ctx context.Context, dest any, sqlQuery string, args ...any) error {
	value := reflect.ValueOf(dest)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return fmt.Errorf("tango db: QueryRow destination must be a non-nil pointer")
	}

	bound, err := rawArguments(s.dialect, args)
	if err != nil {
		return err
	}
	rows, err := s.conn().QueryContext(ctx, sqlQuery, bound...)
	if err != nil {
		return err
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return fmt.Errorf("%w: query returned no rows", ErrNotFound)
	}

	if err := scanColumnsInto(rows, value.Elem()); err != nil {
		return err
	}

	return rows.Err()
}

// Query executes sql with args and appends one scanned element per
// resulting row into dest (a pointer to a slice of structs), matching
// returned columns to struct fields by name (case-insensitively). A query
// matching no rows leaves dest an empty, non-nil slice with a nil error.
//
// sqlQuery must use the placeholder syntax matching this Store's configured
// Dialect ("?" for SQLite, "$1", "$2", ... for Postgres) — Query does not
// translate or validate placeholder syntax between dialects.
func (s *Store) Query(ctx context.Context, dest any, sqlQuery string, args ...any) error {
	value := reflect.ValueOf(dest)
	if value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Kind() != reflect.Slice {
		return fmt.Errorf("tango db: Query destination must be a non-nil pointer to a slice")
	}
	sliceValue := value.Elem()
	elementType := sliceValue.Type().Elem()

	bound, err := rawArguments(s.dialect, args)
	if err != nil {
		return err
	}
	rows, err := s.conn().QueryContext(ctx, sqlQuery, bound...)
	if err != nil {
		return err
	}
	defer rows.Close()

	result := reflect.MakeSlice(sliceValue.Type(), 0, 0)
	for rows.Next() {
		element := reflect.New(elementType).Elem()
		if err := scanColumnsInto(rows, element); err != nil {
			return err
		}
		result = reflect.Append(result, element)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	sliceValue.Set(result)

	return nil
}

// scanColumnsInto scans one row of rows into structValue, matching each
// returned column name to a struct field by name (case-insensitively).
// It returns an error if a column has no corresponding field.
func scanColumnsInto(rows *sql.Rows, structValue reflect.Value) error {
	columns, err := rows.Columns()
	if err != nil {
		return err
	}

	structType := structValue.Type()
	targets := make([]reflect.Value, len(columns))
	for i, column := range columns {
		fieldValue, err := findFieldByColumn(structValue, structType, column)
		if err != nil {
			return err
		}
		targets[i] = fieldValue
	}

	return scanNullAsZero(rows, targets)
}

// findFieldByColumn locates the struct field matching column, comparing
// column against each exported field's Go name and its ColumnName-derived
// snake_case form, both case-insensitively — so a raw query selecting
// tanGO's own generated column names (e.g. session_key) matches the
// corresponding Go field (SessionKey) without requiring an "AS FieldName"
// alias, while a query that already aliases to (or happens to match) the
// bare Go field name keeps working exactly as before.
func findFieldByColumn(structValue reflect.Value, structType reflect.Type, column string) (reflect.Value, error) {
	for i := 0; i < structType.NumField(); i++ {
		field := structType.Field(i)
		if !field.IsExported() {
			continue
		}
		if strings.EqualFold(field.Name, column) || strings.EqualFold(ColumnName(field.Name), column) {
			return structValue.Field(i), nil
		}
	}
	return reflect.Value{}, fmt.Errorf("tango db: column %q has no corresponding field on %s", column, structType)
}

// ColumnName derives the database table or column name for a Go identifier.
func ColumnName(name string) string {
	var builder strings.Builder
	runes := []rune(name)

	for index, r := range runes {
		if unicode.IsUpper(r) {
			if index > 0 && shouldInsertUnderscore(runes, index) {
				builder.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		builder.WriteRune(r)
	}

	return builder.String()
}

func shouldInsertUnderscore(runes []rune, index int) bool {
	previous := runes[index-1]
	if unicode.IsLower(previous) || unicode.IsDigit(previous) {
		return true
	}

	if index+1 < len(runes) && unicode.IsLower(runes[index+1]) {
		return true
	}

	return false
}
