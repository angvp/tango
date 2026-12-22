package tango

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// matchRoute returns the pattern of the route that answers r and the method it
// was registered with, or "" when none does. A HEAD no HEAD route matches is
// answered by the GET route for its path.
func matchRoute(mux *chi.Mux, r *http.Request) (pattern, method string) {
	path := routingPath(r)
	if pattern := mux.Find(chi.NewRouteContext(), r.Method, path); pattern != "" {
		return pattern, r.Method
	}
	if r.Method == http.MethodHead {
		if pattern := mux.Find(chi.NewRouteContext(), http.MethodGet, path); pattern != "" {
			return pattern, http.MethodGet
		}
	}
	return "", ""
}

// answerHEAD makes mux dispatch a HEAD without a route of its own to the GET
// route for its path. The request keeps its method.
func answerHEAD(mux *chi.Mux) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			if _, method := matchRoute(mux, r); method != http.MethodGet {
				next.ServeHTTP(w, r)
				return
			}
			chi.RouteContext(r.Context()).RouteMethod = http.MethodGet
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			next.ServeHTTP(&headWriter{ResponseWriter: w, ctx: ctx, cancel: cancel}, r.WithContext(ctx))
		})
	}
}

// headWriter ends a HEAD answered by a GET route once its headers are flushed,
// as if the client had left: nothing else reaches it, and the server drops
// what is written without an error, so a View that streams would never stop.
type headWriter struct {
	http.ResponseWriter
	ctx    context.Context
	cancel context.CancelFunc
}

func (w *headWriter) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.ResponseWriter.Write(data)
}

func (w *headWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
	w.cancel()
}

func (w *headWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
