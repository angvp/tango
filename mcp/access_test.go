package mcp_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/auth/jwt"
	"github.com/angvp/tango/mcp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func tokens(t *testing.T) (*jwt.Service, string) {
	t.Helper()
	service, err := jwt.NewService(jwt.Key{ID: "k", Secret: []byte(strings.Repeat("s", 32))}, nil, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	token, err := service.Issue("ana", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return service, token
}

func whoami(ctx *tango.Context) error {
	claims, _ := jwt.FromContext(ctx.Context())
	return ctx.JSON(http.StatusOK, claims.Subject)
}

func TestTheRoutesOwnAuthenticationGuardsTheTool(t *testing.T) {
	service, token := tokens(t)
	server := serveTools(t, mcp.Options{}, tango.Path("GET", "/me", jwt.Require(whoami), tango.Use(service.Middleware(jwt.BearerToken)), tool("me")))
	if result, text := call(t, connect(t, server, headers{"Authorization": "Bearer " + token}), "me", nil); result.IsError || text != `"ana"` {
		t.Errorf("with a token = %v %s", result.IsError, text)
	}
	if result, _ := call(t, connect(t, server, nil), "me", nil); !result.IsError {
		t.Error("the tool ran without a token")
	}
}

// Claims verified for the MCP path must not count as the route's own check.
func TestContextValuesDoNotCrossIntoTheRoute(t *testing.T) {
	service, token := tokens(t)
	server := serveTools(t, mcp.Options{Middleware: []tango.Middleware{service.Middleware(jwt.BearerToken)}},
		tango.Path("GET", "/me", jwt.Require(whoami), tool("me")))
	if result, text := call(t, connect(t, server, headers{"Authorization": "Bearer " + token}), "me", nil); !result.IsError {
		t.Errorf("claims from the MCP path reached the route: %s", text)
	}
}

func TestMiddlewareGuardsListingAndCalling(t *testing.T) {
	refuse := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	}
	server := serveTools(t, mcp.Options{Middleware: []tango.Middleware{refuse}}, orderRoute())
	for _, method := range []string{"tools/list", "tools/call"} {
		if status, _ := post(t, server, `{"jsonrpc":"2.0","id":1,"method":"`+method+`"}`, nil); status != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", method, status)
		}
	}
}

func TestGlobalAndRouteMiddlewareRunForACall(t *testing.T) {
	for _, scope := range []tango.MiddlewareScope{tango.Config{}.MiddlewareScope, tango.MiddlewareScopeAll} {
		var global, own atomic.Int32
		count := func(n *atomic.Int32) tango.Middleware {
			return func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasPrefix(r.URL.Path, "/shop/") {
						n.Add(1)
					}
					next.ServeHTTP(w, r)
				})
			}
		}
		server := serve(t, tango.Config{
			Middleware: []tango.Middleware{count(&global)}, MiddlewareScope: scope,
			InstalledApps: []tango.App{mcp.New(mcp.Options{}), appOf("shop", "/shop",
				tango.JSONPath("GET", "/x", func(*tango.Context, struct{}) (string, error) { return "", nil }, tango.Use(count(&own)), tool("x")))},
		})
		call(t, connect(t, server, nil), "x", nil)
		if global.Load() != 1 || own.Load() != 1 {
			t.Errorf("scope %v: global ran %d times and route middleware %d, want 1 and 1", scope, global.Load(), own.Load())
		}
	}
}

func TestOnlyNamedHeadersAreForwarded(t *testing.T) {
	var got http.Header
	var remote string
	route := tango.Path("GET", "/x", func(ctx *tango.Context) error {
		got, remote = ctx.Request().Header, ctx.Request().RemoteAddr
		return nil
	}, tool("x"))
	server := serveTools(t, mcp.Options{ForwardHeaders: []string{"x-forwarded-for"}}, route)
	call(t, connect(t, server, headers{"Authorization": "Bearer t", "Cookie": "session=1", "X-Forwarded-For": "10.0.0.9", "X-Other": "1"}), "x", nil)
	want := map[string]string{"Authorization": "Bearer t", "X-Forwarded-For": "10.0.0.9", "Accept": "application/json"}
	if len(got) != len(want) {
		t.Errorf("headers = %v, want %v", got, want)
	}
	for name, value := range want {
		if got.Get(name) != value {
			t.Errorf("%s = %q, want %q", name, got.Get(name), value)
		}
	}
	if !strings.HasPrefix(remote, "127.0.0.1:") {
		t.Errorf("remote address = %q, want the caller's", remote)
	}
}

func TestForwardingCookiesIsRefused(t *testing.T) {
	registry, err := tango.BuildRegistry(tango.Config{InstalledApps: []tango.App{mcp.New(mcp.Options{ForwardHeaders: []string{"cookie"}})}})
	if err == nil {
		err = registry.RunRegistration()
	}
	if err == nil || !strings.Contains(err.Error(), "Cookie") {
		t.Errorf("err = %v, want a refusal of Cookie", err)
	}
}

func TestAClientThatLeavesCancelsTheRoute(t *testing.T) {
	started, cancelled := make(chan struct{}), make(chan struct{})
	server := serveTools(t, mcp.Options{}, tango.Path("GET", "/slow", func(ctx *tango.Context) error {
		close(started)
		select {
		case <-ctx.Context().Done():
			close(cancelled)
		case <-time.After(5 * time.Second): // so a failure is a failure, not a hang
		}
		return nil
	}, tool("slow")))
	session := connect(t, server, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _, _ = session.CallTool(ctx, &sdk.CallToolParams{Name: "slow"}) }()
	<-started
	cancel()
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the route was not cancelled")
	}
}

func TestConcurrentCallsKeepTheirOwnState(t *testing.T) {
	server := serveTools(t, mcp.Options{}, tango.JSONPath("GET", "/{id}", func(ctx *tango.Context, _ struct{}) (string, error) {
		return ctx.Param("id") + ctx.Request().Header.Get("Authorization"), nil
	}, tool("echo")))
	var wait sync.WaitGroup
	for caller := range 8 {
		auth := fmt.Sprintf("Bearer %d", caller)
		session := connect(t, server, headers{"Authorization": auth})
		wait.Go(func() {
			for n := range 20 {
				id := fmt.Sprintf("%d-%d", caller, n)
				result, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: "echo", Arguments: map[string]any{"id": id}})
				if err != nil {
					t.Error(err)
					return
				}
				if text := result.Content[0].(*sdk.TextContent).Text; text != `"`+id+auth+`"` {
					t.Errorf("got %s, want %s", text, id+auth)
				}
			}
		})
	}
	wait.Wait()
}

func TestRequestsRefusedBeforeAnyTool(t *testing.T) {
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	open := serveTools(t, mcp.Options{}, orderRoute())
	named := serveTools(t, mcp.Options{Hosts: []string{"shop.example.com"}}, orderRoute())
	host := func(name string) func(*http.Request) { return func(r *http.Request) { r.Host = name } }
	if status, body := post(t, open, " \n["+list+","+list+"]", nil); status != http.StatusBadRequest || !strings.Contains(body, "batch_refused") {
		t.Errorf("batch = %d %s", status, body)
	}
	if status, body := post(t, open, list, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); status != http.StatusForbidden || !strings.Contains(body, "cross_origin") {
		t.Errorf("cross origin = %d %s", status, body)
	}
	if status, _ := post(t, open, list, host("shop.example.com")); status != http.StatusForbidden {
		t.Errorf("a public host on loopback without Hosts = %d, want 403", status)
	}
	if status, body := post(t, named, list, host("Shop.example.com:443")); status != http.StatusOK || !strings.Contains(body, "get_order_status") {
		t.Errorf("a named host = %d %s", status, body)
	}
	if status, body := post(t, named, list, host("evil.example")); status != http.StatusForbidden || !strings.Contains(body, "unknown_host") {
		t.Errorf("another host = %d %s", status, body)
	}
}
