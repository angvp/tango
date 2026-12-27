package migration_test

import (
	"context"
	"database/sql"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/migration"
	"github.com/angvp/tango/testdb"
)

type dataFunc = func(context.Context, *sql.Tx, db.Dialect) error

// cartMigrations creates a table with duplicate lines, merges them with merge,
// and then adds the unique key they would have broken.
func cartMigrations(merge, split dataFunc) []migration.Migration {
	data := migration.Migration{App: "cart", Name: "0002_merge_lines", Up: []migration.Step{migration.RunData{Run: merge}}}
	if split != nil {
		data.Reversible, data.Down = true, []migration.Step{migration.RunData{Run: split}}
	}
	key := migration.CreateCompositeIndex{Table: "cart_line", Columns: []string{"cart_id", "book_id"}, Unique: true}
	return []migration.Migration{
		{App: "cart", Name: "0001_auto", Reversible: true,
			Up: []migration.Step{migration.CreateTable{Table: "cart_line", Columns: []migration.Column{
				{Name: "id", Type: "integer", PrimaryKey: true}, {Name: "cart_id", Type: "integer"}, {Name: "book_id", Type: "integer"}, {Name: "quantity", Type: "integer"},
			}}},
			Down: []migration.Step{migration.DropTable{Table: "cart_line"}}},
		data,
		{App: "cart", Name: "0003_auto", Reversible: true, Up: []migration.Step{key},
			Down: []migration.Step{migration.DropCompositeIndex{Table: "cart_line", Columns: key.Columns, Unique: true}}},
	}
}

func mergeLines(ctx context.Context, tx *sql.Tx, _ db.Dialect) error {
	for _, statement := range []string{
		"UPDATE cart_line SET quantity = 3 WHERE id = 1",
		"DELETE FROM cart_line WHERE id = 2",
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func splitLines(ctx context.Context, tx *sql.Tx, _ db.Dialect) error {
	_, err := tx.ExecContext(ctx, "UPDATE cart_line SET quantity = 1 WHERE id = 1")
	return err
}

// withDuplicates is a database at 0001 with two lines for one book.
func withDuplicates(t *testing.T) (*sql.DB, db.Dialect) {
	t.Helper()
	sqlDB, dialect := testdb.Open(t)
	if err := migration.ApplyPending(context.Background(), sqlDB, dialect, cartMigrations(mergeLines, nil)[:1]); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec("INSERT INTO cart_line (cart_id, book_id, quantity) VALUES (1, 7, 1), (1, 7, 2)"); err != nil {
		t.Fatal(err)
	}
	return sqlDB, dialect
}

// state is the sum of quantities, the number of lines and whether 0002 is recorded.
func state(t *testing.T, sqlDB *sql.DB) (sum, lines int, recorded bool) {
	t.Helper()
	if err := sqlDB.QueryRow("SELECT SUM(quantity), COUNT(*) FROM cart_line").Scan(&sum, &lines); err != nil {
		t.Fatal(err)
	}
	applied, err := migration.AppliedMigrations(context.Background(), sqlDB)
	if err != nil {
		t.Fatal(err)
	}
	return sum, lines, applied[migration.MigrationKey{App: "cart", Name: "0002_merge_lines"}]
}

func TestADataStepRunsOnceBeforeTheKeyThatNeedsIt(t *testing.T) {
	sqlDB, dialect := withDuplicates(t)
	ran := 0
	migrations := cartMigrations(func(ctx context.Context, tx *sql.Tx, got db.Dialect) error {
		ran++
		if got != dialect {
			t.Errorf("dialect = %v, want %v", got, dialect)
		}
		return mergeLines(ctx, tx, got)
	}, nil)
	for range 2 {
		if err := migration.ApplyPending(context.Background(), sqlDB, dialect, migrations); err != nil {
			t.Fatal(err)
		}
	}
	if sum, lines, recorded := state(t, sqlDB); ran != 1 || sum != 3 || lines != 1 || !recorded {
		t.Fatalf("ran %d times: sum=%d lines=%d recorded=%v", ran, sum, lines, recorded)
	}
}

func TestAFailedDataStepLeavesNothingAndCanRunAgain(t *testing.T) {
	broken := errors.New("bad row")
	for name, fail := range map[string]func() error{
		"error": func() error { return broken },
		"panic": func() error { panic(broken) },
	} {
		t.Run(name, func(t *testing.T) {
			sqlDB, dialect := withDuplicates(t)
			err := migration.ApplyPending(context.Background(), sqlDB, dialect, cartMigrations(func(ctx context.Context, tx *sql.Tx, d db.Dialect) error {
				if err := mergeLines(ctx, tx, d); err != nil {
					t.Fatal(err)
				}
				return fail()
			}, nil))
			if err == nil || !strings.Contains(err.Error(), "0002_merge_lines") || !strings.Contains(err.Error(), "bad row") || !strings.Contains(err.Error(), "was rolled back") {
				t.Fatalf("err = %v", err)
			}
			if sum, lines, recorded := state(t, sqlDB); sum != 3 || lines != 2 || recorded {
				t.Fatalf("after the failure: sum=%d lines=%d recorded=%v", sum, lines, recorded)
			}
			if err := migration.ApplyPending(context.Background(), sqlDB, dialect, cartMigrations(mergeLines, nil)); err != nil {
				t.Fatalf("second run: %v", err)
			}
			if _, lines, recorded := state(t, sqlDB); lines != 1 || !recorded {
				t.Fatalf("after the second run: lines=%d recorded=%v", lines, recorded)
			}
		})
	}
}

func TestADataStepThatCommitsIsReported(t *testing.T) {
	sqlDB, dialect := withDuplicates(t)
	err := migration.ApplyPending(context.Background(), sqlDB, dialect, cartMigrations(func(_ context.Context, tx *sql.Tx, _ db.Dialect) error {
		return tx.Commit()
	}, nil))
	if err == nil || !strings.Contains(err.Error(), "ended the transaction") || strings.Contains(err.Error(), "was rolled back") {
		t.Fatalf("err = %v", err)
	}
}

func TestRollingBackADataStep(t *testing.T) {
	ctx := context.Background()
	t.Run("runs Down", func(t *testing.T) {
		sqlDB, dialect := withDuplicates(t)
		migrations := cartMigrations(mergeLines, splitLines)[:2]
		if err := migration.ApplyPending(ctx, sqlDB, dialect, migrations); err != nil {
			t.Fatal(err)
		}
		if err := migration.RollbackLast(ctx, sqlDB, dialect, migrations); err != nil {
			t.Fatal(err)
		}
		if sum, _, recorded := state(t, sqlDB); sum != 1 || recorded {
			t.Fatalf("sum=%d recorded=%v", sum, recorded)
		}
	})
	t.Run("a failed Down keeps the record", func(t *testing.T) {
		sqlDB, dialect := withDuplicates(t)
		migrations := cartMigrations(mergeLines, func(ctx context.Context, tx *sql.Tx, d db.Dialect) error {
			_ = splitLines(ctx, tx, d)
			return errors.New("no")
		})[:2]
		if err := migration.ApplyPending(ctx, sqlDB, dialect, migrations); err != nil {
			t.Fatal(err)
		}
		if err := migration.RollbackLast(ctx, sqlDB, dialect, migrations); err == nil {
			t.Fatal("no error")
		}
		if sum, _, recorded := state(t, sqlDB); sum != 3 || !recorded {
			t.Fatalf("sum=%d recorded=%v", sum, recorded)
		}
	})
	t.Run("without Down it is refused", func(t *testing.T) {
		sqlDB, dialect := withDuplicates(t)
		migrations := cartMigrations(mergeLines, nil)[:2]
		if err := migration.ApplyPending(ctx, sqlDB, dialect, migrations); err != nil {
			t.Fatal(err)
		}
		if err := migration.RollbackLast(ctx, sqlDB, dialect, migrations); !errors.Is(err, migration.ErrIrreversibleMigration) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("nothing to undo", func(t *testing.T) {
		sqlDB, dialect := withDuplicates(t)
		migrations := cartMigrations(mergeLines, nil)[:2]
		migrations[1].Reversible = true
		if err := migration.ApplyPending(ctx, sqlDB, dialect, migrations); err != nil {
			t.Fatal(err)
		}
		if err := migration.RollbackLast(ctx, sqlDB, dialect, migrations); err != nil {
			t.Fatal(err)
		}
		if _, lines, recorded := state(t, sqlDB); lines != 1 || recorded {
			t.Fatalf("lines=%d recorded=%v", lines, recorded)
		}
	})
}

func TestWrongDataMigrationsAreRefusedBeforeAnythingRuns(t *testing.T) {
	data := migration.RunData{Run: mergeLines}
	drop := migration.DropTable{Table: "cart_line"}
	for name, change := range map[string]func(*migration.Migration){
		"mixed Up":                         func(m *migration.Migration) { m.Up = []migration.Step{data, drop} },
		"two in Up":                        func(m *migration.Migration) { m.Up = []migration.Step{data, data} },
		"schema change in Down":            func(m *migration.Migration) { m.Down = []migration.Step{drop} },
		"only in Down":                     func(m *migration.Migration) { m.Up, m.Down = []migration.Step{drop}, []migration.Step{data} },
		"a pointer beside a schema change": func(m *migration.Migration) { m.Up = []migration.Step{drop, &data} },
		"a pointer in Down":                func(m *migration.Migration) { m.Down = []migration.Step{&data} },
		"a nil step":                       func(m *migration.Migration) { m.Up = []migration.Step{nil} },
		"no function":                      func(m *migration.Migration) { m.Up = []migration.Step{migration.RunData{}} },
		"no function in Down":              func(m *migration.Migration) { m.Down = []migration.Step{migration.RunData{}} },
	} {
		t.Run(name, func(t *testing.T) {
			sqlDB, dialect := testdb.Open(t)
			migrations := cartMigrations(mergeLines, nil)
			change(&migrations[1])
			if err := migration.ApplyPending(context.Background(), sqlDB, dialect, migrations); err == nil || !strings.Contains(err.Error(), "0002_merge_lines") {
				t.Fatalf("err = %v", err)
			}
			if _, err := migration.AppliedMigrations(context.Background(), sqlDB); !migration.IsMissingTrackingTable(err) {
				t.Fatalf("something ran: %v", err)
			}
		})
	}
}

func TestReplaySeesNoSchemaChangeInADataStep(t *testing.T) {
	migrations := cartMigrations(mergeLines, nil)
	with, err := migration.Replay(migrations)
	if err != nil {
		t.Fatal(err)
	}
	without, err := migration.Replay([]migration.Migration{migrations[0], migrations[2]})
	if err != nil {
		t.Fatal(err)
	}
	if len(with.Tables["cart_line"].Columns) != len(without.Tables["cart_line"].Columns) {
		t.Fatal("the data step changed the schema state")
	}
}

// A step that saved its changes must not be reported as undone.
func TestTheErrorDoesNotHideSavedChanges(t *testing.T) {
	sqlDB, dialect := withDuplicates(t)
	ctx, cancel := context.WithCancel(context.Background())
	err := migration.ApplyPending(ctx, sqlDB, dialect, cartMigrations(func(ctx context.Context, tx *sql.Tx, d db.Dialect) error {
		defer cancel()
		if err := mergeLines(ctx, tx, d); err != nil {
			return err
		}
		return tx.Commit()
	}, nil))
	if err == nil || !strings.Contains(err.Error(), "unless the data step had already committed it") {
		t.Fatalf("err = %v", err)
	}
}

func TestACancelledDataStepChangesNothing(t *testing.T) {
	sqlDB, dialect := withDuplicates(t)
	ctx, cancel := context.WithCancel(context.Background())
	err := migration.ApplyPending(ctx, sqlDB, dialect, cartMigrations(func(ctx context.Context, tx *sql.Tx, d db.Dialect) error {
		defer cancel()
		return mergeLines(ctx, tx, d)
	}, nil))
	if err == nil {
		t.Fatal("no error")
	}
	if sum, lines, recorded := state(t, sqlDB); sum != 3 || lines != 2 || recorded {
		t.Fatalf("sum=%d lines=%d recorded=%v", sum, lines, recorded)
	}
}

// Another process may roll the migration back between our look at the record
// and our transaction; the function removes the record itself to stand in.
func TestADownStepIsUndoneWhenTheRecordIsGone(t *testing.T) {
	ctx := context.Background()
	sqlDB, dialect := withDuplicates(t)
	migrations := cartMigrations(mergeLines, func(ctx context.Context, tx *sql.Tx, d db.Dialect) error {
		if err := splitLines(ctx, tx, d); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM tango_migrations WHERE name = '0002_merge_lines'")
		return err
	})[:2]
	if err := migration.ApplyPending(ctx, sqlDB, dialect, migrations); err != nil {
		t.Fatal(err)
	}
	if err := migration.RollbackLast(ctx, sqlDB, dialect, migrations); err == nil || !strings.Contains(err.Error(), "already rolled it back") {
		t.Fatalf("err = %v", err)
	}
	if sum, _, _ := state(t, sqlDB); sum != 3 {
		t.Fatalf("Down was saved: sum=%d", sum)
	}
}

func TestADataStepThatEndsItsGoroutineFreesTheConnection(t *testing.T) {
	sqlDB, dialect := withDuplicates(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = migration.ApplyPending(context.Background(), sqlDB, dialect, cartMigrations(func(context.Context, *sql.Tx, db.Dialect) error {
			runtime.Goexit()
			return nil
		}, nil))
	}()
	<-done
	if open := sqlDB.Stats().InUse; open != 0 {
		t.Fatalf("%d connections still in use", open)
	}
}
