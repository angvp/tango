package db

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/angvp/tango/model"
)

var decimalType = reflect.TypeFor[model.Decimal]()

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
}

func (e *DecimalRangeError) Error() string {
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
func validateDecimals(meta model.ModelMeta, structValue reflect.Value) error {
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
		if _, fits := columnDecimal(field, d); !fits {
			return &DecimalRangeError{Model: meta.Name, Field: field.Name, Precision: field.DecimalPrecision, Scale: field.DecimalScale, Value: d.String()}
		}
	}
	return nil
}
