package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/angvp/tango"
)

// defaultRoot is where the admin is served without WithPath. It starts and
// ends with a slash, as every root does.
const defaultRoot = "/admin/"

// ErrInvalidPath is returned while registering an admin whose WithPath is not
// a usable path.
var ErrInvalidPath = errors.New("admin: invalid path")

// WithPath serves the whole admin under path instead of /admin/: its pages,
// login, static files, cookies and redirects, and the pages a host adds with
// RegisterPage. Nothing is served at /admin/ then. An empty path keeps
// /admin/, so an optional environment variable can be passed as it is:
//
//	admin.New(store, admin.WithPath(os.Getenv("ADMIN_PATH")))
//
// path is one or more segments of letters, digits, "-", "_", "." and "~", such
// as "/backoffice/" or "/internal/panel/"; the slash at either end is
// optional. Any other path fails registering the admin, and so tango check,
// which also reports a route of another app under path and an empty path.
//
// A path that is hard to guess keeps away scanners that try /admin/. It is not
// access control: the path shows in links, logs and browser history. Every
// answer under a changed path carries "X-Robots-Tag: noindex".
func WithPath(path string) Option {
	return func(c *adminConfig) { c.path, c.pathSet = path, true }
}

// rootSegmentRE is one segment of a root. A leading dot is refused, and with it
// "." and "..".
var rootSegmentRE = regexp.MustCompile(`^[A-Za-z0-9_~-][A-Za-z0-9._~-]*$`)

// cleanRoot returns raw with one slash at each end, or defaultRoot when raw is
// empty.
func cleanRoot(raw string) (string, error) {
	if raw == "" {
		return defaultRoot, nil
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(raw, "/"), "/")
	if trimmed == "" {
		return "", fmt.Errorf("%w: WithPath(%q) would serve the admin over the whole site", ErrInvalidPath, raw)
	}
	for segment := range strings.SplitSeq(trimmed, "/") {
		if !rootSegmentRE.MatchString(segment) {
			return "", fmt.Errorf("%w: WithPath(%q): segment %q must match %s", ErrInvalidPath, raw, segment, rootSegmentRE)
		}
	}
	return "/" + trimmed + "/", nil
}

type rootKey struct{}

// withRoot is the admin's outermost middleware: it records root for the pages,
// widgets and redirects that build an admin URL.
func withRoot(root string) tango.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if root != defaultRoot {
				w.Header().Set("X-Robots-Tag", "noindex")
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), rootKey{}, root)))
		})
	}
}

// rootFrom is the path of the admin serving ctx's request, or defaultRoot
// outside one.
func rootFrom(ctx context.Context) string {
	if ctx != nil {
		if root, ok := ctx.Value(rootKey{}).(string); ok {
			return root
		}
	}
	return defaultRoot
}

// URL is the address of a page of the admin that is serving ctx's request, for
// the links and forms of a Page or a Widget, wherever WithPath put the admin.
// Each segment is escaped, and the result ends with a slash:
//
//	admin.URL(ctx.Context(), "stock")               // /admin/stock/
//	admin.URL(ctx.Context(), "book", "7", "delete") // /admin/book/7/delete/
//	admin.URL(ctx.Context())                        // /admin/
//
// Only a request to the admin knows its path. With any other context, such as
// a page of the public site, URL answers for the default /admin/.
func URL(ctx context.Context, segments ...string) string {
	var b strings.Builder
	b.WriteString(rootFrom(ctx))
	for _, segment := range segments {
		b.WriteString(url.PathEscape(segment))
		b.WriteByte('/')
	}
	return b.String()
}

// pathChecks reports what is wrong with a WithPath that did register: an empty
// one, which is usually a variable left unset, and a root another app also
// serves routes under, where one of the two would answer the other's requests.
func (a checkedApp) pathChecks() []tango.AppCheck {
	if !a.state.pathSet {
		return nil
	}
	const description = "admin.WithPath"
	root := a.state.root
	if a.state.pathEmpty {
		return []tango.AppCheck{{Description: description, Level: tango.Warning, Err: fmt.Errorf(
			"the path is empty, so the admin is served at %s; if it comes from an environment variable, check that it is set", root)}}
	}
	var others []string
	for i, pattern := range a.state.registry.Routes().IncludedPatterns() {
		own := i >= a.state.firstRoute && i < a.state.endRoute
		if !own && (strings.HasPrefix(pattern, root) || pattern == strings.TrimSuffix(root, "/")) && !slices.Contains(others, pattern) {
			others = append(others, pattern)
		}
	}
	if len(others) == 0 {
		return []tango.AppCheck{{Description: description}}
	}
	slices.Sort(others)
	return []tango.AppCheck{{Description: description, Err: fmt.Errorf(
		"the admin is served at %s, where another app has routes too: %s; choose a path no other app uses",
		root, strings.Join(others, ", "))}}
}
