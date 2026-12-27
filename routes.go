package tango

import (
	"reflect"
	"slices"
)

// URLs is a plain list of Route values.
type URLs []Route

// Route declares how an HTTP method and path pattern map to a View.
type Route struct {
	method     string
	pattern    string
	view       View
	name       string
	middleware []Middleware
	doc        *RouteDoc
	compress   *compression
	guards     []func(View) View
	bearer     bool
	input      reflect.Type // JSONPath's In, or nil
}

// RouteOption customizes a Route during construction.
type RouteOption func(*Route)

// Path constructs a Route declaration without executing its View.
func Path(method, pattern string, view View, opts ...RouteOption) Route {
	route := Route{
		method:  method,
		pattern: pattern,
		view:    view,
	}

	for _, opt := range opts {
		opt(&route)
	}
	return route
}

// Guard wraps the route's View in functions that decide whether it may run,
// such as jwt.Require. The first one is outermost. With JSONPath, a guard runs
// before the body and the parameters are read.
func Guard(guards ...func(View) View) RouteOption {
	return func(route *Route) {
		route.guards = slices.Concat(route.guards, guards) // copies of a route share no array
	}
}

// Bearer marks the route as needing an `Authorization: Bearer` token in
// generated documentation, like RouteDoc.Bearer, wherever Doc comes in the
// options. It checks nothing: pair it with a Guard.
func Bearer() RouteOption {
	return func(route *Route) { route.bearer = true }
}

// Name attaches a name to a Route declaration.
func Name(name string) RouteOption {
	return func(route *Route) {
		route.name = name
	}
}

// Use attaches Middleware to one Route. Middleware runs before *Context is
// constructed; the first middleware passed is outermost.
func Use(middleware ...Middleware) RouteOption {
	return func(route *Route) {
		route.middleware = slices.Concat(route.middleware, middleware)
	}
}

// Method returns the route's HTTP method.
func (r Route) Method() string {
	return r.method
}

// Pattern returns the route's path pattern.
func (r Route) Pattern() string {
	return r.pattern
}

// View returns the route's view, inside its guards.
func (r Route) View() View {
	view := r.view
	for _, guard := range slices.Backward(r.guards) {
		view = guard(view)
	}
	return view
}

// documentation is the route's RouteDoc with what its other options say.
func (r Route) documentation() *RouteDoc {
	if !r.bearer {
		return r.doc
	}
	doc := RouteDoc{}
	if r.doc != nil {
		doc = *r.doc
	}
	doc.Bearer = true
	return &doc
}

// Name returns the route's optional name.
func (r Route) Name() string {
	return r.name
}

// Middleware returns the route-scoped Middleware attached to this Route.
func (r Route) Middleware() []Middleware {
	return append([]Middleware(nil), r.middleware...)
}
