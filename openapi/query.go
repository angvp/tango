package openapi

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/angvp/tango/internal/input"
	"github.com/angvp/tango/internal/modeltype"
)

// queryParameters describes the fields of a struct as query parameters. A field
// is named by its `query:"name"` tag, or its lower-cased Go name, and is
// required when the tag says `query:"name,required"`. A field of `query:"-"`
// is left out. A doc:"..." tag is the parameter's description.
func queryParameters(sample any, known *schemas) ([]map[string]any, error) {
	t := reflect.TypeOf(sample)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%s must be a struct whose fields are the query parameters", t)
	}
	var out []map[string]any
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		tag := field.Tag.Get("query")
		if tag == "-" {
			continue
		}
		name, rest, _ := strings.Cut(tag, ",")
		if name == "" {
			name = strings.ToLower(field.Name)
		}
		element := field.Type
		for element.Kind() == reflect.Pointer {
			element = element.Elem()
		}
		if element.Kind() == reflect.Struct && element != timeType && element != modeltype.Date && element != decimalType {
			return nil, fmt.Errorf("%s.%s: a query parameter cannot be a struct", t.Name(), field.Name)
		}
		schema, err := known.forQueryType(field.Type)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", t.Name(), field.Name, err)
		}
		param := map[string]any{
			"name": name, "in": "query", "required": strings.Contains(","+rest+",", ",required,"), "schema": schema,
		}
		if rules, err := input.FieldRules(field); err == nil && rules != nil {
			applyRules(schema, field.Type, rules)
		}
		describeField(param, field)
		out = append(out, param)
	}
	return out, nil
}

// forQueryType is forType for a query parameter. A query value is a string
// and is never an unset date, so a Date is not nullable here.
func (s *schemas) forQueryType(t reflect.Type) (map[string]any, error) {
	base := t
	for base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	if base == modeltype.Date {
		return s.forNonPointer(base)
	}
	return s.forType(t)
}
