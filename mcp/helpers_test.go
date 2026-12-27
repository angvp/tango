package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/mcp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func appOf(name, prefix string, routes ...tango.Route) tango.App {
	return tango.NewApp(name, func(r *tango.Registry) error { return r.Routes().Include(prefix, routes) })
}

func registryOf(t *testing.T, config tango.Config) *tango.Registry {
	t.Helper()
	registry, err := tango.BuildRegistry(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	return registry
}

func serve(t *testing.T, config tango.Config) *httptest.Server {
	t.Helper()
	handler, err := registryOf(t, config).Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

// serveTools serves routes under /shop with the mcp app beside them.
func serveTools(t *testing.T, opts mcp.Options, routes ...tango.Route) *httptest.Server {
	t.Helper()
	return serve(t, tango.Config{InstalledApps: []tango.App{mcp.New(opts), appOf("shop", "/shop", routes...)}})
}

type headers map[string]string

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for name, value := range h {
		r.Header.Set(name, value)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, server *httptest.Server, sent headers) *sdk.ClientSession {
	t.Helper()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: sent}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func toolsOf(t *testing.T, session *sdk.ClientSession) map[string]*sdk.Tool {
	t.Helper()
	list, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]*sdk.Tool{}
	for _, tool := range list.Tools {
		tools[tool.Name] = tool
	}
	return tools
}

func call(t *testing.T, session *sdk.ClientSession, name string, arguments any) (*sdk.CallToolResult, string) {
	t.Helper()
	result, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(result.Content) == 0 {
		return result, ""
	}
	return result, result.Content[0].(*sdk.TextContent).Text
}

// post sends a raw body to /mcp, for what a well-behaved client never sends.
func post(t *testing.T, server *httptest.Server, body string, change func(*http.Request)) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, server.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if change != nil {
		change(request)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(text)
}

func asMap(t *testing.T, value any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.NewDecoder(bytes.NewReader(encoded)).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func tool(name string) tango.RouteOption {
	return tango.Doc(tango.RouteDoc{Tool: name, Summary: "Test " + name + "."})
}
