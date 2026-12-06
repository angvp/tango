package db

import (
	"fmt"
	"reflect"
	"time"

	"github.com/angvp/tango/model"
)

// fillCreateTimestamps sets the created and updated fields of a new row to
// now, a single instant, unless the host already set a non-zero value on
// either. The values are written back into the struct so the caller sees what
// was stored.
func fillCreateTimestamps(meta model.ModelMeta, structValue reflect.Value, now time.Time) error {
	for _, field := range meta.Fields {
		if !field.Created && !field.Updated {
			continue
		}
		target := structValue.FieldByName(field.Name)
		if !target.IsValid() {
			return fmt.Errorf("tango db: field %q not found on %s", field.Name, meta.Name)
		}
		if target.IsZero() {
			target.Set(reflect.ValueOf(now))
		}
	}
	return nil
}

// fillUpdateTimestamp sets the updated field to now on every write, replacing
// whatever the struct holds. The created field is not touched here: Update
// leaves its column out of the statement entirely.
func fillUpdateTimestamp(meta model.ModelMeta, structValue reflect.Value, now time.Time) error {
	for _, field := range meta.Fields {
		if !field.Updated {
			continue
		}
		target := structValue.FieldByName(field.Name)
		if !target.IsValid() {
			return fmt.Errorf("tango db: field %q not found on %s", field.Name, meta.Name)
		}
		target.Set(reflect.ValueOf(now))
	}
	return nil
}
