// Package originguard is the Origin and Sec-Fetch-Site check as a
// middleware, for the surfaces that carry their own CSRF token (accounts and
// the admin). csrf.WithOriginCheck is the same check for a host's own forms.
package originguard

import (
	"net/http"

	"github.com/angvp/tango"
	"github.com/angvp/tango/internal/security"
)

// Message and Code are what a refused request is answered with.
const (
	Message = "cross-origin request refused"
	Code    = "invalid_origin"
)

// New validates trusted (see security.NormalizeOrigins) and returns the
// middleware: an unsafe request that security.OriginAllowed refuses gets a
// 403, and everything else reaches the next handler unchanged. Safe methods
// are never checked.
func New(trusted []string) (tango.Middleware, error) {
	origins, err := security.NormalizeOrigins(trusted)
	if err != nil {
		return nil, err
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !safeMethod(r.Method) && !security.OriginAllowed(r, origins) {
				if !tango.WriteError(w, r, &tango.Error{Status: http.StatusForbidden, Message: Message, Code: Code}) {
					http.Error(w, Message, http.StatusForbidden)
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}

func safeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	}
	return false
}
