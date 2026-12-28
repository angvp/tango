package mcp_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/mcp"
)

type lines struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *lines) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(data)
}

// take returns the log lines of event since the last call, and all the text.
func (l *lines) take(t *testing.T, event string) ([]map[string]any, string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	text := l.text.String()
	l.text.Reset()
	var found []map[string]any
	for line := range strings.Lines(text) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		if entry["msg"] == event {
			found = append(found, entry)
		}
	}
	return found, text
}

type loggedInput struct {
	A    string `path:"a"`
	B    string `path:"b"`
	Page int    `query:"page" check:"min=1"`
	Note string `json:"note" check:"required,max=20"`
}

func TestEachToolCallIsLogged(t *testing.T) {
	log := &lines{}
	logger := slog.New(slog.NewJSONHandler(log, nil))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	route := tango.JSONPath("POST", "/{a}-{b}", func(_ *tango.Context, in loggedInput) (string, error) {
		if in.A == "gone" {
			return "", &tango.Error{Status: 404, Message: "no"}
		}
		return "ok", nil
	}, tool("pair"))
	server := serve(t, tango.Config{
		Middleware:    []tango.Middleware{tango.RequestID(), tango.AccessLogger()},
		InstalledApps: []tango.App{mcp.New(mcp.Options{}), appOf("shop", "/shop", route)},
	})
	session := connect(t, server, nil)
	log.take(t, "")

	for _, tt := range []struct {
		arguments         map[string]any
		status            float64
		refused, argument string
	}{
		{map[string]any{"a": "x", "b": "y", "note": "hi"}, 200, "", ""},
		{map[string]any{"a": "gone", "b": "y", "note": "hi"}, 404, "", ""},
		{map[string]any{"a": "x", "b": "y", "note": "SECRET that is far too long"}, 0, "schema", "note"},
		{map[string]any{"a": "x", "b": "y", "note": "hi", "page": "SECRET"}, 0, "schema", "page"},
		{map[string]any{"a": "x", "b": "y"}, 0, "schema", "note"},
		{map[string]any{"a": "x", "b": "y", "note": "hi", "SECRET": 1}, 0, "schema", ""},
		{map[string]any{"a": "SECRET/x", "b": "y", "note": "hi"}, 0, "not a path value", "a"},
		{map[string]any{"a": "SECRET-x", "b": "y", "note": "hi"}, 0, "another path value", "a"},
	} {
		if _, text := call(t, session, "pair", tt.arguments); text == "" {
			t.Fatal("no answer")
		}
		found, text := log.take(t, mcp.EventToolCall)
		if len(found) != 1 || found[0]["tool"] != "pair" || found[0]["request_id"] == nil {
			t.Fatalf("%v: %v", tt.arguments, found)
		}
		if strings.Contains(text, "SECRET") {
			t.Errorf("%v: the log holds what the agent sent: %s", tt.arguments, text)
		}
		entry := found[0]
		if tt.refused == "" {
			if entry["status"] != tt.status || entry["refused"] != nil {
				t.Errorf("%v: %v", tt.arguments, entry)
			}
			if inner, _ := entry["route_request_id"].(string); inner == "" || strings.Count(text, inner) < 2 {
				t.Errorf("route_request_id %q is not the route's own:\n%s", inner, text)
			}
			continue
		}
		reason, _ := entry["refused"].(string)
		argument, _ := entry["argument"].(string)
		if !strings.Contains(reason, tt.refused) || argument != tt.argument || entry["status"] != nil {
			t.Errorf("%v: %v", tt.arguments, entry)
		}
	}
}
