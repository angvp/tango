package openapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/openapi"
)

type inputLine struct {
	Quantity int `json:"quantity" check:"min=1"`
}

type typedInput struct {
	ID     int64         `path:"id" doc:"Order number." check:"min=1"`
	Page   *int          `query:"page" check:"min=1,max=9"`
	Kinds  []string      `query:"kind" check:"max=2,oneof=a b"`
	Text   string        `json:"text" check:"required,max=80"`
	Level  *int          `json:"level" check:"oneof=1 2"`
	Mail   string        `json:"mail" check:"email"`
	Price  model.Decimal `json:"price" doc:"In dollars." check:"min=0.50"`
	Agreed *bool         `json:"agreed" check:"required"`
	Lines  []inputLine   `json:"lines" check:"required"`
}

func TestInputIsDescribedFromItsTags(t *testing.T) {
	registry := tango.NewRegistry()
	route := tango.JSONPath("POST", "/{id}", func(*tango.Context, typedInput) (string, error) { return "", nil })
	if err := registry.Routes().Include("/orders", tango.URLs{route}); err != nil {
		t.Fatal(err)
	}
	document, err := openapi.Document(registry.Routes().Described(), openapi.Options{})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(document["paths"].(map[string]map[string]any)["/orders/{id}"]["post"])
	var got map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	wantJSON(t, got["parameters"], `[
		{"name":"id","in":"path","required":true,"description":"Order number.","schema":{"type":"integer","format":"int64","minimum":1}},
		{"name":"page","in":"query","required":false,"schema":{"type":"integer","format":"int64","minimum":1,"maximum":9}},
		{"name":"kind","in":"query","required":false,"schema":{"type":"array","maxItems":2,"items":{"type":"string","enum":["a","b"]}}}]`)
	body := got["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"]
	wantJSON(t, body, `{"type":"object","required":["text","mail","price","agreed","lines"],"properties":{
		"text":{"type":"string","minLength":1,"maxLength":80},
		"level":{"type":["integer","null"],"format":"int64","enum":[1,2,null]},
		"mail":{"type":"string","format":"email"},
		"price":{"type":"string","pattern":"^[+-]?([0-9]+(\\.[0-9]+)?|\\.[0-9]+)$","example":"12.50","description":"In dollars. At least 0.50."},
		"agreed":{"type":["boolean","null"]},
		"lines":{"type":"array","minItems":1,"items":{"$ref":"#/components/schemas/inputLine"}}}}`)
	line, _ := json.Marshal(document["components"].(map[string]any)["schemas"].(map[string]map[string]any)["inputLine"])
	var gotLine any
	_ = json.Unmarshal(line, &gotLine)
	wantJSON(t, gotLine, `{"type":"object","required":["quantity"],"properties":{"quantity":{"type":"integer","format":"int64","minimum":1}}}`)
}

func wantJSON(t *testing.T, got any, want string) {
	t.Helper()
	var wanted any
	if err := json.Unmarshal([]byte(want), &wanted); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(wanted)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}

func TestInputMustBeAReadableStruct(t *testing.T) {
	for name, input := range map[string]any{"not a struct": 3, "bad tag": struct {
		A int `check:"even"`
	}{}} {
		route := tango.DescribedRoute{Method: "POST", Pattern: "/x", Doc: &tango.RouteDoc{Input: input}}
		if _, err := openapi.Document([]tango.DescribedRoute{route}, openapi.Options{}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

type selfEmbedded struct {
	Text string `json:"text"`
	*selfEmbedded
}

func TestAStructThatEmbedsItselfIsDescribed(t *testing.T) {
	echo := func(_ *tango.Context, in selfEmbedded) (selfEmbedded, error) { return in, nil }
	registry := tango.NewRegistry()
	if err := registry.Routes().Include("/x", tango.URLs{tango.JSONPath("POST", "/", echo)}); err != nil {
		t.Fatal(err)
	}
	document, err := openapi.Document(registry.Routes().Described(), openapi.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := json.Marshal(document); !strings.Contains(string(text), `"text":{`) {
		t.Fatalf("%s", text)
	}
}
