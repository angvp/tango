package shellcore

import (
	"reflect"
	"strings"
	"testing"

	"github.com/angvp/tango/model"
)

type status string

func TestCoerceConvertsOnlyWhatLosesNothing(t *testing.T) {
	price, err := model.ParseDecimal("12.50")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		value  any
		target reflect.Type
		want   any
		err    string
	}{
		{"nil into a pointer", nil, reflect.TypeFor[*string](), (*string)(nil), ""},
		{"nil into a string", nil, reflect.TypeFor[string](), nil, "string cannot be nil"},
		{"text into a decimal", "12.50", reflect.TypeFor[model.Decimal](), price, ""},
		{"text that is no decimal", "cheap", reflect.TypeFor[model.Decimal](), nil, "cheap"},
		{"a whole number into a decimal", 12, reflect.TypeFor[model.Decimal](), nil, "write a decimal as a string"},
		{"a float into a decimal", 12.5, reflect.TypeFor[model.Decimal](), nil, "want model.Decimal, got float64"},
		{"text into a named string", "draft", reflect.TypeFor[status](), status("draft"), ""},
		{"text into a number", "3", reflect.TypeFor[int](), nil, "want int, got string"},
		{"a number into text", 3, reflect.TypeFor[string](), nil, "want string, got int"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := coerce(tt.value, tt.target)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("coerce = %v, want an error containing %q", err, tt.err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got.Interface(), tt.want) {
				t.Fatalf("coerce = %#v, %v; want %#v", got, err, tt.want)
			}
		})
	}
}
