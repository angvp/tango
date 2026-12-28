package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"

	"github.com/go-chi/chi/v5"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxResponse bounds a tool's result: it is held in memory, and it is meant
// for a model to read.
const maxResponse = 1 << 20

// outerKey holds the MCP request in the context the SDK passes to a tool.
type outerKey struct{}

// caller runs tool calls as requests through the app's router.
type caller struct {
	router  http.Handler
	routes  *chi.Mux // every route, to match a path without running anything
	headers []string
	logger  *slog.Logger
}

func (c *caller) call(ctx context.Context, t *tool, arguments json.RawMessage) (result *sdk.CallToolResult) {
	// A tool runs outside net/http's own goroutine, where a panic would end
	// the process.
	defer func() {
		if value := recover(); value != nil {
			c.logger.Error("mcp: a tool call panicked",
				slog.String("tool", t.definition.Name), slog.Any("panic", value), slog.String("stack", string(debug.Stack())))
			result = failure("internal error")
		}
	}()
	outer, ok := ctx.Value(outerKey{}).(*http.Request)
	if !ok {
		c.logger.Error("mcp: a tool was called outside a request", slog.String("tool", t.definition.Name))
		return failure("internal error")
	}
	target, body, refused := c.target(t, arguments)
	if refused != nil {
		c.logCall(t, outer, refused, nil)
		return failure("invalid arguments: " + refused.text)
	}
	// The route gets a context of its own: only the caller going away crosses
	// over, never a value that middleware on the MCP path stored.
	inner, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer context.AfterFunc(outer.Context(), cancel)()

	request := c.newRequest(inner, outer, t, target, body)
	response := &recorder{header: http.Header{}, limit: maxResponse}
	c.router.ServeHTTP(response, request)
	result = response.result(t.definition.OutputSchema != nil)
	c.logCall(t, outer, nil, response)
	return result
}

// target is the URL and body of a call, once they are sure to reach the
// tool's own route with the values the agent sent.
func (c *caller) target(t *tool, arguments json.RawMessage) (*url.URL, []byte, *refusal) {
	target, sent, body, err := t.request(arguments)
	if err != nil {
		if refused, ok := errors.AsType[*refusal](err); ok {
			return nil, nil, refused
		}
		return nil, nil, &refusal{reason: "the arguments do not match the tool's schema", argument: t.blamed(err.Error()), text: err.Error()}
	}
	// The router prefers /orders/all to /orders/{id}, and skips a pattern whose
	// regular expression does not match, so an argument could otherwise pick a
	// route nobody named as a tool.
	found := chi.NewRouteContext()
	if c.routes.Find(found, t.method, target.Path) != t.pattern {
		return nil, nil, &refusal{reason: "the path arguments reach another route, or none", text: "the path arguments do not name anything this tool can reach"}
	}
	// In /{a}-{b}, a value with a "-" would be split in another place, and the
	// route would act on values the agent did not send.
	for _, name := range t.path {
		if found.URLParam(name) != sent[name] {
			return nil, nil, &refusal{reason: "the route would read another path value", argument: name, text: name + ": the route's path cannot carry this value beside the others"}
		}
	}
	return target, body, nil
}

func (c *caller) newRequest(ctx context.Context, outer *http.Request, t *tool, target *url.URL, body []byte) *http.Request {
	request := (&http.Request{
		Method:     t.method,
		URL:        target,
		RequestURI: target.RequestURI(),
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{},
		Body:       http.NoBody,
		Host:       outer.Host,
		RemoteAddr: outer.RemoteAddr,
		TLS:        outer.TLS,
	}).WithContext(ctx)
	for _, name := range append([]string{"Authorization"}, c.headers...) {
		if values := outer.Header.Values(name); len(values) > 0 {
			request.Header[http.CanonicalHeaderKey(name)] = append([]string(nil), values...)
		}
	}
	// Set last: these describe this request, whatever the outer one said.
	request.Header.Set("Accept", "application/json")
	request.Header.Del("Accept-Encoding")
	request.Header.Del("Content-Type")
	request.Header.Del("Content-Length")
	if t.hasBody {
		request.Header.Set("Content-Type", "application/json")
		request.Body = io.NopCloser(bytes.NewReader(body))
		request.ContentLength = int64(len(body))
	}
	return request
}

// request turns a call's arguments into the route's URL, with the path values
// in it, and body.
func (t *tool) request(arguments json.RawMessage) (*url.URL, map[string]string, []byte, error) {
	if len(arguments) == 0 || string(arguments) == "null" {
		arguments = json.RawMessage("{}")
	}
	var instance any
	if err := json.Unmarshal(arguments, &instance); err != nil {
		return nil, nil, nil, err
	}
	if err := t.input.Validate(instance); err != nil {
		// The validator prints a null this way.
		return nil, nil, nil, errors.New(strings.ReplaceAll(err.Error(), "<invalid reflect.Value>", "null"))
	}
	// Raw values, so a number reaches the route with the digits it was sent.
	var args map[string]json.RawMessage
	if err := json.Unmarshal(arguments, &args); err != nil {
		return nil, nil, nil, err
	}
	target, sent, err := t.url(args)
	if err != nil {
		return nil, nil, nil, err
	}
	if !t.hasBody {
		return target, sent, nil, nil
	}
	if t.bodyWhole {
		return target, sent, args[wholeBody], nil
	}
	fields := map[string]json.RawMessage{}
	for _, name := range t.body {
		if value, given := args[name]; given {
			fields[name] = value
		}
	}
	body, err := json.Marshal(fields)
	return target, sent, body, err
}

func (t *tool) url(args map[string]json.RawMessage) (*url.URL, map[string]string, error) {
	sent := map[string]string{}
	replacements := make([]string, 0, 2*len(t.path))
	for _, name := range t.path {
		texts, err := queryValues(args[name])
		if err != nil || len(texts) != 1 {
			return nil, nil, &refusal{reason: "not a path value", argument: name, text: name + ": must be one text, number or boolean"}
		}
		value := texts[0]
		if value == "" || value == "." || value == ".." || strings.Contains(value, "/") {
			return nil, nil, &refusal{reason: "not a path value", argument: name, text: fmt.Sprintf("%s: %q is not a path value", name, value)}
		}
		sent[name] = value
		replacements = append(replacements, "{"+name+"}", value)
	}
	// One pass, so a value that looks like a placeholder is not replaced. Path
	// is the decoded form: url.URL escapes it wherever it is written out.
	target := &url.URL{Path: strings.NewReplacer(replacements...).Replace(t.template)}
	query := url.Values{}
	for _, name := range t.query {
		values, err := queryValues(args[name])
		if err != nil {
			return nil, nil, &refusal{reason: "not a query value", argument: name, text: name + ": " + err.Error()}
		}
		if len(values) > 0 {
			query[name] = values
		}
	}
	target.RawQuery = query.Encode()
	return target, sent, nil
}

// queryValues are the texts of one query argument: none when it is absent or
// null, and one for each item of a list.
func queryValues(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	items, isList := value.([]any)
	if !isList {
		items = []any{value}
	}
	var texts []string
	for _, item := range items {
		switch item := item.(type) {
		case nil:
		case string, bool, json.Number:
			texts = append(texts, fmt.Sprint(item))
		default:
			return nil, errors.New("must be a string, a number, a boolean or a list of them")
		}
	}
	return texts, nil
}

func failure(text string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: text}}}
}
