package accounts

import (
	"net/http"

	"github.com/angvp/tango"

	"github.com/angvp/tango/internal/security"
)

// csrfFieldName is the hidden form field every accounts form carries its
// CSRF token in.
const csrfFieldName = "csrf_token"

// preSessionCSRFCookieName is a short-lived cookie CSRF-protecting the
// pre-session forms (login, register) — there is no AccountSession yet at
// that point to derive a token from, unlike a form rendered after login.
// Scoped to /accounts/ so both forms share one cookie.
const preSessionCSRFCookieName = "tango_account_pre_session_csrf"

// ensurePreSessionCSRFCookie returns the current pre-session CSRF cookie's
// value, issuing a fresh one first if none exists yet, to be rendered as a
// pre-session form's hidden csrf_token field.
func ensurePreSessionCSRFCookie(w http.ResponseWriter, r *http.Request) (string, error) {
	return security.EnsurePreSessionCSRF(w, r, preSessionCSRFCookieName, "/accounts/")
}

// verifyPreSessionCSRF reports whether the submitted csrf_token form value
// matches the pre-session CSRF cookie set when the form was rendered.
func verifyPreSessionCSRF(r *http.Request) bool {
	return security.VerifyPreSessionCSRF(r, preSessionCSRFCookieName, csrfFieldName)
}

// submittedCSRFToken is the csrf_token a request submitted, for
// re-rendering its form. Call it only after verifyPreSessionCSRF accepted
// the request, when it equals the pre-session cookie's value.
func submittedCSRFToken(r *http.Request) string {
	return r.PostFormValue(csrfFieldName)
}

// forbiddenCSRF writes a generic 403 for a rejected CSRF token.
func forbiddenCSRF(ctx *tango.Context) error {
	return ctx.JSON(http.StatusForbidden, map[string]string{"error": "invalid or missing CSRF token"})
}
