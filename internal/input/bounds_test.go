package input

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/angvp/tango/model"
)

type limits struct {
	Seats uint8   `query:"seats" check:"min=2,max=8,oneof=2 4 8"`
	Rate  float32 `query:"rate" check:"max=1.5"`
	Host  hostID  `query:"host"`
}

// hostID reads itself from text.
type hostID string

func (h *hostID) UnmarshalText(text []byte) error {
	if len(text) != 3 {
		return errHostLength
	}
	*h = hostID(text)
	return nil
}

var errHostLength = &PathError{Name: "host"}

func TestUnsignedAndCustomParameters(t *testing.T) {
	for query, want := range map[string]string{
		"seats=4&rate=1.5&host=abc": "",
		"seats=1":                   "failed checks: seats",
		"seats=9":                   "failed checks: seats",
		"seats=3":                   "failed checks: seats",
		"seats=1&rate=2":            "failed checks: rate, seats",
		"seats=-1":                  "invalid query parameters: seats",
		"host=abcd&seats=256":       "invalid query parameters: host, seats",
	} {
		err := apply(t, &limits{}, nil, query)
		if got := errorText(err); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	var refused *QueryError
	if err := apply(t, &limits{}, nil, "host=abcd"); !asQuery(err, &refused) || refused.Fields["host"] != "must be a valid value" {
		t.Errorf("host: %v", err)
	}
	if got := (&PathError{Name: "id"}).Error(); got != "path value id is not valid" {
		t.Errorf("PathError = %q", got)
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func asQuery(err error, target **QueryError) bool {
	refused, ok := err.(*QueryError)
	*target = refused
	return ok
}

type checkedPart struct {
	Name string `json:"name" check:"required"`
}

// Every one of these tags would do nothing, or could never pass.
func TestTagsThatCannotWorkAreRefused(t *testing.T) {
	for name, tt := range map[string]struct {
		in   any
		want string
	}{
		"unsigned bounds the wrong way round": {struct {
			N uint `json:"n" check:"min=9,max=2"`
		}{}, "min=9 is over max=2"},
		"a negative bound on an unsigned number": {struct {
			N uint `json:"n" check:"min=-1"`
		}{}, `"-1" is not a bound for uint`},
		"a decimal bound that is not one": {struct {
			N model.Decimal `json:"n" check:"min=cheap"`
		}{}, `"cheap" is not a bound`},
		"a check on an embedded struct": {struct {
			checkedPart `check:"required"`
		}{}, "required"},
		"a wrong check on a parameter": {struct {
			N int `query:"n" check:"min=x"`
		}{}, `"x" is not a bound for int`},
	} {
		_, err := For(reflect.TypeOf(tt.in))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, tt.want)
		}
	}
}

func TestPlaceholdersStopAtAnUnclosedBrace(t *testing.T) {
	if got := Placeholders("/{app}/{id"); !slices.Equal(got, []string{"app"}) {
		t.Errorf("Placeholders = %q, want only the closed one", got)
	}
}
