package mcp_test

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/angvp/tango"
	"github.com/angvp/tango/mcp"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/openapi"
)

type orderStatus struct {
	Status string `json:"status" doc:"Where the order is."`
}

var orders = map[string]string{"A101": "shipped", "A 1/2": "packed"}

func getOrderStatus(ctx *tango.Context, _ struct{}) (orderStatus, error) {
	status, ok := orders[ctx.Param("order_id")]
	if !ok {
		return orderStatus{}, &tango.Error{Status: 404, Message: "order not found", Code: "not_found"}
	}
	return orderStatus{Status: status}, nil
}

func orderRoute() tango.Route {
	return tango.JSONPath("GET", "/orders/{order_id}/status", getOrderStatus, tango.Doc(tango.RouteDoc{
		Summary: "Get the current status of an order.", Description: "Order ids start with A.", Tool: "get_order_status",
	}))
}

func TestAGetRouteIsATool(t *testing.T) {
	server := serveTools(t, mcp.Options{Name: "shop", Version: "1.2.3", Instructions: "Ask for one order."}, orderRoute(),
		tango.JSONPath("GET", "/secret", getOrderStatus))
	session := connect(t, server, nil)
	if got := session.InitializeResult(); got.ServerInfo.Name != "shop" || got.ServerInfo.Version != "1.2.3" || got.Instructions != "Ask for one order." {
		t.Errorf("server = %+v, %q", got.ServerInfo, got.Instructions)
	}
	tools := toolsOf(t, session)
	if len(tools) != 1 || tools["get_order_status"] == nil {
		t.Fatalf("tools = %v, want only get_order_status", tools)
	}
	listed := tools["get_order_status"]
	if listed.Description != "Get the current status of an order.\n\nOrder ids start with A." {
		t.Errorf("description = %q", listed.Description)
	}
	wantInput := map[string]any{
		"type": "object", "additionalProperties": false, "required": []any{"order_id"},
		"properties": map[string]any{"order_id": map[string]any{"type": "string"}},
	}
	if got := asMap(t, listed.InputSchema); !reflect.DeepEqual(got, wantInput) {
		t.Errorf("input schema = %v", got)
	}
	wantOutput := map[string]any{
		"type": "object", "required": []any{"status"},
		"properties": map[string]any{"status": map[string]any{"type": "string", "description": "Where the order is."}},
	}
	if got := asMap(t, listed.OutputSchema); !reflect.DeepEqual(got, wantOutput) {
		t.Errorf("output schema = %v", got)
	}

	result, text := call(t, session, "get_order_status", map[string]any{"order_id": "A101"})
	if result.IsError || text != `{"status":"shipped"}` {
		t.Errorf("call = %v %s", result.IsError, text)
	}
	if got := asMap(t, result.StructuredContent); got["status"] != "shipped" {
		t.Errorf("structured content = %v", got)
	}
	result, text = call(t, session, "get_order_status", map[string]any{"order_id": "nope"})
	if !result.IsError || text != `{"error":"order not found","code":"not_found"}` {
		t.Errorf("missing order = %v %s", result.IsError, text)
	}
}

func TestWithoutTheAppNothingIsServed(t *testing.T) {
	server := serve(t, tango.Config{InstalledApps: []tango.App{appOf("shop", "/shop", orderRoute())}})
	if status, _ := post(t, server, `{}`, nil); status != http.StatusNotFound {
		t.Errorf("status = %d, want 404", status)
	}
}

func TestTheToolsPathIsConfigurableAndNotInTheDocument(t *testing.T) {
	registry := registryOf(t, tango.Config{InstalledApps: []tango.App{mcp.New(mcp.Options{Path: "/agents"}), appOf("shop", "/shop", orderRoute())}})
	document, err := openapi.Document(registry.Routes().Described(), openapi.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if paths := document["paths"].(map[string]map[string]any); len(paths) != 1 || paths["/agents"] != nil {
		t.Errorf("paths = %v", paths)
	}
}

func TestPathValuesStayInTheirSegment(t *testing.T) {
	echo := func(ctx *tango.Context, _ struct{}) (string, error) { return ctx.Param("name"), nil }
	reached := false
	defer func() {
		if reached {
			t.Error("a value reached another route")
		}
	}()
	server := serveTools(t, mcp.Options{},
		tango.JSONPath("GET", "/files/{name}", echo, tool("get_file")),
		tango.JSONPath("GET", "/files/{name}/{part}", func(*tango.Context, struct{}) (string, error) { reached = true; return "", nil }))
	session := connect(t, server, nil)
	for sent, want := range map[string]string{"a b": `"a b"`, "é?x=1#y": `"é?x=1#y"`, "{name}": `"{name}"`, "a%2Fb": `"a%2Fb"`, "x, y;z": `"x, y;z"`} {
		if result, text := call(t, session, "get_file", map[string]any{"name": sent}); result.IsError || text != want {
			t.Errorf("%q = %v %s, want %s", sent, result.IsError, text, want)
		}
	}
	for _, refused := range []string{"", ".", "..", "a/b", "/"} {
		if result, text := call(t, session, "get_file", map[string]any{"name": refused}); !result.IsError || !strings.Contains(text, "name") {
			t.Errorf("%q = %v %s, want a refusal", refused, result.IsError, text)
		}
	}
}

// The router picks /items/all over /items/{id}: a tool must not follow it
// there, nor to the route a failed regular expression falls through to.
func TestAnArgumentCannotPickAnotherRoute(t *testing.T) {
	other := 0
	unnamed := func(*tango.Context, struct{}) (string, error) { other++; return "unnamed", nil }
	own := func(ctx *tango.Context, _ struct{}) (string, error) { return ctx.Param("id"), nil }
	server := serveTools(t, mcp.Options{},
		tango.JSONPath("DELETE", "/items/{id}", own, tool("delete_item")),
		tango.JSONPath("DELETE", "/items/all", unnamed),
		tango.JSONPath("GET", "/numbers/{id:[0-9]+}", own, tool("get_number")),
		tango.JSONPath("GET", "/numbers/{word}", unnamed),
	)
	session := connect(t, server, nil)
	for _, tc := range []struct {
		tool, id string
		isError  bool
	}{{"delete_item", "all", true}, {"delete_item", "7", false}, {"get_number", "abc", true}, {"get_number", "42", false}} {
		result, text := call(t, session, tc.tool, map[string]any{"id": tc.id})
		if result.IsError != tc.isError || (!tc.isError && text != `"`+tc.id+`"`) {
			t.Errorf("%s %q = %v %s", tc.tool, tc.id, result.IsError, text)
		}
	}
	if other != 0 {
		t.Errorf("a route without a Tool ran %d times", other)
	}
}

func TestResultsFollowTheResponse(t *testing.T) {
	write := func(status int, body string) tango.View {
		return func(ctx *tango.Context) error {
			ctx.ResponseWriter().WriteHeader(status)
			_, err := io.WriteString(ctx.ResponseWriter(), body)
			return err
		}
	}
	server := serveTools(t, mcp.Options{},
		tango.JSONPath("GET", "/list", func(*tango.Context, struct{}) ([]string, error) { return []string{"a"}, nil }, tool("list")),
		tango.JSONPath("DELETE", "/gone", func(*tango.Context, struct{}) (struct{}, error) { return struct{}{}, nil }, tango.SuccessStatus(204), tool("gone")),
		tango.JSONPath("GET", "/broken", func(*tango.Context, struct{}) (string, error) { return "", io.ErrClosedPipe }, tool("broken")),
		tango.Path("GET", "/panics", func(*tango.Context) error { panic("secret detail") }, tool("panics")),
		tango.Path("GET", "/moved", func(ctx *tango.Context) error { return ctx.Redirect("/elsewhere") }, tool("moved")),
		tango.Path("GET", "/big", write(200, strings.Repeat("x", 1<<20+1)), tool("big")),
		tango.Path("GET", "/binary", write(200, "\xff\xfe"), tool("binary")),
		tango.Path("GET", "/teapot", write(418, ""), tool("teapot")),
	)
	session := connect(t, server, nil)
	for _, tc := range []struct {
		name, want string
		isError    bool
	}{
		{"list", `["a"]`, false},
		{"gone", "", false},
		{"broken", `{"error":"internal error"}`, true},
		{"panics", "internal error", true},
		{"moved", "302 Found", true},
		{"big", "over 1048576 bytes", true},
		{"binary", "not text", true},
		{"teapot", "418 I'm a teapot", true},
	} {
		result, text := call(t, session, tc.name, nil)
		if result.IsError != tc.isError || !strings.Contains(text, tc.want) || (tc.want == "" && text != "") {
			t.Errorf("%s = %v %.80s, want %v %s", tc.name, result.IsError, text, tc.isError, tc.want)
		}
		if strings.Contains(text, "secret") || strings.Contains(text, "closed pipe") {
			t.Errorf("%s leaks its cause: %s", tc.name, text)
		}
	}
}

type line struct {
	SKU  string `json:"sku" doc:"The product code."`
	Next *line  `json:"next,omitempty"`
}

type newOrder struct {
	Lines []line        `json:"lines"`
	Total model.Decimal `json:"total"`
	Due   model.Date    `json:"due"`
	Big   int64         `json:"big"`
	Note  *string       `json:"note"`
}

type orderQuery struct {
	Tags  []string `query:"tag" doc:"Any of these tags."`
	Limit int      `query:"limit"`
	Draft bool     `query:"draft"`
}

type echoed struct {
	Method, Path, RawQuery string
	Body                   newOrder
	Nothing                []string
	Blob                   []byte
	Map                    map[string]int
}

func echoOrder(ctx *tango.Context, in newOrder) (echoed, error) {
	r := ctx.Request()
	return echoed{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Body: in}, nil
}

func TestQueryAndBodyArguments(t *testing.T) {
	server := serveTools(t, mcp.Options{}, tango.JSONPath("PUT", "/orders/{id}", echoOrder, tango.Strict(),
		tango.Doc(tango.RouteDoc{Tool: "put_order", Query: orderQuery{}})))
	session := connect(t, server, nil)
	listed := toolsOf(t, session)["put_order"]
	input := asMap(t, listed.InputSchema)
	properties := input["properties"].(map[string]any)
	if got := properties["tag"].(map[string]any)["description"]; got != "Any of these tags." {
		t.Errorf("query description = %v", got)
	}
	encoded, _ := json.Marshal(input)
	if strings.Contains(string(encoded), "#/components/") || !strings.Contains(string(encoded), "#/$defs/line") {
		t.Errorf("the input schema does not stand alone: %s", encoded)
	}

	arguments := json.RawMessage(`{"id":"7","tag":["a b","c"],"limit":5,"draft":true,"big":9007199254740993,
		"lines":[{"sku":"x","next":{"sku":"y"}}],"total":"12.50","due":"2026-12-27","note":null}`)
	result, text := call(t, session, "put_order", arguments)
	if result.IsError {
		t.Fatal(text)
	}
	var got echoed
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if got.Method != "PUT" || got.Path != "/shop/orders/7" || got.RawQuery != "draft=true&limit=5&tag=a+b&tag=c" {
		t.Errorf("request = %s %s ? %s", got.Method, got.Path, got.RawQuery)
	}
	if got.Body.Big != 9007199254740993 || got.Body.Total.String() != "12.50" || got.Body.Due.String() != "2026-12-27" || got.Body.Lines[0].Next.SKU != "y" {
		t.Errorf("body = %+v", got.Body)
	}

	// A strict client checks the result, nil slices and maps included.
	var schema jsonschema.Schema
	output, _ := json.Marshal(listed.OutputSchema)
	if err := json.Unmarshal(output, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resolved.Validate(asMap(t, result.StructuredContent)); err != nil {
		t.Errorf("the result does not match its own schema: %v", err)
	}
}

func TestBadArgumentsAreNamedAndDoNotReachTheRoute(t *testing.T) {
	runs := 0
	server := serveTools(t, mcp.Options{}, tango.JSONPath("POST", "/lines/{id}", func(*tango.Context, line) (string, error) { runs++; return "ok", nil }, tool("add_line")))
	session := connect(t, server, nil)
	for want, arguments := range map[string]any{
		"sku":   map[string]any{"id": "1"},
		"extra": map[string]any{"id": "1", "sku": "x", "extra": 1},
		"id":    map[string]any{"id": 1, "sku": "x"},
	} {
		if result, text := call(t, session, "add_line", arguments); !result.IsError || !strings.Contains(text, want) {
			t.Errorf("%v = %v %s, want an error naming %s", arguments, result.IsError, text, want)
		}
	}
	if runs != 0 {
		t.Errorf("the route ran %d times", runs)
	}
	if result, text := call(t, session, "add_line", map[string]any{"id": "1", "sku": "x"}); result.IsError || runs != 1 {
		t.Errorf("a good call = %s, %d runs", text, runs)
	}
}

func TestABodyThatIsNotAnObjectIsTheBodyArgument(t *testing.T) {
	server := serveTools(t, mcp.Options{}, tango.JSONPath("POST", "/sum", func(_ *tango.Context, in []int) (int, error) {
		total := 0
		for _, n := range in {
			total += n
		}
		return total, nil
	}, tool("sum")))
	if result, text := call(t, connect(t, server, nil), "sum", map[string]any{"body": []int{1, 2, 3}}); result.IsError || text != "6" {
		t.Errorf("sum = %v %s", result.IsError, text)
	}
}

func TestHintsFollowTheMethod(t *testing.T) {
	var routes []tango.Route
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		routes = append(routes, tango.Path(method, "/x", func(*tango.Context) error { return nil }, tool(method)))
	}
	tools := toolsOf(t, connect(t, serveTools(t, mcp.Options{}, routes...), nil))
	for method, want := range map[string][3]bool{ // read-only, idempotent, destructive said
		"GET": {true, false, false}, "POST": {}, "PUT": {false, true, false}, "PATCH": {}, "DELETE": {false, true, true},
	} {
		hints := tools[method].Annotations
		if got := [3]bool{hints.ReadOnlyHint, hints.IdempotentHint, hints.DestructiveHint != nil && *hints.DestructiveHint}; got != want {
			t.Errorf("%s hints = %v, want %v", method, got, want)
		}
	}
}

func TestCheckNamesEveryRouteThatCannotBeATool(t *testing.T) {
	view := func(*tango.Context) error { return nil }
	type clash struct {
		ID string `json:"id"`
	}
	type undescribable struct {
		F func() `json:"f"`
	}
	for name, tc := range map[string]struct {
		want   string
		routes []tango.Route
	}{
		"duplicate name": {`already the name of GET /shop/a`, []tango.Route{tango.Path("GET", "/a", view, tool("x")), tango.Path("GET", "/b", view, tool("x"))}},
		"invalid name":   {"GET /shop/a", []tango.Route{tango.Path("GET", "/a", view, tool("get order"))}},
		"clashing names": {`argument "id"`, []tango.Route{tango.JSONPath("POST", "/a/{id}", func(*tango.Context, clash) (string, error) { return "", nil }, tool("x"))}},
		"wildcard":       {"wildcard", []tango.Route{tango.Path("GET", "/a/*", view, tool("x"))}},
		"method":         {"OPTIONS", []tango.Route{tango.Path("OPTIONS", "/a", view, tool("x"))}},
		"type":           {"func()", []tango.Route{tango.JSONPath("POST", "/a", func(*tango.Context, undescribable) (string, error) { return "", nil }, tool("x"))}},
		"body on GET":    {"GET request has no body", []tango.Route{tango.JSONPath("GET", "/a", func(*tango.Context, clash) (string, error) { return "", nil }, tool("x"))}},
	} {
		t.Run(name, func(t *testing.T) {
			config := tango.Config{InstalledApps: []tango.App{mcp.New(mcp.Options{}), appOf("shop", "/shop", tc.routes...)}}
			checks := registryOf(t, config).Checks()
			if len(checks) != 1 || checks[0].Err == nil || !strings.Contains(checks[0].Err.Error(), tc.want) {
				t.Fatalf("checks = %+v, want an error with %q", checks, tc.want)
			}
			if status, body := post(t, serve(t, config), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil); status != 500 || strings.Contains(body, "shop") {
				t.Errorf("a request = %d %s, want a generic 500", status, body)
			}
		})
	}
	if checks := registryOf(t, tango.Config{InstalledApps: []tango.App{mcp.New(mcp.Options{}), appOf("shop", "/shop", orderRoute())}}).Checks(); len(checks) != 1 || checks[0].Err != nil {
		t.Errorf("checks of a good tool = %+v", checks)
	}
}

func TestPathValuesReachTheRouteAsSent(t *testing.T) {
	route := tango.Path("GET", "/pairs/{a}-{b}", func(ctx *tango.Context) error {
		return ctx.JSON(200, map[string]string{"a": ctx.Param("a"), "b": ctx.Param("b")})
	}, tool("get_pair"))
	session := connect(t, serveTools(t, mcp.Options{}, route), nil)
	if result, text := call(t, session, "get_pair", map[string]any{"a": "x", "b": "y z%2F"}); result.IsError || !strings.Contains(text, `"b":"y z%2F"`) {
		t.Fatal(text)
	}
	if result, text := call(t, session, "get_pair", map[string]any{"a": "x-y", "b": "z"}); !result.IsError || !strings.Contains(text, "cannot carry this value") {
		t.Fatal(text)
	}
}

func TestANullArgumentIsNamedAsNull(t *testing.T) {
	session := connect(t, serveTools(t, mcp.Options{}, orderRoute()), nil)
	for _, definition := range toolsOf(t, session) {
		for name := range asMap(t, asMap(t, definition.InputSchema)["properties"]) {
			result, text := call(t, session, definition.Name, map[string]any{name: nil})
			if !result.IsError || strings.Contains(text, "reflect") || !strings.Contains(text, "null") {
				t.Fatal(text)
			}
			t.Log(text)
		}
	}
}
