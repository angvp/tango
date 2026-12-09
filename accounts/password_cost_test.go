package accounts_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

func accountModel(t *testing.T) model.ModelMeta {
	t.Helper()
	for _, meta := range accountsModels(t) {
		if meta.Name == "Account" {
			return meta
		}
	}
	t.Fatal("no Account model")
	return model.ModelMeta{}
}

func storedAccount(t *testing.T, store *db.Store, email string) accounts.Account {
	t.Helper()
	var rows []accounts.Account
	query := db.Query{Where: []db.Condition{{Field: "Email", Op: db.OpEq, Value: email}}}
	if err := store.List(context.Background(), accountModel(t), query, &rows); err != nil || len(rows) != 1 {
		t.Fatalf("load %s: %d rows, %v", email, len(rows), err)
	}
	return rows[0]
}

func hashCost(t *testing.T, hash string) int {
	t.Helper()
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil {
		t.Fatalf("not a bcrypt hash: %v", err)
	}
	return cost
}

// setHashCost rewrites the account's stored hash at a given cost, as an
// older deployment that hashed with a lower one would have left it.
func setHashCost(t *testing.T, store *db.Store, email, password string, cost int) string {
	t.Helper()
	account := storedAccount(t, store, email)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		t.Fatal(err)
	}
	account.PasswordHash = string(hash)
	if err := store.Update(context.Background(), accountModel(t), &account); err != nil {
		t.Fatalf("update hash: %v", err)
	}
	return account.PasswordHash
}

func TestRegistrationHashesWithTheConfiguredCost(t *testing.T) {
	handler, store := buildRegisterTestHandler(t, accounts.WithPasswordCost(bcrypt.MinCost+1))
	registerAccount(t, handler, "tara@example.com", "correct-password")
	if got := hashCost(t, storedAccount(t, store, "tara@example.com").PasswordHash); got != bcrypt.MinCost+1 {
		t.Fatalf("hash cost = %d, want %d", got, bcrypt.MinCost+1)
	}
}

func TestRegistrationKeepsTheDefaultCostWithoutTheOption(t *testing.T) {
	handler, store := buildRegisterTestHandler(t)
	registerAccount(t, handler, "tara@example.com", "correct-password")
	if got := hashCost(t, storedAccount(t, store, "tara@example.com").PasswordHash); got != bcrypt.DefaultCost {
		t.Fatalf("hash cost = %d, want the default %d", got, bcrypt.DefaultCost)
	}
}

func TestLoginRewritesAHashBelowTheConfiguredCost(t *testing.T) {
	handler, store := buildRegisterTestHandler(t, accounts.WithPasswordCost(bcrypt.MinCost+1))
	registerAccount(t, handler, "tara@example.com", "correct-password")
	old := setHashCost(t, store, "tara@example.com", "correct-password", bcrypt.MinCost)

	response := postLogin(t, handler, url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}})
	if response.Code != http.StatusFound {
		t.Fatalf("login = %d, want a redirect", response.Code)
	}
	got := storedAccount(t, store, "tara@example.com").PasswordHash
	if got == old || hashCost(t, got) != bcrypt.MinCost+1 {
		t.Fatalf("hash was not rewritten at cost %d (cost now %d)", bcrypt.MinCost+1, hashCost(t, got))
	}
	again := postLogin(t, handler, url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}})
	if again.Code != http.StatusFound {
		t.Fatal("the rewritten hash no longer verifies the password")
	}
}

func TestLoginLeavesAHashAtOrAboveTheConfiguredCostAlone(t *testing.T) {
	handler, store := buildRegisterTestHandler(t, accounts.WithPasswordCost(bcrypt.MinCost))
	registerAccount(t, handler, "tara@example.com", "correct-password")
	high := setHashCost(t, store, "tara@example.com", "correct-password", bcrypt.MinCost+2)

	postLogin(t, handler, url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}})
	if got := storedAccount(t, store, "tara@example.com").PasswordHash; got != high {
		t.Fatal("a hash above the configured cost was rewritten")
	}
}

func TestAFailedLoginNeverRewritesTheHash(t *testing.T) {
	handler, store := buildRegisterTestHandler(t, accounts.WithPasswordCost(bcrypt.MinCost+1))
	registerAccount(t, handler, "tara@example.com", "correct-password")
	old := setHashCost(t, store, "tara@example.com", "correct-password", bcrypt.MinCost)

	response := postLogin(t, handler, url.Values{"email": {"tara@example.com"}, "password": {"wrong-password"}})
	if response.Code == http.StatusFound {
		t.Fatal("a wrong password logged in")
	}
	if got := storedAccount(t, store, "tara@example.com").PasswordHash; got != old {
		t.Fatal("a failed login rewrote the hash")
	}
}

func TestAPasswordCostOutsideBcryptsRangeFailsRegistration(t *testing.T) {
	for _, cost := range []int{0, bcrypt.MinCost - 1, bcrypt.MaxCost + 1} {
		_, store := migratedAccountsDB(t)
		registry := tango.NewRegistry()
		if err := registry.Register(accounts.New(store, accounts.WithPasswordCost(cost))); err != nil {
			t.Fatalf("register: %v", err)
		}
		err := registry.RunRegistration()
		if err == nil || !strings.Contains(err.Error(), "cost") {
			t.Errorf("cost %d: got %v, want a cost error", cost, err)
		}
	}
}

func TestAFailedRehashIsLoggedAndNeverPanicsOrBlocks(t *testing.T) {
	sqlDB, store := migratedAccountsDB(t)
	account := accounts.Account{Email: "tara@example.com", Active: true}
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)
	account.PasswordHash = string(hash)
	if err := store.Create(context.Background(), accountModel(t), &account); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	accounts.RehashPassword(context.Background(), logger, store, bcrypt.MinCost+1, account, "correct-password")

	if !strings.Contains(logs.String(), "password rehash failed") {
		t.Fatalf("the failure was not logged: %q", logs.String())
	}
	if strings.Contains(logs.String(), "correct-password") || strings.Contains(logs.String(), string(hash)) {
		t.Fatal("the log carries the password or a hash")
	}
}

func TestARehashNeverOverwritesAPasswordChangedDuringTheLogin(t *testing.T) {
	_, store := migratedAccountsDB(t)
	old, _ := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	account := accounts.Account{Email: "tara@example.com", Active: true, PasswordHash: string(old)}
	if err := store.Create(context.Background(), accountModel(t), &account); err != nil {
		t.Fatalf("create: %v", err)
	}
	verified := account // what the login read and verified

	changed, _ := bcrypt.GenerateFromPassword([]byte("new-password"), bcrypt.MinCost)
	account.PasswordHash = string(changed)
	if err := store.Update(context.Background(), accountModel(t), &account); err != nil {
		t.Fatalf("update: %v", err)
	}

	accounts.RehashPassword(context.Background(), slog.New(slog.NewTextHandler(&strings.Builder{}, nil)), store, bcrypt.MinCost+1, verified, "old-password")

	if got := storedAccount(t, store, "tara@example.com").PasswordHash; got != string(changed) {
		t.Fatal("the rehash overwrote a password changed during the login")
	}
}

func TestUnknownEmailsTakeTheConfiguredCostToo(t *testing.T) {
	// A host that raised the cost must not answer an unknown email faster
	// than a wrong password. Not a timing test: it checks the unknown path
	// is handled (no error, same refusal) at a non-default cost.
	handler, _ := buildRegisterTestHandler(t, accounts.WithPasswordCost(bcrypt.MinCost+1))
	response := postLogin(t, handler, url.Values{"email": {"nobody@example.com"}, "password": {"whatever-password"}})
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unknown email = %d, want 401", response.Code)
	}
}
