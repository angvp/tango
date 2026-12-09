package db

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/angvp/tango/model"
)

// ErrUpsertTarget reports conflict columns Upsert cannot use: not exactly
// the primary key or one declared unique key, a primary key that does not
// fit the target, or, on MySQL, a table with another unique key that could
// also fire, or a model with a soft-delete field.
var ErrUpsertTarget = errors.New("tango db: invalid upsert conflict target")

// UpsertOption configures Store.Upsert.
type UpsertOption func(*upsertConfig)

type upsertConfig struct {
	add []string
}

// UpsertAdd marks numeric fields (by Go field name) to increment on conflict
// instead of overwriting them (col = col + inserted). Fields must be numeric
// and cannot be the primary key, Created, Updated, or part of conflict.
func UpsertAdd(fields ...string) UpsertOption {
	return func(c *upsertConfig) { c.add = append(c.add, fields...) }
}

// Upsert inserts dest, or, when a row with the same values in conflict
// already exists, updates that row instead, in one statement. conflict
// names, by Go field name, the primary key or one unique key the model
// declares (a unique field or a model.Unique index); anything else fails
// with ErrUpsertTarget before any SQL.
//
// The update writes every field except the primary key, the conflict
// columns and the created field, and sets the updated field to now. On a
// unique key, dest's primary key must be zero; on the primary key, it must
// be set. Afterwards dest holds the row's primary key and, for a model with
// a created field, the stored creation time. Values are validated as
// Create validates them.
//
// On MySQL, whose upsert fires on any unique key, a model that declares a
// unique key other than the target is refused with ErrUpsertTarget, as is a
// model with a soft-delete field.
//
// UpsertAdd fields are added to the stored value on conflict instead of
// overwriting it, and dest receives the resulting values.
func (s *Store) Upsert(ctx context.Context, meta model.ModelMeta, dest any, conflict []string, opts ...UpsertOption) error {
	var cfg upsertConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	value := reflect.ValueOf(dest)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return errors.New("tango db: Upsert destination must be a non-nil pointer")
	}
	structValue := value.Elem()
	if structValue.Kind() != reflect.Struct {
		return errors.New("tango db: Upsert destination must be a pointer to a struct")
	}
	if err := checkModelFields(meta, structValue.Type()); err != nil {
		return err
	}
	if _, softDeleted := deletedField(meta); softDeleted {
		return fmt.Errorf("%w: %s has a soft-delete field, which Upsert does not support", ErrUpsertTarget, meta.Name)
	}
	pkField, err := findPrimaryKeyField(meta)
	if err != nil {
		return err
	}
	pkValue := structValue.FieldByName(pkField.Name)
	onPK, err := s.checkUpsertTarget(meta, conflict, pkField, pkValue)
	if err != nil {
		return err
	}
	if err := checkUpsertAdd(meta, structValue.Type(), conflict, cfg.add); err != nil {
		return err
	}
	if err := s.validateForWrite(ctx, meta, structValue); err != nil {
		return err
	}
	now := s.now()
	if err := fillCreateTimestamps(meta, structValue, now); err != nil {
		return err
	}
	if err := fillUpdateTimestamp(meta, structValue, now); err != nil {
		return err
	}
	if err := s.runUpsert(ctx, meta, structValue, conflict, cfg.add, pkField, pkValue, onPK); err != nil {
		return err
	}
	return s.readBackUpsert(ctx, meta, structValue, pkValue, cfg.add)
}

// validateForWrite runs Create's checks.
func (s *Store) validateForWrite(ctx context.Context, meta model.ModelMeta, structValue reflect.Value) error {
	if err := validateLengths(meta, structValue, s.dialect); err != nil {
		return err
	}
	if err := validateDecimals(meta, structValue, s.dialect); err != nil {
		return err
	}
	if err := validateJSON(meta, structValue); err != nil {
		return err
	}
	return s.validateForeignKeys(ctx, meta, structValue)
}

// checkUpsertTarget reports whether conflict is the primary key, or fails
// when it is no usable key.
func (s *Store) checkUpsertTarget(meta model.ModelMeta, conflict []string, pkField model.FieldMeta, pkValue reflect.Value) (bool, error) {
	keys := uniqueKeys(meta, pkField)
	target := slices.IndexFunc(keys, func(key []string) bool { return sameColumns(key, conflict) })
	if target < 0 {
		return false, fmt.Errorf("%w: %s declares no unique key on %v", ErrUpsertTarget, meta.Name, conflict)
	}
	onPK := target == 0
	switch {
	case onPK && pkValue.IsZero():
		return false, fmt.Errorf("%w: an upsert on %s's primary key needs it set", ErrUpsertTarget, meta.Name)
	case !onPK && !pkValue.IsZero():
		return false, fmt.Errorf("%w: an upsert on a unique key of %s needs a zero primary key", ErrUpsertTarget, meta.Name)
	case s.dialect == MySQL && len(keys) > 2:
		return false, fmt.Errorf("%w: on MySQL, %s has more than one unique key, so the upsert could update the wrong row", ErrUpsertTarget, meta.Name)
	case s.dialect == MySQL && onPK && len(keys) > 1:
		return false, fmt.Errorf("%w: on MySQL, %s has a unique key besides its primary key, so the upsert could update the wrong row", ErrUpsertTarget, meta.Name)
	}
	return onPK, nil
}

// uniqueKeys lists the primary key first, then every declared unique key.
func uniqueKeys(meta model.ModelMeta, pkField model.FieldMeta) [][]string {
	keys := [][]string{{pkField.Name}}
	for _, field := range meta.Fields {
		if field.Unique && !field.PrimaryKey {
			keys = append(keys, []string{field.Name})
		}
	}
	for _, index := range meta.Indexes {
		if index.Unique {
			keys = append(keys, index.Fields)
		}
	}
	return keys
}

func sameColumns(key, conflict []string) bool {
	if len(key) != len(conflict) {
		return false
	}
	return slices.Equal(slices.Sorted(slices.Values(key)), slices.Sorted(slices.Values(conflict)))
}

func checkUpsertAdd(meta model.ModelMeta, structType reflect.Type, conflict, add []string) error {
	for _, name := range add {
		index := slices.IndexFunc(meta.Fields, func(f model.FieldMeta) bool { return f.Name == name })
		if index < 0 {
			return fmt.Errorf("%w: %s has no field %q", ErrUpsertTarget, meta.Name, name)
		}
		field := meta.Fields[index]
		if field.PrimaryKey || field.Created || field.Updated || slices.Contains(conflict, name) {
			return fmt.Errorf("%w: UpsertAdd cannot target %q on %s", ErrUpsertTarget, name, meta.Name)
		}
		sf, ok := structType.FieldByName(name)
		if !ok || !isNumericType(sf.Type) {
			return fmt.Errorf("%w: UpsertAdd field %q on %s is not numeric", ErrUpsertTarget, name, meta.Name)
		}
	}
	return nil
}

func isNumericType(t reflect.Type) bool {
	if t == reflect.TypeFor[model.Decimal]() {
		return true
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

func (s *Store) runUpsert(ctx context.Context, meta model.ModelMeta, structValue reflect.Value, conflict, add []string, pkField model.FieldMeta, pkValue reflect.Value, onPK bool) error {
	query, args := s.upsertSQL(meta, structValue, conflict, add, pkField, onPK)
	if onPK {
		if s.dialect == Postgres {
			if id, ok := explicitIntegerID(pkValue); ok {
				return s.insertWithExplicitID(ctx, meta, pkField, id, query, args)
			}
		}
		_, err := s.conn().ExecContext(ctx, query, args...)
		return err
	}
	if s.dialect == MySQL {
		result, err := s.conn().ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		return setPrimaryKeyValue(pkValue, id)
	}
	var id int64
	if err := s.conn().QueryRowContext(ctx, query+" RETURNING "+s.ident(pkField.Name), args...).Scan(&id); err != nil {
		return err
	}
	return setPrimaryKeyValue(pkValue, id)
}

// upsertSQL builds the statement. On a unique key the primary key column
// is left out, so the database assigns it on insert.
func (s *Store) upsertSQL(meta model.ModelMeta, structValue reflect.Value, conflict, add []string, pkField model.FieldMeta, onPK bool) (string, []any) {
	var columns, placeholders, updates []string
	var args []any
	tableName := s.ident(meta.Name)
	newRow := "excluded"
	if s.dialect == MySQL {
		newRow = "tango_new"
	}
	for _, field := range meta.Fields {
		if field.PrimaryKey && !onPK {
			continue
		}
		column := s.ident(field.Name)
		columns = append(columns, column)
		placeholders = append(placeholders, placeholder(s.dialect, len(placeholders)+1))
		args = append(args, columnValue(field, structValue.FieldByName(field.Name), s.dialect))
		if field.PrimaryKey || field.Created || slices.Contains(conflict, field.Name) {
			continue
		}
		if slices.Contains(add, field.Name) {
			// Qualified by table: MySQL finds a bare column ambiguous
			// next to the new-row alias.
			updates = append(updates, column+" = "+tableName+"."+column+" + "+newRow+"."+column)
			continue
		}
		updates = append(updates, column+" = "+newRow+"."+column)
	}
	pk := s.ident(pkField.Name)
	insert := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", s.ident(meta.Name), strings.Join(columns, ", "), strings.Join(placeholders, ", "))
	if s.dialect == MySQL {
		if !onPK {
			updates = append(updates, pk+" = LAST_INSERT_ID("+pk+")")
		} else if len(updates) == 0 {
			updates = append(updates, pk+" = "+pk)
		}
		return insert + " AS " + newRow + " ON DUPLICATE KEY UPDATE " + strings.Join(updates, ", "), args
	}
	if len(updates) == 0 {
		first := s.ident(conflict[0])
		updates = append(updates, first+" = "+newRow+"."+first)
	}
	targets := make([]string, len(conflict))
	for i, name := range conflict {
		targets[i] = s.ident(name)
	}
	return insert + " ON CONFLICT (" + strings.Join(targets, ", ") + ") DO UPDATE SET " + strings.Join(updates, ", "), args
}

// readBackUpsert copies the stored creation time and any UpsertAdd fields into
// dest, since an update keeps Created and increments UpsertAdd columns in SQL.
func (s *Store) readBackUpsert(ctx context.Context, meta model.ModelMeta, structValue reflect.Value, pkValue reflect.Value, add []string) error {
	createdIndex := slices.IndexFunc(meta.Fields, func(field model.FieldMeta) bool { return field.Created })
	if createdIndex < 0 && len(add) == 0 {
		return nil
	}
	stored := reflect.New(structValue.Type())
	if err := s.Get(ctx, meta, pkValue.Interface(), stored.Interface()); err != nil {
		return err
	}
	if createdIndex >= 0 {
		name := meta.Fields[createdIndex].Name
		structValue.FieldByName(name).Set(stored.Elem().FieldByName(name))
	}
	for _, name := range add {
		structValue.FieldByName(name).Set(stored.Elem().FieldByName(name))
	}
	return nil
}

// checkModelFields verifies that structType has every field declared in meta.
func checkModelFields(meta model.ModelMeta, structType reflect.Type) error {
	for _, field := range meta.Fields {
		if _, ok := structType.FieldByName(field.Name); !ok {
			return fmt.Errorf("tango db: field %q not found on %s", field.Name, meta.Name)
		}
	}
	return nil
}
