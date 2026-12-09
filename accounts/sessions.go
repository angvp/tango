package accounts

import (
	"errors"

	"github.com/angvp/tango"
	"github.com/angvp/tango/auth"
	"github.com/angvp/tango/db"
)

// ErrNotLoggedIn is what RevokeSession and RevokeOtherSessions return when
// the request carries no valid session of an active Account.
var ErrNotLoggedIn = errors.New("tango accounts: no logged-in account")

// ListSessions returns the requesting Account's live sessions, oldest
// first, with the request's own marked Current, for a host's "your
// sessions" page. ok is false when the request has no valid session. It
// never returns a session cookie: each entry's Key names the session for
// RevokeSession. cookieName must match accounts.New's, as for
// CurrentAccount.
func ListSessions(ctx *tango.Context, store *db.Store, cookieName string) ([]auth.SessionInfo, bool, error) {
	account, token, ok, err := sessionOwner(ctx, store, cookieName)
	if err != nil || !ok {
		return nil, false, err
	}
	infos, err := auth.ListSessions(ctx.Context(), store, sessionMeta(), account.ID, token)
	if err != nil {
		return nil, false, err
	}
	return infos, true, nil
}

// RevokeSession ends one of the requesting Account's sessions, named by a
// Key from ListSessions or its string form from a form field. It returns
// ErrNotLoggedIn without a valid session and auth.ErrSessionNotFound for a
// key that is not one of this Account's sessions. Revoking the current
// session is allowed; the caller then clears the cookie, as Logout does.
func RevokeSession(ctx *tango.Context, store *db.Store, cookieName string, key any) error {
	account, _, ok, err := sessionOwner(ctx, store, cookieName)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotLoggedIn
	}
	return auth.RevokeSession(ctx.Context(), store, sessionMeta(), account.ID, key)
}

// RevokeOtherSessions ends every session of the requesting Account except
// the one making the request, the "sign out other devices" action, and
// returns how many it ended.
func RevokeOtherSessions(ctx *tango.Context, store *db.Store, cookieName string) (int, error) {
	account, token, ok, err := sessionOwner(ctx, store, cookieName)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrNotLoggedIn
	}
	return auth.RevokeOtherSessions(ctx.Context(), store, sessionMeta(), account.ID, token)
}

// sessionOwner resolves the requesting Account and its session token.
func sessionOwner(ctx *tango.Context, store *db.Store, cookieName string) (Account, string, bool, error) {
	var token string
	if cookie, err := ctx.Request().Cookie(cookieName); err == nil {
		token = cookie.Value
	}
	account, ok, err := accountFromToken(ctx.Context(), store, token)
	if err != nil || !ok {
		return Account{}, "", false, err
	}
	return account, token, true, nil
}
