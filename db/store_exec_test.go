package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/storeexec"
	"github.com/angvp/tango/model"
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

type lockedRow struct {
	ID int64 `tango:"pk"`
	N  int64
}

func TestLockRowHoldsTheRowUntilTheTransactionEnds(t *testing.T) {
	registry := model.NewRegistry()
	if err := registry.Register(lockedRow{}); err != nil {
		t.Fatal(err)
	}
	meta, _ := registry.Get("lockedRow")
	sqlDB, dialect := testdb.Open(t)
	if _, err := sqlDB.Exec(`CREATE TABLE locked_row (id bigint PRIMARY KEY, n bigint)`); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(`INSERT INTO locked_row (id, n) VALUES (1, 0)`); err != nil {
		t.Fatal(err)
	}
	store, ctx := db.NewStore(sqlDB, dialect), context.Background()

	// Each transaction adds one to what it read, so an unlocked read loses some.
	const workers = 8
	errs := make(chan error, workers)
	for range workers {
		go func() {
			errs <- store.InTx(ctx, func(tx *db.Store) error {
				if err := storeexec.LockRow(ctx, tx, meta, int64(1)); err != nil {
					return err
				}
				var row lockedRow
				if err := tx.Get(ctx, meta, int64(1), &row); err != nil {
					return err
				}
				time.Sleep(5 * time.Millisecond)
				row.N++
				return tx.Update(ctx, meta, &row)
			})
		}()
	}
	for range workers {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	var row lockedRow
	if err := store.Get(ctx, meta, int64(1), &row); err != nil || row.N != workers {
		t.Errorf("n = %d, %v; want %d", row.N, err, workers)
	}
}

func TestLockRowRefusesBadInputAndAllowsAMissingRow(t *testing.T) {
	store, ctx := execStore(t), context.Background()
	if err := storeexec.LockRow(ctx, "x", model.ModelMeta{}, 1); err == nil {
		t.Error("not a store: want an error")
	}
	if err := storeexec.LockRow(ctx, store, model.ModelMeta{Name: "exec_row"}, 1); err == nil {
		t.Error("no primary key: want an error")
	}
	keyed := model.ModelMeta{Name: "exec_row", Fields: []model.FieldMeta{{Name: "A", PrimaryKey: true}}}
	if err := storeexec.LockRow(ctx, store, keyed, 1); err != nil {
		t.Errorf("missing row: %v", err)
	}
	keyed.Name = "no_such_table"
	if err := storeexec.LockRow(ctx, store, keyed, 1); err == nil {
		t.Error("missing table: want an error")
	}
}
