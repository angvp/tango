package mcp

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"slices"

	"github.com/angvp/tango"
)

// EventToolCall is the log event of one tool call. It names the tool and never
// holds the values of its arguments.
const EventToolCall = "tango.mcp.tool_call"

// refusal is a call that never reached its route. text is for the agent and
// may repeat what it sent; reason and argument are for the log and never do.
type refusal struct {
	reason   string
	argument string // the tool's own name for it; "" when it has none
	text     string
}

func (r *refusal) Error() string { return r.text }

// logCall writes one line for a call. A logger that panics must not change
// the call's result.
func (c *caller) logCall(t *tool, outer *http.Request, refused *refusal, response *recorder) {
	defer func() { _ = recover() }()
	attrs := []slog.Attr{slog.String("tool", t.definition.Name)}
	if id, ok := tango.RequestIDFromContext(outer.Context()); ok {
		attrs = append(attrs, slog.String("request_id", id))
	}
	if refused != nil {
		attrs = append(attrs, slog.String("refused", refused.reason))
		if refused.argument != "" {
			attrs = append(attrs, slog.String("argument", refused.argument))
		}
	} else {
		if id := response.header.Get("X-Request-ID"); id != "" {
			attrs = append(attrs, slog.String("route_request_id", id))
		}
		attrs = append(attrs, slog.Int("status", response.status))
	}
	c.logger.LogAttrs(outer.Context(), slog.LevelInfo, EventToolCall, attrs...)
}

var (
	propertyPath      = regexp.MustCompile(`/properties/([^/:\s]+)`)
	missingProperties = regexp.MustCompile(`missing properties: (\[[^\]]*\])`)
)

// blamed is the argument a schema error is about. The error may hold the
// caller's text, so only a name the tool itself declares is returned.
func (t *tool) blamed(problem string) string {
	var names []string
	for _, match := range propertyPath.FindAllStringSubmatch(problem, -1) {
		names = append(names, match[1])
	}
	for _, match := range missingProperties.FindAllStringSubmatch(problem, -1) {
		var missing []string
		_ = json.Unmarshal([]byte(match[1]), &missing) // no names when it does not parse
		names = append(names, missing...)
	}
	for _, name := range names {
		if slices.Contains(t.path, name) || slices.Contains(t.query, name) || slices.Contains(t.body, name) || (t.bodyWhole && name == wholeBody) {
			return name
		}
	}
	return ""
}
