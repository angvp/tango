package db

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/angvp/tango/model"
)

var decimalType = reflect.TypeFor[model.Decimal]()

// MaxSQLiteDecimalPrecision is the most digits a decimal holds exactly on
// SQLite, which keeps a NUMERIC value that is not a whole number as a 64-bit
// float. Migrations refuse a wider decimal column on SQLite, and Create and
// Update refuse a longer value there, so SQLite never rounds an amount.
const MaxSQLiteDecimalPrecision = 15

// ErrDecimalOutOfRange is matched (with errors.Is) by the error Create and
// Update return when a model.Decimal field holds a value its column cannot
// store exactly: more decimal places than the column's scale, or more digits
// than its precision. The database would round the first and refuse the
// second, so tanGO refuses both the same way on every dialect, before any SQL.
var ErrDecimalOutOfRange = errors.New("tango db: decimal out of range")

// DecimalRangeError is the error behind ErrDecimalOutOfRange.
type DecimalRangeError struct {
	Model     string
	Field     string
	Precision int
	Scale     int
	Value     string
	// SQLite is true when the value fits the column but has more than
	// MaxSQLiteDecimalPrecision digits, which SQLite cannot store exactly.
	SQLite bool
}

func (e *DecimalRangeError) Error() string {
	if e.SQLite {
		return fmt.Sprintf("%v: %s.%s is %s, which has more than the %d digits SQLite stores exactly", ErrDecimalOutOfRange, e.Model, e.Field, e.Value, MaxSQLiteDecimalPrecision)
	}
	return fmt.Sprintf("%v: %s.%s is %s, which does not fit decimal(%d,%d)", ErrDecimalOutOfRange, e.Model, e.Field, e.Value, e.Precision, e.Scale)
}

// Is reports whether target is ErrDecimalOutOfRange.
func (e *DecimalRangeError) Is(target error) bool { return target == ErrDecimalOutOfRange }

// columnDecimal returns d at the column's scale, and whether it fits the
// column: no digit dropped and no more than Precision digits in all.
func columnDecimal(field model.FieldMeta, d model.Decimal) (model.Decimal, bool) {
	exact, err := d.Rescale(field.DecimalScale)
	if err != nil {
		return d, false
	}
	limit := int64(1)
	for i := 0; i < field.DecimalPrecision; i++ {
		limit *= 10
	}
	return exact, exact.Unscaled() > -limit && exact.Unscaled() < limit
}

// validateDecimals checks every model.Decimal field of structValue against its
// column, returning a *DecimalRangeError for the first that does not fit.
func validateDecimals(meta model.ModelMeta, structValue reflect.Value, dialect Dialect) error {
	for _, field := range meta.Fields {
		if field.Type != decimalType {
			continue
		}
		fieldValue := structValue.FieldByName(field.Name)
		if !fieldValue.IsValid() {
			continue
		}
		d, ok := fieldValue.Interface().(model.Decimal)
		if !ok {
			continue
		}
		exact, fits := columnDecimal(field, d)
		if !fits {
			return &DecimalRangeError{Model: meta.Name, Field: field.Name, Precision: field.DecimalPrecision, Scale: field.DecimalScale, Value: d.String()}
		}
		if dialect == SQLite && decimalDigits(exact) > MaxSQLiteDecimalPrecision {
			return &DecimalRangeError{Model: meta.Name, Field: field.Name, Precision: field.DecimalPrecision, Scale: field.DecimalScale, Value: d.String(), SQLite: true}
		}
	}
	return nil
}

// decimalDigits counts the digits of d's unscaled value, the digits a
// database stores for it at its scale (0 has one).
func decimalDigits(d model.Decimal) int {
	n := d.Unscaled()
	digits := 1
	for n >= 10 || n <= -10 {
		n /= 10
		digits++
	}
	return digits
}

// atFieldScale pads every model.Decimal field read into structValue to its
// column's scale. PostgreSQL and MySQL already send the column's scale; SQLite
// sends 0.1 for a NUMERIC(10,2) holding 0.10, so without this the same stored
// value would print differently per dialect.
func atFieldScale(structValue reflect.Value, fields []model.FieldMeta) {
	for _, field := range fields {
		if field.Type != decimalType {
			continue
		}
		fieldValue := structValue.FieldByName(field.Name)
		d, ok := fieldValue.Interface().(model.Decimal)
		if !ok || d.Scale() >= field.DecimalScale {
			continue
		}
		if padded, err := d.Rescale(field.DecimalScale); err == nil {
			fieldValue.Set(reflect.ValueOf(padded))
		}
	}
}
