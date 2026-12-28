package adminregistry

import (
	"fmt"
	"reflect"
	"time"

	"github.com/angvp/tango/internal/modelmeta"
	"github.com/angvp/tango/model"
)

var (
	timeType    = reflect.TypeOf(time.Time{})
	decimalType = reflect.TypeOf(model.Decimal{})
)

// validateSortable checks that every Sortable entry names a displayed column
// backed by one of the model's own scalar fields, once.
func validateSortable(meta model.ModelMeta, opts Options) error {
	displayed := make(map[string]struct{}, len(opts.ListDisplay))
	for _, name := range opts.ListDisplay {
		displayed[name] = struct{}{}
	}
	seen := make(map[string]struct{}, len(opts.Sortable))
	for _, name := range opts.Sortable {
		if _, dup := seen[name]; dup {
			return fmt.Errorf("tango admin: Sortable lists %q more than once on %s", name, meta.Name)
		}
		seen[name] = struct{}{}

		field, ok := modelmeta.Field(meta, name)
		if !ok {
			if _, synthetic := opts.Display[name]; synthetic {
				return fmt.Errorf("tango admin: Sortable column %q on %s is a Display column with no field to sort by", name, meta.Name)
			}
			return fmt.Errorf("tango admin: Sortable references unknown field %q on %s", name, meta.Name)
		}
		if _, ok := displayed[name]; !ok {
			return fmt.Errorf("tango admin: Sortable field %q on %s is not in ListDisplay", name, meta.Name)
		}
		if err := sortableField(meta, field); err != nil {
			return err
		}
	}
	return nil
}

// sortableField rejects a field whose stored value is not what the operator
// reads in its column (a foreign key shows a label, a JSON field a document)
// or that has no natural order.
func sortableField(meta model.ModelMeta, field model.FieldMeta) error {
	switch {
	case field.ForeignKey != "":
		return fmt.Errorf("tango admin: Sortable field %q on %s is a foreign key, which would sort by key rather than by the label shown", field.Name, meta.Name)
	case field.JSON:
		return fmt.Errorf("tango admin: Sortable field %q on %s is a JSON field", field.Name, meta.Name)
	case field.Type == timeType || field.Type == decimalType:
		return nil
	}
	switch field.Type.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return nil
	}
	return fmt.Errorf("tango admin: Sortable field %q on %s must be a string, number, boolean, time or decimal", field.Name, meta.Name)
}
