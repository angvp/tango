package auth_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/angvp/tango/auth"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/migrationtest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

func seedSessions(t *testing.T, store *db.Store, meta model.ModelMeta, userID int64, count int) []string {
	t.Helper()
	tokens := make([]string, 0, count)
	for i := 0; i < count; i++ {
		token, _, err := auth.CreateSession(context.Background(), store, meta, userID, time.Hour)
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		tokens = append(tokens, token)
	}
	return tokens
}

func TestListSessionsMarksTheCurrentOneAndNeverExposesATokenOrOtherUsers(t *testing.T) {
	store, _, userMeta, sessionMeta, userID := buildAuthTestStore(t)
	other := authTestUser{Email: "bob@example.test", PasswordHash: "hash"}
	if err := store.Create(context.Background(), userMeta, &other); err != nil {
		t.Fatalf("create other user: %v", err)
	}
	mine := seedSessions(t, store, sessionMeta, userID, 3)
	seedSessions(t, store, sessionMeta, other.ID, 2)

	infos, err := auth.ListSessions(context.Background(), store, sessionMeta, userID, mine[1])
	if err != nil {
		t.Fatalf("auth.ListSessions: %v", err)
	}
	if len(infos) != 3 {
		t.Fatalf("got %d sessions, want the user's 3", len(infos))
	}
	current := 0
	for i, info := range infos {
		if info.Current {
			current++
			if i != 1 {
				t.Errorf("current is entry %d, want 1 (created second)", i)
			}
		}
		if info.Key == nil || info.ExpiresAt.IsZero() {
			t.Errorf("entry %d lacks a key or an expiry: %+v", i, info)
		}
		for _, token := range mine {
			if fmt.Sprint(info.Key) == token || fmt.Sprintf("%+v", info) == token {
				t.Errorf("entry %d exposes a session token", i)
			}
		}
	}
	if current != 1 {
		t.Fatalf("%d entries are current, want 1", current)
	}
}

func TestListSessionsSkipsExpiredSessions(t *testing.T) {
	store, _, _, sessionMeta, userID := buildAuthTestStore(t)
	if _, _, err := auth.CreateSession(context.Background(), store, sessionMeta, userID, -time.Minute); err != nil {
		t.Fatalf("create expired: %v", err)
	}
	live := seedSessions(t, store, sessionMeta, userID, 1)
	infos, err := auth.ListSessions(context.Background(), store, sessionMeta, userID, live[0])
	if err != nil || len(infos) != 1 || !infos[0].Current {
		t.Fatalf("got %+v, %v; want only the live session", infos, err)
	}
}

func TestRevokeSessionRemovesOnlyTheUsersOwnSession(t *testing.T) {
	store, _, userMeta, sessionMeta, userID := buildAuthTestStore(t)
	other := authTestUser{Email: "bob@example.test", PasswordHash: "hash"}
	if err := store.Create(context.Background(), userMeta, &other); err != nil {
		t.Fatalf("create other user: %v", err)
	}
	mine := seedSessions(t, store, sessionMeta, userID, 2)
	theirs := seedSessions(t, store, sessionMeta, other.ID, 1)

	otherInfos, _ := auth.ListSessions(context.Background(), store, sessionMeta, other.ID, "")
	err := auth.RevokeSession(context.Background(), store, sessionMeta, userID, otherInfos[0].Key)
	if !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("revoking another user's session: got %v, want auth.ErrSessionNotFound", err)
	}
	if _, ok, _ := auth.SessionUser(context.Background(), store, sessionMeta, theirs[0]); !ok {
		t.Fatal("another user's session was removed")
	}

	infos, _ := auth.ListSessions(context.Background(), store, sessionMeta, userID, mine[0])
	if err := auth.RevokeSession(context.Background(), store, sessionMeta, userID, fmt.Sprint(infos[1].Key)); err != nil {
		t.Fatalf("revoke own session by a form-string key: %v", err)
	}
	if _, ok, _ := auth.SessionUser(context.Background(), store, sessionMeta, mine[1]); ok {
		t.Fatal("revoked session still works")
	}
	if _, ok, _ := auth.SessionUser(context.Background(), store, sessionMeta, mine[0]); !ok {
		t.Fatal("the other session of the same user was removed")
	}
	if err := auth.RevokeSession(context.Background(), store, sessionMeta, userID, "999999"); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("unknown key: got %v, want auth.ErrSessionNotFound", err)
	}
}

func TestRevokeOtherSessionsKeepsTheCurrentOne(t *testing.T) {
	store, _, userMeta, sessionMeta, userID := buildAuthTestStore(t)
	other := authTestUser{Email: "bob@example.test", PasswordHash: "hash"}
	if err := store.Create(context.Background(), userMeta, &other); err != nil {
		t.Fatalf("create other user: %v", err)
	}
	mine := seedSessions(t, store, sessionMeta, userID, 3)
	theirs := seedSessions(t, store, sessionMeta, other.ID, 1)

	removed, err := auth.RevokeOtherSessions(context.Background(), store, sessionMeta, userID, mine[2])
	if err != nil || removed != 2 {
		t.Fatalf("got %d, %v; want 2 removed", removed, err)
	}
	for i, token := range mine {
		_, ok, _ := auth.SessionUser(context.Background(), store, sessionMeta, token)
		if want := i == 2; ok != want {
			t.Errorf("session %d valid = %v, want %v", i, ok, want)
		}
	}
	if _, ok, _ := auth.SessionUser(context.Background(), store, sessionMeta, theirs[0]); !ok {
		t.Fatal("another user's session was removed")
	}
}

func TestSessionListingRejectsAnInvalidSessionModel(t *testing.T) {
	store, _, _, _, userID := buildAuthTestStore(t)
	bad := mustRegisterModel(t, authSessionMissingToken{})
	if _, err := auth.ListSessions(context.Background(), store, bad, userID, ""); !errors.Is(err, auth.ErrInvalidSessionModel) {
		t.Fatalf("auth.ListSessions: got %v, want auth.ErrInvalidSessionModel", err)
	}
	if err := auth.RevokeSession(context.Background(), store, bad, userID, 1); !errors.Is(err, auth.ErrInvalidSessionModel) {
		t.Fatalf("auth.RevokeSession: got %v, want auth.ErrInvalidSessionModel", err)
	}
	if _, err := auth.RevokeOtherSessions(context.Background(), store, bad, userID, ""); !errors.Is(err, auth.ErrInvalidSessionModel) {
		t.Fatalf("auth.RevokeOtherSessions: got %v, want auth.ErrInvalidSessionModel", err)
	}
}

type authDatedSession struct {
	ID        int64  `tango:"pk"`
	Token     string `tango:"unique"`
	UserID    int64  `tango:"fk=authTestUser,index"`
	ExpiresAt time.Time
	CreatedAt time.Time `tango:"created"`
}

func TestListSessionsReportsCreatedAtWhenTheModelHasIt(t *testing.T) {
	models := model.NewRegistry()
	for _, m := range []any{authTestUser{}, authDatedSession{}} {
		if err := models.Register(m); err != nil {
			t.Fatalf("register %T: %v", m, err)
		}
	}
	userMeta, _ := models.Get("authTestUser")
	meta, _ := models.Get("authDatedSession")
	sqlDB, dialect := testdb.Open(t)
	migrationtest.Apply(t, sqlDB, dialect, models.All())
	store := db.NewStore(sqlDB, dialect)
	user := authTestUser{Email: "ada@example.test", PasswordHash: "hash"}
	if err := store.Create(context.Background(), userMeta, &user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, _, err := auth.CreateSession(context.Background(), store, meta, user.ID, time.Hour); err != nil {
		t.Fatalf("create session: %v", err)
	}
	infos, err := auth.ListSessions(context.Background(), store, meta, user.ID, "")
	if err != nil || len(infos) != 1 {
		t.Fatalf("got %+v, %v", infos, err)
	}
	if infos[0].CreatedAt.IsZero() || time.Since(infos[0].CreatedAt) > time.Minute {
		t.Fatalf("CreatedAt = %v, want about now", infos[0].CreatedAt)
	}
}
