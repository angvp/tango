package openapi_test

import (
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
