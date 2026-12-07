package openapi_test

import (
	"regexp"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/model"
)

type pricedBody struct {
	ID    int64         `json:"id" tango:"pk"`
	Price model.Decimal `json:"price"`
}

func TestDecimalIsAPatternedStringNeverANumber(t *testing.T) {
	doc := documentOf(t, tango.Path("GET", "/{id}", view, tango.Doc(tango.RouteDoc{Responses: map[int]any{200: pricedBody{}}})))
	schemas := at(t, doc, "components", "schemas").(map[string]any)
	if _, ok := schemas["Decimal"]; ok {
		t.Error("model.Decimal was described as a component object")
	}
	price := schemas["pricedBody"].(map[string]any)["properties"].(map[string]any)["price"].(map[string]any)
	if price["type"] != "string" || price["pattern"] == nil {
		t.Errorf("price = %v, want a string with a pattern", price)
	}
}

// The pattern accepts exactly the text model.ParseDecimal accepts (leaving
// aside its 18-digit limit), so a client that validates against the spec
// neither refuses a value the server takes nor sends one it refuses.
func TestDecimalPatternMatchesTheParser(t *testing.T) {
	doc := documentOf(t, tango.Path("GET", "/{id}", view, tango.Doc(tango.RouteDoc{Responses: map[int]any{200: pricedBody{}}})))
	price := at(t, doc, "components", "schemas", "pricedBody", "properties", "price").(map[string]any)
	pattern := regexp.MustCompile(price["pattern"].(string))
	for _, text := range []string{"12", "12.50", "-0.05", "+12.5", ".5", "-.5", "0", "", ".", "12.", "1e3", "1,000", " 1", "1 ", "--1", "+-1", "0x10", "١٢"} {
		_, err := model.ParseDecimal(text)
		if accepted := err == nil; pattern.MatchString(text) != accepted {
			t.Errorf("%q: pattern matches = %v, parser accepts = %v", text, pattern.MatchString(text), accepted)
		}
	}
}
