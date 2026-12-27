package tango_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/angvp/tango"
)

type noteInput struct {
	OrderID int64  `path:"order_id" check:"min=1"`
	Notify  *bool  `query:"notify"`
	Page    int    `query:"page" check:"min=1"`
	Text    string `json:"text" check:"required,max=5"`
}

func echoNote(_ *tango.Context, in noteInput) (map[string]any, error) {
	return map[string]any{"id": in.OrderID, "notify": in.Notify, "page": in.Page, "text": in.Text}, nil
}

func call(t *testing.T, routes tango.URLs, method, target, body string) (int, string) {
	t.Helper()
	handler, _, _ := observedSite(t, tango.Config{}, routes, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, target, strings.NewReader(body)))
	return response.Code, strings.TrimSpace(response.Body.String())
}

func TestJSONPathReadsPathQueryAndBody(t *testing.T) {
	routes := tango.URLs{tango.JSONPath("POST", "/{order_id}/notes", echoNote)}
	tests := []struct {
		name, target, body string
		status             int
		want               string
	}{
		{"all three", "/items/7/notes?notify=false&page=2", `{"text":"hi"}`, 200, `{"id":7,"notify":false,"page":2,"text":"hi"}`},
		{"the body cannot set a tagged field", "/items/7/notes", `{"text":"hi","OrderID":8,"orderid":9,"order_id":10,"NOTIFY":true,"Page":3}`, 200, `{"id":7,"notify":null,"page":0,"text":"hi"}`},
		{"bad path value", "/items/x/notes", `{"text":"hi"}`, 404, `{"error":"Not Found","code":"not_found"}`},
		{"bad query value is named and not repeated", "/items/7/notes?page=%3Cb%3E", `{"text":"hi"}`, 400, `{"error":"invalid query parameters","code":"invalid_parameter","fields":{"page":"must be a whole number in range"}}`},
		{"every failed check", "/items/0/notes?page=0", `{}`, 422, `{"error":"validation failed","code":"validation_failed","fields":{"order_id":"must be at least 1","page":"must be at least 1","text":"is required"}}`},
		{"malformed body", "/items/7/notes", `{`, 400, `{"error":"invalid request body"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if status, body := call(t, routes, "POST", tt.target, tt.body); status != tt.status || body != tt.want {
				t.Fatalf("got %d %s, want %d %s", status, body, tt.status, tt.want)
			}
		})
	}
}

func TestOnlyTaggedFieldsReadNoBody(t *testing.T) {
	type search struct {
		Text string `query:"q"`
	}
	routes := tango.URLs{tango.JSONPath("GET", "/", func(_ *tango.Context, in search) (string, error) { return in.Text, nil })}
	if status, body := call(t, routes, "GET", "/items/?q=dune", "not json"); status != 200 || body != `"dune"` {
		t.Fatal(status, body)
	}
}

func TestBindParamsInAView(t *testing.T) {
	routes := tango.URLs{tango.Path("GET", "/{id}", func(ctx *tango.Context) error {
		in := struct {
			ID   int    `path:"id"`
			Page int    `query:"page" check:"max=9"`
			Kept string `json:"kept"`
		}{Kept: "yes"}
		if err := ctx.BindParams(&in); err != nil {
			return err
		}
		return ctx.JSON(200, in)
	})}
	if status, body := call(t, routes, "GET", "/items/3?page=4", ""); status != 200 || body != `{"ID":3,"Page":4,"kept":"yes"}` {
		t.Fatal(status, body)
	}
	if status, _ := call(t, routes, "GET", "/items/3?page=10", ""); status != 422 {
		t.Fatal(status)
	}
}

func TestBindParamsMisuseIsAServerError(t *testing.T) {
	type wrong struct {
		ID int `path:"nope"`
	}
	for name, dst := range map[string]any{"value": wrong{}, "nil": (*wrong)(nil), "not a struct": new(int), "bad tag": &struct {
		A int `check:"even"`
	}{}, "unknown path name": &wrong{}} {
		routes := tango.URLs{tango.Path("GET", "/{id}", func(ctx *tango.Context) error { return ctx.BindParams(dst) })}
		if status, _ := call(t, routes, "GET", "/items/3", ""); status != 500 {
			t.Errorf("%s: %d", name, status)
		}
	}
}

func TestWrongInputTagsPanicAtDeclaration(t *testing.T) {
	type silent struct {
		Status string `json:"status" query:"status"`
	}
	defer func() {
		if text, _ := recover().(string); !strings.Contains(text, "silent.Status") {
			t.Fatalf("panic = %q", text)
		}
	}()
	tango.JSONPath("POST", "/", func(*tango.Context, silent) (string, error) { return "", nil })
}

func TestAPathFieldNeedsItsPlaceholder(t *testing.T) {
	registry := tango.NewRegistry()
	route := tango.JSONPath("POST", "/{id}", echoNote)
	err := registry.Routes().Include("/orders", tango.URLs{route})
	if err == nil || !strings.Contains(err.Error(), "order_id") {
		t.Fatal(err)
	}
	// The prefix may be what declares it.
	if err := registry.Routes().Include("/orders/{order_id}", tango.URLs{tango.JSONPath("POST", "/notes", echoNote)}); err != nil {
		t.Fatal(err)
	}
}

func TestGuardsRunBeforeInputAndInOrder(t *testing.T) {
	var ran []string
	guard := func(name string, refuse bool) func(tango.View) tango.View {
		return func(next tango.View) tango.View {
			return func(ctx *tango.Context) error {
				ran = append(ran, name)
				if refuse {
					return &tango.Error{Status: 401, Err: errors.New(name)}
				}
				return next(ctx)
			}
		}
	}
	routes := tango.URLs{tango.JSONPath("POST", "/{order_id}/notes", echoNote,
		tango.Guard(guard("first", false), guard("second", false)), tango.Guard(guard("third", true)))}
	status, _ := call(t, routes, "POST", "/items/x/notes?page=x", "{")
	if status != 401 || strings.Join(ran, " ") != "first second third" {
		t.Fatal(status, ran)
	}
}

func TestAGuardAddedAfterPathStillRuns(t *testing.T) {
	route := tango.Path("GET", "/", func(ctx *tango.Context) error { return ctx.JSON(200, "in") })
	tango.Guard(func(tango.View) tango.View {
		return func(*tango.Context) error { return &tango.Error{Status: 401} }
	})(&route)
	if status, _ := call(t, tango.URLs{route}, "GET", "/items/", ""); status != 401 {
		t.Fatal(status)
	}
}

func TestCopiesOfARouteKeepTheirOwnGuards(t *testing.T) {
	pass := func(next tango.View) tango.View { return next }
	refuse := func(status int) func(tango.View) tango.View {
		return func(tango.View) tango.View {
			return func(*tango.Context) error { return &tango.Error{Status: status} }
		}
	}
	base := tango.Path("GET", "/", func(ctx *tango.Context) error { return ctx.JSON(200, "in") }, tango.Guard(pass), tango.Guard(pass), tango.Guard(pass))
	first, second := base, base
	tango.Guard(refuse(401))(&first)
	tango.Guard(refuse(403))(&second)
	if status, _ := call(t, tango.URLs{first}, "GET", "/items/", ""); status != 401 {
		t.Fatal(status)
	}
}

func TestStrictRefusesABodyThatNamesAPathField(t *testing.T) {
	routes := tango.URLs{tango.JSONPath("POST", "/{order_id}/notes", echoNote, tango.Strict())}
	status, body := call(t, routes, "POST", "/items/7/notes", `{"text":"hi","OrderID":8}`)
	if status != 400 || !strings.Contains(body, "invalid_body") {
		t.Fatal(status, body)
	}
}

func TestBearerIsMarkedInAnyOrder(t *testing.T) {
	view := func(ctx *tango.Context) error { return nil }
	doc := tango.Doc(tango.RouteDoc{Summary: "S"})
	registry := tango.NewRegistry()
	if err := registry.Routes().Include("/", tango.URLs{
		tango.Path(http.MethodGet, "/a", view, tango.Bearer(), doc),
		tango.Path(http.MethodGet, "/b", view, doc, tango.Bearer()),
		tango.JSONPath(http.MethodPost, "/{order_id}", echoNote, tango.Bearer(), doc),
	}); err != nil {
		t.Fatal(err)
	}
	for _, route := range registry.Routes().Described() {
		if !route.Doc.Bearer || route.Doc.Summary != "S" {
			t.Errorf("%s: %+v", route.Pattern, route.Doc)
		}
	}
}
