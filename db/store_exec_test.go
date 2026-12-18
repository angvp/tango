package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/storeexec"
	"github.com/angvp/tango/testdb"
)

func execStore(t *testing.T) *db.Store {
	t.Helper()
	sqlDB, dialect := testdb.Open(t)
	if _, err := sqlDB.Exec(`CREATE TABLE exec_row (a integer, b integer)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	return db.NewStore(sqlDB, dialect)
}

func countRows(t *testing.T, store *db.Store, where string) int {
	t.Helper()
	var got struct{ N int }
	if err := store.QueryRow(context.Background(), &got, "SELECT COUNT(*) AS n FROM exec_row "+where); err != nil {
		t.Fatalf("count: %v", err)
	}
	return got.N
}

func TestStoreExecBindsPlaceholdersByNumberAndCountsRows(t *testing.T) {
	store := execStore(t)
	// $2 comes first and repeats, so binding by position would be wrong.
	changed, err := storeexec.Exec(context.Background(), store,
		`INSERT INTO exec_row (a, b) VALUES ($2, $1), ($2, $2)`, 1, 2)
	if err != nil || changed != 2 {
		t.Fatalf("Exec = %d, %v; want 2 rows", changed, err)
	}
	if countRows(t, store, "WHERE a = 2 AND b = 1") != 1 || countRows(t, store, "WHERE a = 2 AND b = 2") != 1 {
		t.Fatal("placeholders were not bound by number")
	}
}

func TestStoreExecFollowsTheStoresTransaction(t *testing.T) {
	store := execStore(t)
	boom := errors.New("boom")
	err := store.InTx(context.Background(), func(tx *db.Store) error {
		if _, err := storeexec.Exec(context.Background(), tx, `INSERT INTO exec_row (a, b) VALUES ($1, $2)`, 1, 2); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) || countRows(t, store, "") != 0 {
		t.Fatalf("InTx = %v, rows = %d; want boom and none", err, countRows(t, store, ""))
	}
}

func TestStoreExecRefusesBadInput(t *testing.T) {
	store := execStore(t)
	ctx := context.Background()
	for name, target := range map[string]any{"not a store": "x", "nil store": (*db.Store)(nil)} {
		if _, err := storeexec.Exec(ctx, target, `DELETE FROM exec_row`); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := storeexec.Exec(ctx, store, `DELETE FROM exec_row WHERE a = $2`, 1); err == nil {
		t.Error("placeholder without an argument: want an error")
	}
}
