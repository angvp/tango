// Package mcp serves an app's routes as tools for AI agents, over the Model
// Context Protocol (https://modelcontextprotocol.io).
//
// A route is a tool when its tango.RouteDoc sets Tool; nothing else is
// exposed. A tool call is a request through the app's own router: the route's
// middleware, authentication, validation and errors are the ones an HTTP
// client meets.
//
// The package is experimental and is its own Go module.
package mcp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/angvp/tango"
	"github.com/go-chi/chi/v5"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// DefaultPath is where New serves the tools unless Options.Path is set.
const DefaultPath = "/mcp"

// Options configures New. The zero value is usable.
type Options struct {
	// Name identifies the server to its clients. Default "tango".
	Name string
	// Version is the version of the app's tools. Default "0.0.0".
	Version string
	// Instructions is text a client may show its model about the tools as a
	// whole. Empty sends none.
	Instructions string
	// Path is where the tools are served. Default DefaultPath.
	Path string
	// Middleware guards Path, for listing the tools and for calling them. The
	// first is outermost. Without it anyone can list the tools; each call is
	// still guarded by its route. What it stores in the request's context
	// does not reach the route.
	Middleware []tango.Middleware
	// ForwardHeaders names request headers the route receives besides
	// Authorization, such as the client address a trusted proxy sets. Cookie
	// is refused: a tool never acts with a browser's session.
	ForwardHeaders []string
	// Hosts are the host names Path answers to, without a port. Empty accepts
	// any, except that a request arriving on a loopback address must name a
	// loopback host. Set it when a proxy on the same machine passes on the
	// public host name.
	Hosts []string
}

func (o Options) withDefaults() Options {
	if o.Name == "" {
		o.Name = "tango"
	}
	if o.Version == "" {
		o.Version = "0.0.0"
	}
	if o.Path == "" {
		o.Path = DefaultPath
	}
	return o
}

// New returns an App that serves, at Options.Path, every route in the registry
// whose RouteDoc sets Tool. Its place in InstalledApps does not matter.
//
// The transport is Streamable HTTP without sessions, so any replica of the app
// can answer any request.
func New(opts Options) tango.App {
	server := &server{opts: opts.withDefaults(), origins: http.NewCrossOriginProtection()}
	return checkedApp{App: tango.NewApp("mcp", server.register), server: server}
}

// checkedApp adds the tools' check to the app, so `tango check` names a route
// that cannot be a tool.
type checkedApp struct {
	tango.App
	server *server
}

// Checks builds every tool the way the first request would.
func (a checkedApp) Checks() []tango.AppCheck {
	if a.server.registry == nil {
		return nil
	}
	_, err := newTools(a.server.registry.Routes().Described())
	return []tango.AppCheck{{Description: "every route with a Tool name can be served as an agent tool", Err: err}}
}

// server builds the tools on first use: routes are fixed once the app runs.
type server struct {
	opts     Options
	registry *tango.Registry
	origins  *http.CrossOriginProtection

	once    sync.Once
	handler http.Handler
	err     error
}

func (s *server) register(registry *tango.Registry) error {
	for _, name := range s.opts.ForwardHeaders {
		if strings.EqualFold(name, "Cookie") {
			return errors.New("mcp: Options.ForwardHeaders cannot name Cookie: a tool must not act with a browser's session")
		}
	}
	s.registry = registry
	return registry.Routes().Include("", []tango.Route{
		tango.Path(http.MethodPost, s.opts.Path, s.serve,
			tango.Name("mcp.tools"),
			tango.Use(s.opts.Middleware...),
			tango.Doc(tango.RouteDoc{Hidden: true})),
	})
}

func (s *server) build() (http.Handler, error) {
	s.once.Do(func() {
		tools, err := newTools(s.registry.Routes().Described())
		if err != nil {
			s.err = err
			return
		}
		router, err := s.registry.Routes().Handler()
		if err != nil {
			s.err = fmt.Errorf("mcp: %w", err)
			return
		}
		routes := chi.NewRouter()
		for _, route := range s.registry.Routes().Described() {
			routes.Method(route.Method, route.Pattern, http.NotFoundHandler())
		}
		calls := &caller{router: router, routes: routes, headers: s.opts.ForwardHeaders, logger: s.registry.Logger()}
		protocol := sdk.NewServer(
			&sdk.Implementation{Name: s.opts.Name, Version: s.opts.Version},
			// Without Capabilities the SDK advertises logging, which is not served.
			&sdk.ServerOptions{Instructions: s.opts.Instructions, Capabilities: &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}}},
		)
		for _, tool := range tools {
			protocol.AddTool(tool.definition, func(ctx context.Context, request *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
				return calls.call(ctx, tool, request.Params.Arguments), nil
			})
		}
		s.handler = sdk.NewStreamableHTTPHandler(
			func(*http.Request) *sdk.Server { return protocol },
			&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, DisableLocalhostProtection: len(s.opts.Hosts) > 0},
		)
	})
	return s.handler, s.err
}

func (s *server) serve(ctx *tango.Context) error {
	request := ctx.Request()
	if len(s.opts.Hosts) > 0 && !slices.ContainsFunc(s.opts.Hosts, func(host string) bool {
		return strings.EqualFold(host, hostName(request.Host))
	}) {
		return &tango.Error{Status: http.StatusForbidden, Message: "unknown host", Code: "unknown_host"}
	}
	if err := s.origins.Check(request); err != nil {
		return &tango.Error{Status: http.StatusForbidden, Message: "cross-origin request refused", Code: "cross_origin", Err: err}
	}
	handler, err := s.build()
	if err != nil {
		return err
	}
	body, batch := peekBatch(request.Body)
	if batch {
		// One body could otherwise start thousands of requests. Current
		// versions of the protocol have no batches.
		return &tango.Error{Status: http.StatusBadRequest, Message: "JSON-RPC batches are not supported", Code: "batch_refused"}
	}
	request = request.WithContext(context.WithValue(request.Context(), outerKey{}, request))
	request.Body = body
	handler.ServeHTTP(ctx.ResponseWriter(), request)
	return nil
}

// hostName is a Host header's name without its port.
func hostName(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}
	return host
}

// peekBatch reports whether body starts a JSON array, and returns a body that
// still reads whole. A read error is left for the next reader.
func peekBatch(body io.ReadCloser) (io.ReadCloser, bool) {
	reader := bufio.NewReader(body)
	whole := struct {
		io.Reader
		io.Closer
	}{reader, body}
	for {
		next, err := reader.Peek(1)
		if err != nil {
			return whole, false
		}
		switch next[0] {
		case ' ', '\t', '\r', '\n':
			_, _ = reader.Discard(1)
		default:
			return whole, next[0] == '['
		}
	}
}
