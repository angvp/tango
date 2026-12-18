package accounts

import (
	"context"
	"log/slog"
	"sync"

	"github.com/angvp/tango/auth"
	"github.com/angvp/tango/db"
)

// The functions below are the account flows without any presentation: they
// take plain values and return typed results, and the HTML views (and any
// other adapter) own the request parsing, CSRF, rate limiting and rendering.
// Password rules, email normalization, the single-use token rules, the
// changed-email check and the Active check live here once.

// registrationOutcome is what registerAccount decided.
type registrationOutcome struct {
	Account Account
	// Problem is a user-facing reason the input cannot be used; the account
	// was not created.
	Problem message
	// Duplicate reports that the email is already registered.
	Duplicate bool
}

// created reports whether registerAccount created Account.
func (o registrationOutcome) created() bool { return !o.Problem.set() && !o.Duplicate }

// registerAccount validates an already-normalized email and a password and,
// when both are usable, creates an active Account. Mail, sessions and grants
// are the caller's business, after this returns.
func registerAccount(ctx context.Context, store *db.Store, cost int, email, password string) (registrationOutcome, error) {
	if email == "" || password == "" {
		return registrationOutcome{Problem: message{key: "accounts.error.required", fallback: "Email and password are required."}}, nil
	}
	if problem := passwordProblem(password); problem.set() {
		return registrationOutcome{Problem: problem}, nil
	}
	account, created, err := createAccount(ctx, store, cost, email, password)
	if err != nil {
		return registrationOutcome{}, err
	}
	if !created {
		return registrationOutcome{Duplicate: true}, nil
	}
	return registrationOutcome{Account: account}, nil
}

// authenticate returns the active Account for an already-normalized email
// whose password matches. Every failure (unknown email, inactive account,
// wrong password) is the same ok=false, so a caller cannot tell them apart.
func authenticate(ctx context.Context, store *db.Store, cost int, email, password string) (Account, bool, error) {
	account, exists, err := findAccountByEmail(ctx, store, email)
	if err != nil {
		return Account{}, false, err
	}
	if !exists {
		rejectUnknown(password, cost)
		return Account{}, false, nil
	}
	if !checkPassword(account, password) {
		return Account{}, false, nil
	}
	return account, true, nil
}

// checkPassword reports whether account is active and password is its own.
// The password is compared even for an inactive account, so how long a
// refusal takes says nothing about why.
func checkPassword(account Account, password string) bool {
	matches := auth.VerifyPassword(account.PasswordHash, password)
	return account.Active && matches
}

// unknownHashes holds one throwaway hash per cost, so rejectUnknown spends
// the time a real verification at that cost takes.
var unknownHashes sync.Map // int -> string

// rejectUnknown spends the time of a password comparison for a login that
// names no account, so an unknown identifier takes as long as a wrong
// password. cost is the configured cost: a host that raised it would
// otherwise answer an unknown email faster than a wrong password, and the
// difference would tell which emails have accounts.
func rejectUnknown(password string, cost int) {
	hash, ok := unknownHashes.Load(cost)
	if !ok {
		made, err := auth.HashPasswordCost("no such account", cost)
		if err != nil {
			return
		}
		hash, _ = unknownHashes.LoadOrStore(cost, made)
	}
	auth.VerifyPassword(hash.(string), password)
}

// rehashPassword stores a new hash at cost for an account whose verified
// password was hashed with a lower one. It never fails a login: an error is
// logged and the stronger hash waits for the next login. Inside a
// transaction it first checks the stored hash is still the one that was
// verified, so a password changed during the login is not overwritten.
func rehashPassword(ctx context.Context, logger *slog.Logger, store *db.Store, cost int, account Account, password string) {
	if !auth.PasswordNeedsRehash(account.PasswordHash, cost) {
		return
	}
	err := store.InTx(ctx, func(tx *db.Store) error {
		var current Account
		if err := tx.Get(ctx, accountMeta(), account.ID, &current); err != nil {
			return err
		}
		if current.PasswordHash != account.PasswordHash {
			return nil
		}
		hash, err := auth.HashPasswordCost(password, cost)
		if err != nil {
			return err
		}
		current.PasswordHash = hash
		return tx.Update(ctx, accountMeta(), &current)
	})
	if err != nil {
		logger.LogAttrs(ctx, slog.LevelError, "accounts: password rehash failed", slog.Any("error", err))
	}
}

// requestPasswordReset queues a reset email for an already-normalized
// address. It never looks the account up on the request: the outbox does,
// so every address takes the same path.
func (m *mailer) requestPasswordReset(ctx context.Context, email string, link linker) {
	m.queue(ctx, email, outboxJob{
		purpose: PurposePasswordReset,
		request: mailRequest{Purpose: PurposePasswordReset, Email: email, Flow: link.flow},
		prepare: func(jobCtx context.Context) (delivery, bool, error) { return m.prepareReset(jobCtx, email, link) },
	})
}

// resetOutcome is what completePasswordReset decided.
type resetOutcome struct {
	// Problem is a user-facing reason the new password cannot be used; the
	// token was not consumed.
	Problem message
	// Invalid reports that another request already used the token.
	Invalid bool
}

// completePasswordReset sets a new password for account, consuming its reset
// token row, when password follows the registration rules.
func (m *mailer) completePasswordReset(ctx context.Context, row AccountToken, account Account, password string) (resetOutcome, error) {
	if problem := passwordProblem(password); problem.set() {
		return resetOutcome{Problem: problem}, nil
	}
	won, err := m.useToken(ctx, row)
	if err != nil || !won {
		return resetOutcome{Invalid: !won && err == nil}, err
	}
	return resetOutcome{}, m.setPassword(ctx, account, password)
}

// completeVerification consumes row and marks account's email verified. It
// reports false when another request already used the token.
func (m *mailer) completeVerification(ctx context.Context, row AccountToken, account Account) (bool, error) {
	won, err := m.useToken(ctx, row)
	if err != nil || !won {
		return false, err
	}
	if account.EmailVerifiedAt.IsZero() {
		account.EmailVerifiedAt = m.cfg.now().UTC()
		if err := m.store.Update(ctx, accountMeta(), &account); err != nil {
			return false, err
		}
	}
	return true, nil
}
