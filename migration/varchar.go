package migration

import (
	"fmt"

	"github.com/angvp/tango/model"
)

// validateColumn rejects a column whose Type and Length disagree: varchar
// needs a Length from 1 to model.MaxVarcharLength and no other type may carry
// one. Unknown legacy type tokens keep their silent TEXT fallback, but a
// varchar or length-bearing state is always a loud error.
//
// It also checks the exact-schema fields (see validateExact).
func validateColumn(table string, c Column) error {
	if err := validateLength(table, c.Name, c.Type, c.Length); err != nil {
		return err
	}
	if err := validateDecimal(table, c); err != nil {
		return err
	}
	return validateExact(table, c)
}

// validateDecimal checks that only a decimal column carries a precision and
// scale, and that a decimal column's are within what a Decimal holds.
func validateDecimal(table string, c Column) error {
	if c.Type != "decimal" {
		if c.Precision != 0 || c.Scale != 0 {
			return fmt.Errorf("tango migration: %s.%s: a %s column cannot have a precision or scale", table, c.Name, c.Type)
		}
		return nil
	}
	if c.Precision < 1 || c.Precision > model.MaxDecimalPrecision || c.Scale < 0 || c.Scale > c.Precision {
		return fmt.Errorf("tango migration: %s.%s: decimal needs a precision from 1 to %d and a scale from 0 to the precision, got (%d,%d)", table, c.Name, model.MaxDecimalPrecision, c.Precision, c.Scale)
	}
	return nil
}

func validateLength(table, column, columnType string, length int) error {
	switch {
	case columnType == "varchar" && (length < 1 || length > model.MaxVarcharLength):
		return fmt.Errorf("tango migration: %s.%s: varchar needs a length from 1 to %d, got %d", table, column, model.MaxVarcharLength, length)
	case columnType != "varchar" && length != 0:
		return fmt.Errorf("tango migration: %s.%s: a %s column cannot have a length (%d)", table, column, columnType, length)
	}
	return nil
}

// validateAlterLengths applies validateLength to both ends of a type change.
func validateAlterLengths(s AlterColumnType) error {
	if err := validateLength(s.Table, s.Column, s.From, s.FromLength); err != nil {
		return err
	}
	if err := validateLength(s.Table, s.Column, s.To, s.ToLength); err != nil {
		return err
	}
	if err := validateDecimalResize(s); err != nil {
		return err
	}
	return validateAlterExact(s)
}
