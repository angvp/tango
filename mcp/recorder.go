package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

var errTooLarge = errors.New("mcp: the response is too large for a tool")

// recorder holds a route's response, up to limit bytes.
type recorder struct {
	header   http.Header
	status   int
	body     bytes.Buffer
	limit    int
	overflow bool
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 && status >= 200 {
		r.status = status
	}
}

func (r *recorder) Write(data []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	if r.overflow || r.body.Len()+len(data) > r.limit {
		r.overflow = true
		return 0, errTooLarge
	}
	return r.body.Write(data)
}

// Flush lets a View that flushes run; the result is sent whole anyway.
func (r *recorder) Flush() { r.WriteHeader(http.StatusOK) }

// result is the response as a tool's result. An HTTP error is a tool error
// with the body an HTTP client would read, so the agent can correct itself.
func (r *recorder) result(structured bool) *sdk.CallToolResult {
	r.WriteHeader(http.StatusOK)
	text := strings.TrimSpace(r.body.String())
	switch {
	case r.overflow:
		return failure(fmt.Sprintf("the call was made, but its response is over %d bytes and was not returned; ask for less", r.limit))
	case r.status >= 300 && r.status < 400:
		return failure(fmt.Sprintf("%d %s: the route redirects, which a tool does not follow", r.status, http.StatusText(r.status)))
	case !utf8.ValidString(text):
		return failure("the call was made, but its response is not text and was not returned")
	case r.status >= 400 && text == "":
		return failure(fmt.Sprintf("%d %s", r.status, http.StatusText(r.status)))
	case r.status >= 400:
		return failure(text)
	}
	result := &sdk.CallToolResult{Content: []sdk.Content{}}
	if text == "" {
		return result
	}
	result.Content = append(result.Content, &sdk.TextContent{Text: text})
	if structured && strings.HasPrefix(text, "{") && json.Valid([]byte(text)) {
		result.StructuredContent = json.RawMessage(text)
	}
	return result
}
