package openapi_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/openapi"
)

type docOwner struct {
	Name string `json:"name"`
}

type docEmbedded struct {
	Note string `json:"note" doc:"From the embedded struct."`
}

type docOrder struct {
	docEmbedded
	Code  string     `json:"code" tango:"varchar=8" doc:"The order's public code."`
	Owner docOwner   `json:"owner" doc:"Who placed it."`
	Payer *docOwner  `json:"payer" doc:"Who pays, when not the owner."`
	Due   model.Date `json:"due" doc:"The day it is due."`
	Plain string     `json:"plain"`
}

type docFilter struct {
	Status string `query:"status" doc:"Only orders in this state."`
	Page   int    `query:"page"`
}

func TestDocTagDescribesBodyAndResponseFields(t *testing.T) {
	doc := documentOf(t, tango.Path("POST", "/", view, tango.Doc(tango.RouteDoc{
		Body: docOrder{}, Responses: map[int]any{200: docOrder{}},
	})))
	properties := at(t, doc, "components", "schemas", "docOrder", "properties")
	for field, want := range map[string]string{
		"note":  "From the embedded struct.",
		"code":  "The order's public code.",
		"owner": "Who placed it.",
		"payer": "Who pays, when not the owner.",
		"due":   "The day it is due.",
	} {
		if got := at(t, properties, field, "description"); got != want {
			t.Errorf("%s description = %v, want %q", field, got, want)
		}
	}
	if got := at(t, properties, "code", "maxLength"); got != float64(8) {
		t.Errorf("code maxLength = %v, want 8", got)
	}
	if got := at(t, properties, "owner", "$ref"); got != "#/components/schemas/docOwner" {
		t.Errorf("owner $ref = %v", got)
	}
	if got := at(t, properties, "plain"); !reflect.DeepEqual(got, map[string]any{"type": "string"}) {
		t.Errorf("a field with no tag = %v", got)
	}
	if owner := at(t, doc, "components", "schemas", "docOwner").(map[string]any); owner["description"] != nil {
		t.Errorf("a field's tag described the shared component: %v", owner)
	}
}

func TestDocTagDescribesAQueryParameter(t *testing.T) {
	doc := documentOf(t, tango.Path("GET", "/", view, tango.Doc(tango.RouteDoc{Query: docFilter{}})))
	parameters := at(t, doc, "paths", "/pets/", "get", "parameters").([]any)
	if got := at(t, parameters[0], "description"); got != "Only orders in this state." {
		t.Errorf("status description = %v", got)
	}
	if _, described := parameters[1].(map[string]any)["description"]; described {
		t.Errorf("a parameter with no tag is described: %v", parameters[1])
	}
}

func TestToolIsNotInTheDocument(t *testing.T) {
	bytesWith := func(tool string) string {
		doc, err := openapi.Document([]tango.DescribedRoute{{
			Method: "GET", Pattern: "/pets/", Doc: &tango.RouteDoc{Summary: "List pets", Tool: tool},
		}}, openapi.Options{})
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	if with, without := bytesWith("list_pets"), bytesWith(""); with != without {
		t.Errorf("Tool changed the document:\n%s\n%s", with, without)
	}
}
