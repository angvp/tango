package db

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"

	"github.com/angvp/tango/internal/modelmeta"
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
	// Sum is the sum of an integer sum field. DecimalSum is the sum of a
	// model.Decimal sum field, at the column's scale; the other is 0.
	Sum        int64
	DecimalSum model.Decimal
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

// SumDecimal adds a model.Decimal field over the rows query matches, exactly,
// at the column's scale, and returns 0 when none match. It honours the query
// like Sum.
func (s *Store) SumDecimal(ctx context.Context, meta model.ModelMeta, field string, query Query) (model.Decimal, error) {
	column, err := decimalField(meta, field)
	if err != nil {
		return model.Decimal{}, err
	}
	whereSQL, args, err := s.whereClause(meta, query)
	if err != nil {
		return model.Decimal{}, err
	}
	sqlQuery := "SELECT " + s.decimalSumSQL(column) + " FROM " + s.ident(meta.Name) + whereSQL
	var total model.Decimal
	if err := s.conn().QueryRowContext(ctx, sqlQuery, args...).Scan(&total); err != nil {
		return model.Decimal{}, err
	}
	return s.atColumnScale(column, total)
}

// decimalSumSQL is the SQL that adds a decimal column. SQLite keeps a NUMERIC
// value as a float, and a float sum loses cents past 2^53, so there each value
// is turned into its whole number of units at the column's scale (exact, as a
// stored value has at most MaxSQLiteDecimalPrecision digits) and those
// integers are added, which SQLite does exactly. The other dialects add
// decimals exactly themselves.
func (s *Store) decimalSumSQL(column model.FieldMeta) string {
	if s.dialect != SQLite {
		return "COALESCE(SUM(" + s.ident(column.Name) + "), 0)"
	}
	return "COALESCE(SUM(CAST(ROUND(" + s.ident(column.Name) + " * 1" + strings.Repeat("0", column.DecimalScale) + ") AS INTEGER)), 0)"
}

// atColumnScale turns what decimalSumSQL returned into a decimal at the
// column's scale: on SQLite a whole number of units, elsewhere the sum itself.
func (s *Store) atColumnScale(column model.FieldMeta, sum model.Decimal) (model.Decimal, error) {
	if s.dialect == SQLite {
		return model.NewDecimal(sum.Unscaled(), column.DecimalScale)
	}
	return sum.Round(column.DecimalScale)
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
	var decimalSum *model.FieldMeta
	if sumField != "" {
		sum, err := sumColumn(meta, sumField)
		if err != nil {
			return nil, err
		}
		sumSQL = "COALESCE(SUM(" + s.ident(sum.Name) + "), 0)"
		if sum.Type == decimalType {
			decimalSum = &sum
			sumSQL = s.decimalSumSQL(sum)
		}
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
		var exactSum model.Decimal
		var sumTarget any = &sum
		if decimalSum != nil {
			sumTarget = &exactSum
		}
		if err := rows.Scan(keyValue.Interface(), &count, sumTarget); err != nil {
			return nil, err
		}
		if decimalSum != nil {
			rounded, err := s.atColumnScale(*decimalSum, exactSum)
			if err != nil {
				return nil, err
			}
			exactSum = rounded
		}
		var k any = reflect.Zero(group.Type).Interface()
		if inner := keyValue.Elem(); !inner.IsNil() {
			k = inner.Elem().Interface()
		}
		groups = append(groups, Group{Key: k, Count: count.Int64, Sum: sum.Int64, DecimalSum: exactSum})
	}
	return groups, rows.Err()
}

func storedField(meta model.ModelMeta, name string) (model.FieldMeta, error) {
	if field, ok := modelmeta.Field(meta, name); ok {
		return field, nil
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
	if field.Type == decimalType {
		return model.FieldMeta{}, &QueryError{Model: meta.Name, Field: name, Reason: fmt.Sprintf("%q is a decimal field; use SumDecimal", name)}
	}
	return model.FieldMeta{}, &QueryError{Model: meta.Name, Field: name, Reason: fmt.Sprintf("%q is not an integer field", name)}
}

// sumColumn finds the field GroupBy adds: an integer or a model.Decimal.
func sumColumn(meta model.ModelMeta, name string) (model.FieldMeta, error) {
	field, err := storedField(meta, name)
	if err != nil {
		return model.FieldMeta{}, err
	}
	if field.Type == decimalType {
		return field, nil
	}
	return integerField(meta, name)
}

func decimalField(meta model.ModelMeta, name string) (model.FieldMeta, error) {
	field, err := storedField(meta, name)
	if err != nil {
		return model.FieldMeta{}, err
	}
	if field.Type != decimalType {
		return model.FieldMeta{}, &QueryError{Model: meta.Name, Field: name, Reason: fmt.Sprintf("%q is not a decimal field", name)}
	}
	return field, nil
}
