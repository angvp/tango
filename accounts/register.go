package accounts

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/auth"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/internal/security"
)

// minPasswordLength is the baseline minimum for public self-service
// registration — a different trust boundary than admin's operator-run
// CLI, which enforces no minimum at all.
const minPasswordLength = 8

// maxPasswordLength matches bcrypt.GenerateFromPassword's hard limit:
// bcrypt.ErrPasswordTooLong beyond 72 bytes. Enforced here as an explicit,
// friendly validation error instead of letting a long password reach
// bcrypt and surface as an unhandled 500.
const maxPasswordLength = 72

// passwordProblem returns why password can't be used, or the zero message if
// it can: the rules registration and password reset share.
func passwordProblem(password string) message {
	switch {
	case len(password) < minPasswordLength:
		return message{key: "accounts.error.password_short", fallback: "Password must be at least %d characters.", args: []any{minPasswordLength}}
	case len(password) > maxPasswordLength:
		return message{key: "accounts.error.password_long", fallback: "Password must be at most %d characters.", args: []any{maxPasswordLength}}
	}
	return message{}
}

// normalizeEmail lowercases and trims raw, so Alice@Example.com and
// alice@example.com are always treated as the same Account. Applied on
// every write and lookup — the database's unique constraint is not
// case-insensitive on its own.
func normalizeEmail(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// findAccountByEmail returns the Account row for the normalized email, or
// ok=false if none exists. Used only as a fast-path pre-check for a
// friendlier error on the common non-racing path — the database's unique
// constraint, not this lookup, is what actually prevents two concurrent
// registrations for the same email from both succeeding.
func findAccountByEmail(ctx context.Context, store *db.Store, email string) (Account, bool, error) {
	var row Account
	// Email is unique, so at most one row matches.
	query := db.Query{Where: []db.Condition{{Field: "Email", Op: db.OpEq, Value: email}}}
	if err := store.First(ctx, accountMeta(), query, &row); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return Account{}, false, nil
		}
		return Account{}, false, err
	}
	return row, true, nil
}

// registerView handles GET (render the registration form) and POST
// (validate, create the Account, and with mail queue a verification email)
// for /accounts/register/. When signup is disabled, both methods render a
// clear closed-registration response instead — never a bare 404 — since a
// live project may have old links, bookmarks, or indexed pages pointing at
// this route.
func registerView(store *db.Store, cfg accountsConfig, limits registerLimits, m *mailer) tango.View {
	return func(ctx *tango.Context) error {
		if cfg.signupDisabled {
			return render(ctx, http.StatusForbidden, registrationClosedTemplate, nil)
		}
		switch ctx.Request().Method {
		case http.MethodGet, http.MethodHead:
			token, err := ensurePreSessionCSRFCookie(ctx.ResponseWriter(), ctx.Request())
			if err != nil {
				return err
			}
			return render(ctx, http.StatusOK, registerTemplate, registerPageData{
				Next:      safeAccountsNext(ctx.Query("next"), ""),
				CSRFToken: token,
			})
		case http.MethodPost:
			return register(ctx, store, cfg, limits, m)
		default:
			return methodNotAllowed(ctx)
		}
	}
}

// register handles a submitted registration form.
func register(ctx *tango.Context, store *db.Store, cfg accountsConfig, limits registerLimits, m *mailer) error {
	if err := ctx.Request().ParseForm(); err != nil {
		return err
	}
	if !verifyPreSessionCSRF(ctx.Request()) {
		return forbiddenCSRF(ctx)
	}
	attempt, wait, ok := limits.failed.Take(cfg.clientKey(ctx.Request()))
	if !ok {
		return tooManyRequests(ctx, wait)
	}
	defer attempt.End()

	email := normalizeEmail(ctx.Request().PostForm.Get("email"))
	password := ctx.Request().PostForm.Get("password")
	next := ctx.Request().PostForm.Get("next")
	rerender := func(status int, message string) error {
		attempt.Count()
		return render(ctx, status, registerTemplate, registerPageData{
			Next:      next,
			Email:     email,
			Error:     message,
			CSRFToken: submittedCSRFToken(ctx.Request()),
		})
	}
	creation, wait, ok := limits.created.Take(cfg.clientKey(ctx.Request()))
	if !ok {
		return tooManyRequests(ctx, wait)
	}
	defer creation.End()
	outcome, err := registerAccount(ctx.Context(), store, cfg.cost(), email, password)
	if err != nil {
		return err
	}
	if outcome.created() {
		creation.Count()
	}
	if outcome.Problem.set() {
		return rerender(http.StatusBadRequest, outcome.Problem.in(ctx.Context()))
	}
	if outcome.Duplicate {
		return rerender(http.StatusConflict, i18n.T(ctx.Context(), "accounts.error.duplicate", "This email is already registered."))
	}
	account := outcome.Account
	if err := createAccountSession(ctx.Context(), store, cfg, ctx.ResponseWriter(), ctx.Request(), account.ID); err != nil {
		return err
	}
	if m != nil {
		m.queueVerification(ctx.Context(), account, m.pageLinker(verifyPath))
	}
	return ctx.Redirect(safeAccountsNext(next, defaultPostLoginRedirect))
}

// createAccount creates an active Account for email, or reports
// created=false when email is already registered.
func createAccount(ctx context.Context, store *db.Store, cost int, email, password string) (account Account, created bool, err error) {
	if _, exists, err := findAccountByEmail(ctx, store, email); err != nil || exists {
		return Account{}, false, err
	}
	hash, err := auth.HashPasswordCost(password, cost)
	if err != nil {
		return Account{}, false, err
	}
	account = Account{Email: email, PasswordHash: hash, Active: true, CreatedAt: time.Now().UTC()}
	if err := store.Create(ctx, accountMeta(), &account); err != nil {
		if db.IsUniqueConstraintViolation(err) {
			// The pre-check above missed a concurrent registration for the
			// same email — the database's own constraint is the actual
			// correctness boundary, not the pre-check.
			return Account{}, false, nil
		}
		return Account{}, false, err
	}
	return account, true, nil
}

// registerLimits are the per-client limits of registration, which the HTML
// form and the JSON endpoint share.
type registerLimits struct {
	// failed counts the attempts that created nothing.
	failed *security.RateLimiter
	// created counts the accounts created.
	created *security.RateLimiter
}

func tooManyRequests(ctx *tango.Context, wait time.Duration) error {
	ctx.ResponseWriter().Header().Set("Retry-After", security.RetryAfter(wait))
	return ctx.JSON(http.StatusTooManyRequests, map[string]string{"error": "too many attempts, try again later"})
}
