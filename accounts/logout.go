package accounts

import (
	"net/http"

	"github.com/angvp/tango"
	"github.com/angvp/tango/auth"
	"github.com/angvp/tango/db"
)

// logoutView handles POST for /accounts/logout/: deletes only the current
// session's row (the account holder's other sessions, if any, are
// untouched) and clears the cookie. There is no GET route for logout.
//
// It clears only a cookie the request carried. A form on another site can post
// here, and the browser then leaves out the SameSite=Lax cookie but would still
// obey an answer that clears it, so any site could sign a visitor out.
func logoutView(store *db.Store, cfg accountsConfig) tango.View {
	return func(ctx *tango.Context) error {
		if ctx.Request().Method != http.MethodPost {
			return methodNotAllowed(ctx)
		}

		if cookie, err := ctx.Request().Cookie(cfg.sessionCookieName); err == nil {
			if err := auth.DeleteSession(ctx.Context(), store, sessionMeta(), cookie.Value); err != nil {
				return err
			}
			clearSessionCookie(ctx.ResponseWriter(), ctx.Request(), cfg.sessionCookieName)
		}
		return ctx.Redirect("/accounts/login/")
	}
}
