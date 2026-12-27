package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	if b != "" {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+string(b))
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestAnAgentUsesTheRoutes(t *testing.T) {
	tokens, err := newTokens()
	if err != nil {
		t.Fatal(err)
	}
	registry, err := tango.BuildRegistry(newConfig(tokens))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	token, err := tokens.Issue("ana", time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		token, tool string
		arguments   map[string]any
		isError     bool
		want        string
	}{
		{"", "list_orders", map[string]any{"status": "packed"}, false, `[{"id":"A102","status":"packed","notes":null}]`},
		{"", "get_order", map[string]any{"order_id": "A101"}, false, `"status":"shipped"`},
		{"", "get_order", map[string]any{"order_id": "Z9"}, true, "list_orders shows them"},
		{"", "add_order_note", map[string]any{"order_id": "A101", "text": "Call first."}, true, "unauthorized"},
		{token, "add_order_note", map[string]any{"order_id": "A101", "text": " "}, true, "empty_note"},
		{token, "add_order_note", map[string]any{"order_id": "A101", "text": "Call first."}, false, `"notes":["ana: Call first."]`},
	} {
		client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
		session, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
			Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(step.token)}, DisableStandaloneSSE: true,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		result, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: step.tool, Arguments: step.arguments})
		if err != nil {
			t.Fatal(err)
		}
		if text := result.Content[0].(*sdk.TextContent).Text; result.IsError != step.isError || !strings.Contains(text, step.want) {
			t.Errorf("%s %v = %v %s, want %v %s", step.tool, step.arguments, result.IsError, text, step.isError, step.want)
		}
		_ = session.Close()
	}

	response, err := http.Get(server.URL + "/orders/A101/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Errorf("the same route over HTTP = %d", response.StatusCode)
	}
}
