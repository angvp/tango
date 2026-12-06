package db

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"

	"github.com/angvp/tango/model"
)

// Group is one row of a GroupBy result: a distinct value of the grouping
// field, how many rows carry it, and the sum of the sum field over them (0
// when GroupBy was given no sum field).
type Group struct {
	// Key is the grouping field's value, of the field's Go type. A NULL
	// column is the type's zero value.
	Key   any
	Count int64
	Sum   int64
}

// Sum adds an integer field over the rows query matches, and returns 0 when
// none match. It honours Query's Where, Any, Filter and Deleted exactly as
// Count does, so soft-deleted rows are left out by default. The field must be
// a stored integer column; a float is refused, because adding floats is not
// exact (keep money as integer cents).
func (s *Store) Sum(ctx context.Context, meta model.ModelMeta, field string, query Query) (int64, error) {
	column, err := integerField(meta, field)
	if err != nil {
		return 0, err
	}
	whereSQL, args, err := s.whereClause(meta, query)
	if err != nil {
		return 0, err
	}
	sqlQuery := "SELECT COALESCE(SUM(" + s.ident(column.Name) + "), 0) FROM " + s.ident(meta.Name) + whereSQL
	var total sql.NullInt64
	if err := s.conn().QueryRowContext(ctx, sqlQuery, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total.Int64, nil
}

// GroupBy counts the rows query matches per distinct value of groupField,
// and, when sumField is not empty, adds that integer field over each group.
// Groups come back in ascending key order. It honours the query like Sum.
// For anything beyond one grouping field and one sum, write SQL with
// Store.Query.
func (s *Store) GroupBy(ctx context.Context, meta model.ModelMeta, groupField, sumField string, query Query) ([]Group, error) {
	group, err := storedField(meta, groupField)
	if err != nil {
		return nil, err
	}
	sumSQL := "0"
	if sumField != "" {
		sum, err := integerField(meta, sumField)
		if err != nil {
			return nil, err
		}
		sumSQL = "COALESCE(SUM(" + s.ident(sum.Name) + "), 0)"
	}
	whereSQL, args, err := s.whereClause(meta, query)
	if err != nil {
		return nil, err
	}
	key := s.ident(group.Name)
	sqlQuery := "SELECT " + key + ", COUNT(*), " + sumSQL + " FROM " + s.ident(meta.Name) + whereSQL +
		" GROUP BY " + key + " ORDER BY " + key
	rows, err := s.conn().QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups []Group
	for rows.Next() {
		keyValue := reflect.New(reflect.PointerTo(group.Type))
		var count, sum sql.NullInt64
		if err := rows.Scan(keyValue.Interface(), &count, &sum); err != nil {
			return nil, err
		}
		var k any = reflect.Zero(group.Type).Interface()
		if inner := keyValue.Elem(); !inner.IsNil() {
			k = inner.Elem().Interface()
		}
		groups = append(groups, Group{Key: k, Count: count.Int64, Sum: sum.Int64})
	}
	return groups, rows.Err()
}

func storedField(meta model.ModelMeta, name string) (model.FieldMeta, error) {
	for _, field := range meta.Fields {
		if field.Name == name {
			return field, nil
		}
	}
	return model.FieldMeta{}, &QueryError{Model: meta.Name, Field: name, Reason: fmt.Sprintf("%q is not a stored field", name)}
}

func integerField(meta model.ModelMeta, name string) (model.FieldMeta, error) {
	field, err := storedField(meta, name)
	if err != nil {
		return model.FieldMeta{}, err
	}
	switch field.Type.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return field, nil
	}
	return model.FieldMeta{}, &QueryError{Model: meta.Name, Field: name, Reason: fmt.Sprintf("%q is not an integer field", name)}
}
