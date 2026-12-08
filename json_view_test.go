package tango_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/openapi"
)

type newBook struct {
	Title string `json:"title"`
}

type bookOut struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
}

func createBook(_ *tango.Context, in newBook) (bookOut, error) {
	if in.Title == "" {
		return bookOut{}, &tango.Error{Status: http.StatusUnprocessableEntity, Message: "title is required", Fields: map[string]string{"title": "required"}}
	}
	return bookOut{ID: 7, Title: in.Title}, nil
}

func serveJSON(t *testing.T, route tango.Route, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler, _, _ := observedSite(t, tango.Config{}, tango.URLs{route}, nil)
	request := httptest.NewRequest(method, "/items/", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestJSONViewRoundTrip(t *testing.T) {
	tests := []struct {
		name       string
		route      tango.Route
		method     string
		body       string
		wantStatus int
		wantBody   string
	}{
		{name: "200 with Out", route: tango.Path(http.MethodPost, "/", tango.JSONView(createBook)), method: http.MethodPost, body: `{"title":"Dune"}`, wantStatus: 200, wantBody: "{\"id\":7,\"title\":\"Dune\"}\n"},
		{name: "SuccessStatus(201)", route: tango.JSONPath(http.MethodPost, "/", createBook, tango.SuccessStatus(http.StatusCreated)), method: http.MethodPost, body: `{"title":"Dune"}`, wantStatus: 201, wantBody: "{\"id\":7,\"title\":\"Dune\"}\n"},
		{name: "SuccessStatus(204) writes no body", route: tango.JSONPath(http.MethodPost, "/", createBook, tango.SuccessStatus(http.StatusNoContent)), method: http.MethodPost, body: `{"title":"Dune"}`, wantStatus: 204, wantBody: ""},
		{name: "status error from fn", route: tango.JSONPath(http.MethodPost, "/", createBook), method: http.MethodPost, body: `{}`, wantStatus: 422, wantBody: "{\"error\":\"title is required\",\"fields\":{\"title\":\"required\"}}\n"},
		{name: "malformed body is the covered 400", route: tango.JSONPath(http.MethodPost, "/", createBook), method: http.MethodPost, body: `{"title":`, wantStatus: 400, wantBody: "{\"error\":\"invalid request body\"}\n"},
		{name: "unknown member allowed by default", route: tango.JSONPath(http.MethodPost, "/", createBook), method: http.MethodPost, body: `{"title":"Dune","x":1}`, wantStatus: 200, wantBody: "{\"id\":7,\"title\":\"Dune\"}\n"},
		{name: "Strict refuses an unknown member", route: tango.JSONPath(http.MethodPost, "/", createBook, tango.Strict()), method: http.MethodPost, body: `{"title":"Dune","x":1}`, wantStatus: 400, wantBody: "{\"error\":\"invalid request body\",\"code\":\"invalid_body\"}\n"},
		{
			name: "struct{} In reads no body",
			route: tango.JSONPath(http.MethodGet, "/", func(*tango.Context, struct{}) ([]string, error) {
				return []string{"a"}, nil
			}),
			method: http.MethodGet, body: ``, wantStatus: 200, wantBody: "[\"a\"]\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := serveJSON(t, tt.route, tt.method, tt.body)
			if response.Code != tt.wantStatus || response.Body.String() != tt.wantBody {
				t.Fatalf("got %d %q, want %d %q", response.Code, response.Body.String(), tt.wantStatus, tt.wantBody)
			}
		})
	}
}

func TestJSONViewRefusesRouteOptions(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("JSONView accepted a route option")
		}
	}()
	tango.JSONView(createBook, tango.Name("create"))
}

func TestStatusRefusesANonSuccessCode(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("SuccessStatus(404) did not panic")
		}
	}()
	tango.SuccessStatus(http.StatusNotFound)
}

func describedDocument(t *testing.T, route tango.Route) map[string]any {
	t.Helper()
	registry, err := tango.BuildRegistry(tango.Config{InstalledApps: []tango.App{tango.NewApp("books", func(r *tango.Registry) error {
		return r.Routes().Include("/books/", tango.URLs{route})
	})}})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	doc, err := openapi.Document(registry.Routes().Described(), openapi.Options{Title: "t", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(doc)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

// JSONPath fills the OpenAPI request and response from In and Out.
func TestJSONPathFillsTheDocument(t *testing.T) {
	doc := describedDocument(t, tango.JSONPath(http.MethodPost, "/", createBook, tango.SuccessStatus(http.StatusCreated), tango.Name("create")))
	raw, _ := json.Marshal(doc)
	text := string(raw)
	for _, want := range []string{`"requestBody"`, `"201"`, `"title"`, `"id"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("document lacks %s: %s", want, text)
		}
	}
}

// A host's own RouteDoc values win over the types.
func TestJSONPathKeepsHostDoc(t *testing.T) {
	doc := describedDocument(t, tango.JSONPath(http.MethodPost, "/", createBook, tango.Doc(tango.RouteDoc{Summary: "Make a book", Responses: map[int]any{202: struct{ Queued bool }{}}})))
	raw, _ := json.Marshal(doc)
	text := string(raw)
	if !strings.Contains(text, "Make a book") || !strings.Contains(text, `"202"`) || strings.Contains(text, `"200"`) {
		t.Fatalf("host doc not kept: %s", text)
	}
	if !strings.Contains(text, `"requestBody"`) {
		t.Fatalf("Body not filled from In: %s", text)
	}
}

func TestJSONPathDocumentsANoContentResponse(t *testing.T) {
	doc := describedDocument(t, tango.JSONPath(http.MethodPost, "/", createBook, tango.SuccessStatus(http.StatusNoContent)))
	raw, _ := json.Marshal(doc)
	if !strings.Contains(string(raw), `"204"`) {
		t.Fatalf("no 204 response: %s", raw)
	}
}
