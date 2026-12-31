package accounts

import (
	"net/http"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/internal/security"
)

// loginRateLimitAttempts and loginRateLimitWindow mirror admin's own
// login limiter's tuning — a separate instance from registration's, since
// the two endpoints have different failure semantics.
const (
	loginRateLimitAttempts = 5
	loginRateLimitWindow   = time.Minute
)

// genericLoginError is returned for any login failure — an unknown email,
// a wrong password, or an inactive account are all indistinguishable, so
// an attacker learns nothing about which emails are registered. This is deliberately asymmetric with
// registration's specific duplicate-email error.
const genericLoginError = "Invalid email or password."

// loginView handles GET (render the login form) and POST (verify
// credentials, create a session, redirect) for /accounts/login/.
func loginView(store *db.Store, cfg accountsConfig, limiter *security.RateLimiter) tango.View {
	return func(ctx *tango.Context) error {
		switch ctx.Request().Method {
		case http.MethodGet, http.MethodHead:
			token, err := ensurePreSessionCSRFCookie(ctx.ResponseWriter(), ctx.Request())
			if err != nil {
				return err
			}
			return render(ctx, http.StatusOK, loginTemplate, loginPageData{
				Next:          safeAccountsNext(ctx.Query("next"), ""),
				CSRFToken:     token,
				SignupEnabled: !cfg.signupDisabled,
			})
		case http.MethodPost:
			return logIn(ctx, store, cfg, limiter)
		default:
			return methodNotAllowed(ctx)
		}
	}
}

// logIn handles a submitted login form.
func logIn(ctx *tango.Context, store *db.Store, cfg accountsConfig, limiter *security.RateLimiter) error {
	if err := ctx.Request().ParseForm(); err != nil {
		return err
	}
	if !verifyPreSessionCSRF(ctx.Request()) {
		return forbiddenCSRF(ctx)
	}
	attempt, wait, ok := limiter.Take(cfg.clientKey(ctx.Request()))
	if !ok {
		return tooManyRequests(ctx, wait)
	}
	defer attempt.End()

	email := normalizeEmail(ctx.Request().PostForm.Get("email"))
	password := ctx.Request().PostForm.Get("password")
	next := ctx.Request().PostForm.Get("next")
	account, ok, err := authenticate(ctx.Context(), store, cfg.cost(), email, password)
	if err != nil {
		return err
	}
	if !ok {
		attempt.Count()
		return render(ctx, http.StatusUnauthorized, loginTemplate, loginPageData{
			Next:          next,
			Email:         email,
			Error:         i18n.T(ctx.Context(), "accounts.error.invalid_login", genericLoginError),
			CSRFToken:     submittedCSRFToken(ctx.Request()),
			SignupEnabled: !cfg.signupDisabled,
		})
	}
	rehashPassword(ctx.Context(), ctx.Logger(), store, cfg.cost(), account, password)
	if err := createAccountSession(ctx.Context(), store, cfg, ctx.ResponseWriter(), ctx.Request(), account.ID); err != nil {
		return err
	}
	return ctx.Redirect(safeAccountsNext(next, defaultPostLoginRedirect))
}
