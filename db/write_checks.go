package db

import (
	"context"
	"reflect"

	"github.com/angvp/tango/model"
)

// validateForWrite runs the checks every write path makes before it sends a
// row: bounded strings, decimals, JSON text and foreign keys, in that order.
// Create, Update, Upsert and CreateMany all call it, so a new check is added
// here once and no path can skip it.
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
