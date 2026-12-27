package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/angvp/tango"
	"github.com/angvp/tango/openapi"
	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolName is the form every common client accepts; the protocol alone allows
// longer names and dots.
var toolName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var toolMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// wholeBody is the argument holding a request body that is not an object with
// named fields.
const wholeBody = "body"

// tool is one route as an agent calls it.
type tool struct {
	definition *sdk.Tool
	input      *jsonschema.Resolved
	method     string
	pattern    string // the route's own pattern
	template   string // the path, with {name} placeholders
	path       []string
	query      []string
	body       []string // arguments that are fields of the body
	hasBody    bool
	bodyWhole  bool // the body is the wholeBody argument
}

// newTools returns the tool of every route that names one. Its error joins
// every route that cannot be a tool.
func newTools(routes []tango.DescribedRoute) ([]*tool, error) {
	var tools []*tool
	var problems []error
	named := map[string]string{}
	for _, route := range routes {
		if route.Doc == nil || route.Doc.Tool == "" {
			continue
		}
		where := route.Method + " " + route.Pattern
		if other, taken := named[route.Doc.Tool]; taken {
			problems = append(problems, fmt.Errorf("mcp: %s: tool %q is already the name of %s", where, route.Doc.Tool, other))
			continue
		}
		named[route.Doc.Tool] = where
		built, err := newTool(route)
		if err != nil {
			problems = append(problems, fmt.Errorf("mcp: %s: %w", where, err))
			continue
		}
		tools = append(tools, built)
	}
	return tools, errors.Join(problems...)
}

func newTool(route tango.DescribedRoute) (*tool, error) {
	doc := *route.Doc
	doc.Hidden = false // hidden from the document, not from agents
	route.Doc = &doc
	route.Method = strings.ToUpper(route.Method)
	switch {
	case !toolName.MatchString(doc.Tool):
		return nil, fmt.Errorf("tool name %q must be 1 to 64 letters, digits, _ or -", doc.Tool)
	case !slices.Contains(toolMethods, route.Method):
		return nil, fmt.Errorf("a %s route cannot be a tool", route.Method)
	case strings.HasSuffix(route.Pattern, "*"):
		return nil, errors.New("a wildcard path cannot be a tool")
	}
	template, op, err := describe(route)
	if err != nil {
		return nil, err
	}
	built := &tool{method: route.Method, pattern: route.Pattern, template: template}
	input, err := built.inputSchema(op)
	if err != nil {
		return nil, err
	}
	if built.input, err = resolve(input); err != nil {
		return nil, err
	}
	built.definition = &sdk.Tool{
		Name:        doc.Tool,
		Description: strings.TrimSpace(doc.Summary + "\n\n" + doc.Description),
		InputSchema: input,
		Annotations: annotations(route.Method),
	}
	if output := op.outputSchema(); output != nil {
		built.definition.OutputSchema = output
	}
	return built, nil
}

// annotations are hints for the client, derived from what the HTTP method
// promises. They guard nothing.
func annotations(method string) *sdk.ToolAnnotations {
	hints := &sdk.ToolAnnotations{}
	switch method {
	case http.MethodGet:
		hints.ReadOnlyHint = true
	case http.MethodPut:
		hints.IdempotentHint = true
	case http.MethodDelete:
		destructive := true
		hints.IdempotentHint = true
		hints.DestructiveHint = &destructive
	}
	return hints
}

// operation is what the OpenAPI document says of one route.
type operation struct {
	Parameters []struct {
		Name        string         `json:"name"`
		In          string         `json:"in"`
		Description string         `json:"description"`
		Required    bool           `json:"required"`
		Schema      map[string]any `json:"schema"`
	} `json:"parameters"`
	RequestBody *content           `json:"requestBody"`
	Responses   map[string]content `json:"responses"`

	components map[string]map[string]any
}

type content struct {
	Content map[string]struct {
		Schema map[string]any `json:"schema"`
	} `json:"content"`
}

func (c content) schema() map[string]any { return c.Content["application/json"].Schema }

// describe reads route from an OpenAPI document of that route alone, so a
// tool's schemas and the published document cannot disagree.
func describe(route tango.DescribedRoute) (string, *operation, error) {
	document, err := openapi.Document([]tango.DescribedRoute{route}, openapi.Options{})
	if err != nil {
		return "", nil, err
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		return "", nil, err
	}
	var read struct {
		Paths      map[string]map[string]*operation `json:"paths"`
		Components struct {
			Schemas map[string]map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(encoded, &read); err != nil {
		return "", nil, err
	}
	for template, methods := range read.Paths {
		for _, op := range methods {
			op.components = read.Components.Schemas
			return template, op, nil
		}
	}
	return "", nil, errors.New("the route is not in the OpenAPI document")
}
