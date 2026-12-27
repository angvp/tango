package tango

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/angvp/tango/internal/observabilitysafe"
	"github.com/angvp/tango/observability"
	"github.com/go-chi/chi/v5"
)

// ErrMalformedPattern is returned when a route pattern has unbalanced
// parameter placeholders (e.g. an unclosed "{").
var ErrMalformedPattern = errors.New("tango: malformed route pattern")

// ErrDuplicateRouteName is returned when two routes resolve to the same
// fully-qualified name.
var ErrDuplicateRouteName = errors.New("tango: duplicate route name")

// ErrRegistrationNotComplete is returned by Handler and Reverser when
// Registry.RunRegistration has not yet completed.
var ErrRegistrationNotComplete = errors.New("tango: registration not complete")

// includedRoute is a Route after it has been mounted under a prefix and had
// its name namespace-qualified by Include.
type includedRoute struct {
	method        string
	pattern       string
	view          View
	qualifiedName string
	middleware    []Middleware
	prefix        string
	doc           *RouteDoc
	compress      *compression
}

// RouteRegistry is the sub-registry apps contribute routes to, mirroring
// the shape of Registry's other sub-APIs.
type RouteRegistry struct {
	registry        *Registry
	included        []includedRoute
	router          routerConfig
	logger          *slog.Logger
	recorder        observability.Recorder
	recorderEnabled bool
}

// routerConfig is what Config decides about the compiled router: global
// middleware, what it wraps, and the Views answering Unmatched requests.
type routerConfig struct {
	middleware       []Middleware
	scope            MiddlewareScope
	notFound         View
	methodNotAllowed View
	errorPages       *errorPages
}

// IncludeOption customizes one Include call.
type IncludeOption func(*includeConfig)

type includeConfig struct {
	middleware []Middleware
}

// WithMiddleware attaches Middleware to every Route mounted by one Include
// call. Middleware runs before *Context is constructed; the first middleware
// passed is outermost.
func WithMiddleware(middleware ...Middleware) IncludeOption {
	return func(config *includeConfig) {
		config.middleware = append(config.middleware, middleware...)
	}
}

// Routes returns the route sub-registry, creating it on first use.
func (r *Registry) Routes() *RouteRegistry {
	if r.routes == nil {
		r.routes = &RouteRegistry{registry: r}
	}
	return r.routes
}

// Include mounts routes under prefix, namespace-qualifying any named route
// and normalizing trailing slashes so Include("/users", ...) and
// Include("/users/", ...) behave identically. It fails fast on a malformed
// pattern or a duplicate fully-qualified name within this call's routes,
// registering none of them in that case. Cross-call duplicate detection is
// deferred to Handler/Reverser compile time.
func (rr *RouteRegistry) Include(prefix string, routes []Route, opts ...IncludeOption) error {
	config := includeConfig{}
	for _, opt := range opts {
		opt(&config)
	}
	namespace := strings.Trim(prefix, "/")

	resolved := make([]includedRoute, 0, len(routes))
	seenNames := make(map[string]struct{}, len(routes))

	for _, route := range routes {
		if err := validatePattern(route.Pattern()); err != nil {
			return err
		}
		if err := checkPathFields(route.input, route.method, joinPath(prefix, route.pattern)); err != nil {
			return err
		}

		qualifiedName := ""
		if name := route.Name(); name != "" {
			if namespace != "" {
				qualifiedName = namespace + ":" + name
			} else {
				qualifiedName = name
			}

			if _, exists := seenNames[qualifiedName]; exists {
				return fmt.Errorf("%w: %q", ErrDuplicateRouteName, qualifiedName)
			}
			seenNames[qualifiedName] = struct{}{}
		}

		resolved = append(resolved, includedRoute{
			method:        route.Method(),
			pattern:       joinPath(prefix, route.Pattern()),
			view:          route.View(),
			qualifiedName: qualifiedName,
			middleware:    append(append([]Middleware(nil), config.middleware...), route.Middleware()...),
			prefix:        firstSegment(namespace),
			doc:           route.documentation(),
			compress:      route.compress,
		})
	}

	rr.included = append(rr.included, resolved...)

	return nil
}

// compiled is the result of resolving the full route tree: a plain
// http.Handler plus the name->pattern map Reverser needs, computed once from
// the same included-route data Handler and Reverser both depend on.
type compiled struct {
	handler  http.Handler
	patterns map[string]string
}

// compile builds the chi mux and detects fully-qualified route-name
// collisions between routes contributed by different Include calls (the
// cross-app case Include itself cannot see).
func (rr *RouteRegistry) compile() (*compiled, error) {
	logger := rr.logger
	if logger == nil {
		logger = slog.Default()
	}
	recorder := rr.recorder
	if recorder == nil {
		recorder = observability.NopRecorder{}
	}
	mux := chi.NewRouter()
	mux.Use(answerHEAD(mux))
	patterns := make(map[string]string, len(rr.included))

	for _, route := range rr.included {
		if route.qualifiedName != "" {
			if _, exists := patterns[route.qualifiedName]; exists {
				return nil, fmt.Errorf("%w: %q", ErrDuplicateRouteName, route.qualifiedName)
			}
			patterns[route.qualifiedName] = route.pattern
		}
		mux.Method(route.method, route.pattern, rr.routeHandler(route, logger, recorder))
	}
	rr.answerUnmatched(mux, logger)

	if rr.router.scope == MiddlewareScopeAll {
		return &compiled{handler: rr.wrapRouter(mux, recorder), patterns: patterns}, nil
	}
	return &compiled{handler: mux, patterns: patterns}, nil
}

// routeHandler is the handler the router dispatches route to. Under
// MiddlewareScopeAll, global middleware and metrics wrap the whole router
// instead, so it carries only route's own middleware.
func (rr *RouteRegistry) routeHandler(route includedRoute, logger *slog.Logger, recorder observability.Recorder) http.Handler {
	view := route.view
	terminal := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveView(w, r, view, logger, rr.router.errorPages)
	})
	own := route.middleware
	if route.compress != nil {
		own = append([]Middleware{route.compress.middleware}, own...)
	}
	if rr.router.scope == MiddlewareScopeAll {
		return applyMiddleware(terminal, own)
	}
	handler := applyMiddleware(terminal, append(append([]Middleware(nil), rr.router.middleware...), own...))
	if rr.recorderEnabled {
		handler = instrumentHTTP(handler, recorder)
	}
	return identifyRoute(route.pattern, withErrorPages(handler, rr.router.errorPages))
}

// answerUnmatched hands Unmatched requests to Config's Views, when set. The
// 405 is always set here, because the router's own does not name HEAD in Allow.
func (rr *RouteRegistry) answerUnmatched(mux *chi.Mux, logger *slog.Logger) {
	pages := rr.router.errorPages
	switch {
	case rr.router.notFound != nil:
		mux.NotFound(unmatchedView(rr.router.notFound, logger, pages))
	case pages != nil:
		mux.NotFound(unmatchedPage(pages, http.StatusNotFound, "not_found"))
	}
	switch {
	case rr.router.methodNotAllowed != nil:
		mux.MethodNotAllowed(withAllowHeader(mux, rr.routedMethods(), unmatchedView(rr.router.methodNotAllowed, logger, pages)))
	case pages != nil:
		mux.MethodNotAllowed(withAllowHeader(mux, rr.routedMethods(), unmatchedPage(pages, http.StatusMethodNotAllowed, "method_not_allowed")))
	default:
		mux.MethodNotAllowed(withAllowHeader(mux, rr.routedMethods(), http.HandlerFunc(emptyMethodNotAllowed)))
	}
}

// emptyMethodNotAllowed is the 405 of a host that sets no View or page for it.
func emptyMethodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusMethodNotAllowed)
}

// unmatchedRoute is the route an Unmatched request reports.
const unmatchedRoute = "(unmatched)"

// wrapRouter is MiddlewareScopeAll's handler: it resolves each request's
// route from the request as it arrived, records it, and runs metrics
// (outermost, once) and global middleware around the whole router.
func (rr *RouteRegistry) wrapRouter(mux *chi.Mux, recorder observability.Recorder) http.Handler {
	handler := applyMiddleware(mux, rr.router.middleware)
	if rr.recorderEnabled {
		handler = instrumentHTTP(handler, recorder)
	}
	handler = withErrorPages(handler, rr.router.errorPages)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, withRouteIdentity(r, resolveRoute(mux, r)))
	})
}

// serveView runs view for r as tanGO's View terminal. An error gets the
// generic 500 and a View-error log; a status error answers its own status
// and Error body. A body-limit rejection (413) and a
// malformed request body (400) are the client's errors, so neither is logged.
func serveView(w http.ResponseWriter, r *http.Request, view View, logger *slog.Logger, pages *errorPages) {
	params := make(map[string]string)
	if chiCtx := chi.RouteContext(r.Context()); chiCtx != nil {
		for i, key := range chiCtx.URLParams.Keys {
			params[key] = chiCtx.URLParams.Values[i]
		}
	}

	ctx := newContextWithLogger(w, r, params, logger)
	if err := view(ctx); err != nil {
		if isBodyTooLarge(err) {
			writeError(w, r, pages, http.StatusRequestEntityTooLarge, errorBody{Error: bodyTooLargeMessage})
			return
		}
		if errors.Is(err, ErrInvalidBody) {
			writeError(w, r, pages, http.StatusBadRequest, errorBody{Error: invalidBodyMessage})
			return
		}
		if statusErr, ok := asStatusError(err); ok {
			status := statusErr.status()
			logViewError(ctx, r, err, status)
			writeError(w, r, pages, status, errorBody{Error: statusErr.message(), Code: statusErr.Code, Fields: statusErr.Fields})
			return
		}
		logViewError(ctx, r, err, http.StatusInternalServerError)
		writeError(w, r, pages, http.StatusInternalServerError, errorBody{Error: internalErrorMessage})
	}
}

// logViewError logs a View's error once: at error level for a 5xx, at info
// for a client error.
func logViewError(ctx *Context, r *http.Request, err error, status int) {
	level := slog.LevelError
	if status < http.StatusInternalServerError {
		level = slog.LevelInfo
	}
	observabilitysafe.Call(func() {
		ctx.Logger().LogAttrs(r.Context(), level, EventViewError, slog.Any("error", err), slog.Int("status", status))
	})
}

// unmatchedView answers an Unmatched request with view, reported as route
// "(unmatched)".
func unmatchedView(view View, logger *slog.Logger, pages *errorPages) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		serveView(w, withRouteIdentity(r, unmatchedRoute), view, logger, pages)
	}
}

// withAllowHeader sets the Allow header to those of methods mux routes r's
// path for before calling next, and HEAD with GET, whose route answers it. The
// router gives a replaced 405 handler no Allow header, so it's derived here.
func withAllowHeader(mux *chi.Mux, methods []string, next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := routingPath(r)
		for _, method := range methods {
			if mux.Find(chi.NewRouteContext(), method, path) == "" {
				continue
			}
			w.Header().Add("Allow", method)
			if method == http.MethodGet && mux.Find(chi.NewRouteContext(), http.MethodHead, path) == "" {
				w.Header().Add("Allow", http.MethodHead)
			}
		}
		next.ServeHTTP(w, r)
	}
}

// routedMethods are the distinct methods the included routes use, in
// first-seen order, spelled as the router stores them.
func (rr *RouteRegistry) routedMethods() []string {
	var methods []string
	for _, route := range rr.included {
		method := strings.ToUpper(route.method)
		if !slices.Contains(methods, method) {
			methods = append(methods, method)
		}
	}
	return methods
}

// routingPath is the path chi routes r on: the escaped path when there is
// one.
func routingPath(r *http.Request) string {
	path := r.URL.RawPath
	if path == "" {
		path = r.URL.Path
	}
	if path == "" {
		path = "/"
	}
	return path
}

// resolveRoute returns the pattern of the route mux would dispatch r to,
// or unmatchedRoute, without running any handler or middleware. Like
// chi's own dispatch, it routes on the escaped path when there is one.
func resolveRoute(mux *chi.Mux, r *http.Request) string {
	if pattern, _ := matchRoute(mux, r); pattern != "" {
		return pattern
	}
	return unmatchedRoute
}

func (rr *RouteRegistry) setObservability(logger *slog.Logger, recorder observability.Recorder, recorderEnabled bool) {
	rr.logger = logger
	rr.recorder = recorder
	rr.recorderEnabled = recorderEnabled
}

func (rr *RouteRegistry) setRouterConfig(router routerConfig) {
	router.middleware = append([]Middleware(nil), router.middleware...)
	rr.router = router
}

// Handler compiles the full route tree, contributed by every app's Include
// call, into a plain http.Handler. It returns ErrRegistrationNotComplete if
// Registry.RunRegistration has not yet completed, and a non-nil error if two
// different Include calls produced the same fully-qualified route name.
func (rr *RouteRegistry) Handler() (http.Handler, error) {
	if !rr.registry.registrationDone {
		return nil, ErrRegistrationNotComplete
	}

	compiled, err := rr.compile()
	if err != nil {
		return nil, err
	}

	return compiled.handler, nil
}

// Params holds substitution values for a reverse URL lookup.
type Params map[string]string

// Reverser builds a URL for a fully-qualified route name.
type Reverser interface {
	Reverse(name string, params Params) (string, error)
}

// ErrUnknownRouteName is returned by Reverse for a route name that was
// never registered.
var ErrUnknownRouteName = errors.New("tango: unknown route name")

// ErrMissingParam is returned by Reverse when a pattern's placeholder has
// no corresponding entry in params.
var ErrMissingParam = errors.New("tango: missing route param")

type reverser struct {
	patterns map[string]string
}

// Reverse builds the URL for name, substituting params into its pattern's
// placeholders. name must be fully-qualified; there is no local-name form.
func (rv *reverser) Reverse(name string, params Params) (string, error) {
	pattern, exists := rv.patterns[name]
	if !exists {
		return "", fmt.Errorf("%w: %q", ErrUnknownRouteName, name)
	}

	var b strings.Builder
	i := 0
	for i < len(pattern) {
		if pattern[i] != '{' {
			b.WriteByte(pattern[i])
			i++
			continue
		}

		end := strings.IndexByte(pattern[i:], '}')
		if end == -1 {
			return "", fmt.Errorf("%w: %q", ErrMalformedPattern, pattern)
		}
		paramName := pattern[i+1 : i+end]
		value, ok := params[paramName]
		if !ok {
			return "", fmt.Errorf("%w: %q in route %q", ErrMissingParam, paramName, name)
		}
		b.WriteString(value)
		i += end + 1
	}

	return b.String(), nil
}

// Reverser compiles the full route tree (the same compilation Handler
// performs) and returns a Reverser for building URLs from route names. It
// returns ErrRegistrationNotComplete if Registry.RunRegistration has not
// yet completed.
func (rr *RouteRegistry) Reverser() (Reverser, error) {
	if !rr.registry.registrationDone {
		return nil, ErrRegistrationNotComplete
	}

	compiled, err := rr.compile()
	if err != nil {
		return nil, err
	}

	return &reverser{patterns: compiled.patterns}, nil
}

// IncludedNames returns the fully-qualified names of every named route
// included so far, in inclusion order. It exists to make Include's
// namespacing/normalization behavior testable before Handler/Reverser land.
func (rr *RouteRegistry) IncludedNames() []string {
	names := make([]string, 0, len(rr.included))
	for _, route := range rr.included {
		if route.qualifiedName != "" {
			names = append(names, route.qualifiedName)
		}
	}
	return names
}

// IncludedPatterns returns the mounted path pattern of every route included
// so far, in inclusion order.
func (rr *RouteRegistry) IncludedPatterns() []string {
	patterns := make([]string, 0, len(rr.included))
	for _, route := range rr.included {
		patterns = append(patterns, route.pattern)
	}
	return patterns
}

// joinPath mounts pattern under prefix without producing doubled or missing
// slashes, regardless of whether prefix or pattern already carry leading or
// trailing slashes.
func joinPath(prefix, pattern string) string {
	trimmedPrefix := strings.TrimRight(prefix, "/")
	trimmedPattern := "/" + strings.TrimLeft(pattern, "/")

	if trimmedPrefix == "" {
		return trimmedPattern
	}

	return trimmedPrefix + trimmedPattern
}

// validatePattern checks that a route pattern's "{" and "}" placeholders are
// balanced.
func validatePattern(pattern string) error {
	depth := 0
	for _, r := range pattern {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				return fmt.Errorf("%w: %q", ErrMalformedPattern, pattern)
			}
		}
	}
	if depth != 0 {
		return fmt.Errorf("%w: %q", ErrMalformedPattern, pattern)
	}
	return nil
}

// firstSegment returns the part of a path before its first slash.
func firstSegment(path string) string {
	segment, _, _ := strings.Cut(path, "/")
	return segment
}
