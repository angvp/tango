package admin

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/angvp/tango"
)

// HTMX request and response headers the admin's gate reads and sets. The
// admin knows these headers only; it ships no HTMX and never requires it.
const (
	hxRequestHeader    = "HX-Request"
	hxCurrentURLHeader = "HX-Current-URL"
	hxRedirectHeader   = "HX-Redirect"
	hxRefreshHeader    = "HX-Refresh"
)

// isHTMXRequest reports whether r is an HTMX request. The header shapes the
// answer only; it never changes what the request may do.
func isHTMXRequest(r *http.Request) bool {
	return r.Header.Get(hxRequestHeader) == "true"
}

// loginTarget is the login page with next set to an admin path.
func loginTarget(ctx context.Context, nextPath string) string {
	return rootFrom(ctx) + "login/?next=" + url.QueryEscape(nextPath)
}

// redirectToLogin sends a request without a valid session to the login page.
// A browser navigation is redirected. An HTMX request would follow a redirect
// and swap the login page into its target, so it gets 401 and HX-Redirect,
// with next naming the page the browser shows rather than the fragment URL.
func redirectToLogin(ctx *tango.Context) error {
	request := ctx.Request()
	if !isHTMXRequest(request) {
		return ctx.Redirect(loginTarget(ctx.Context(), safeAdminNext(ctx.Context(), request.URL.Path, rootFrom(ctx.Context()))))
	}
	ctx.ResponseWriter().Header().Set(hxRedirectHeader, loginTarget(ctx.Context(), htmxCurrentAdminPath(request)))
	ctx.ResponseWriter().WriteHeader(http.StatusUnauthorized)
	return nil
}

// htmxCurrentAdminPath is the admin path of the page an HTMX request came
// from, read from HX-Current-URL, or the admin's root when that header is missing,
// unparsable, on another host or outside the admin.
func htmxCurrentAdminPath(r *http.Request) string {
	fallback := rootFrom(r.Context())
	current, err := url.Parse(r.Header.Get(hxCurrentURLHeader))
	if err != nil || (current.Scheme != "http" && current.Scheme != "https") {
		return fallback
	}
	if !strings.EqualFold(current.Host, r.Host) {
		return fallback
	}
	return safeAdminNext(r.Context(), current.Path, fallback)
}

// markHTMXRefresh asks an HTMX request's page to reload instead of swapping
// the error page the caller is about to render. It does nothing for other
// requests.
func markHTMXRefresh(ctx *tango.Context) {
	if isHTMXRequest(ctx.Request()) {
		ctx.ResponseWriter().Header().Set(hxRefreshHeader, "true")
	}
}
