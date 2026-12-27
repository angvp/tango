package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/mcp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type typedNote struct {
	OrderID int64  `path:"order_id" check:"min=1"`
	Notify  bool   `query:"notify"`
	Kind    string `json:"kind" check:"oneof=public internal"`
}

// typedOut breaks its own rules on purpose, as a row stored before them would.
type typedOut struct {
	ID    int64    `json:"id"`
	Kind  string   `json:"kind" check:"oneof=public internal"`
	Items []string `json:"items" check:"required"`
	Max   int      `json:"minimum" check:"max=1"`
}

func TestATypedRouteAsATool(t *testing.T) {
	server := serveTools(t, mcp.Options{Name: "shop"}, tango.JSONPath("POST", "/{order_id}/notes",
		func(_ *tango.Context, in typedNote) (typedOut, error) {
			return typedOut{ID: in.OrderID, Kind: "old " + in.Kind, Max: 5}, nil
		}, tango.Doc(tango.RouteDoc{Tool: "add_note"})))
	session := connect(t, server, nil)

	tool := toolsOf(t, session)["add_note"]
	schema, _ := json.Marshal(tool.InputSchema)
	for _, want := range []string{`"enum":["public","internal"]`, `"minimum":1`, `"required":["kind","order_id"]`} {
		if !strings.Contains(string(schema), want) {
			t.Errorf("input schema lacks %s: %s", want, schema)
		}
	}
	output, _ := json.Marshal(tool.OutputSchema)
	for _, unwanted := range []string{"enum", "minItems", "maximum"} {
		if strings.Contains(string(output), unwanted) {
			t.Errorf("output schema has %s: %s", unwanted, output)
		}
	}
	if !strings.Contains(string(output), `"minimum":{`) {
		t.Errorf("a field that is named like a keyword was dropped: %s", output)
	}

	call := func(arguments map[string]any) (*sdk.CallToolResult, string) {
		t.Helper()
		result, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: "add_note", Arguments: arguments})
		if err != nil {
			t.Fatal(err)
		}
		return result, result.Content[0].(*sdk.TextContent).Text
	}
	if result, text := call(map[string]any{"order_id": 7, "notify": true, "kind": "public"}); result.IsError || !strings.Contains(text, `"id":7`) {
		t.Fatal(text)
	}
	for _, arguments := range []map[string]any{
		{"order_id": 0, "kind": "public"}, {"order_id": "7", "kind": "public"}, {"order_id": 7, "kind": "secret"},
	} {
		if result, text := call(arguments); !result.IsError {
			t.Errorf("%v was accepted: %s", arguments, text)
		}
	}
}
