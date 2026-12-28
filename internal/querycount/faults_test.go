package querycount_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/angvp/tango/internal/querycount"
	"github.com/angvp/tango/testdb"
)

var errInjected = errors.New("injected")

func kinds(c *querycount.Counter) []querycount.Kind {
	var out []querycount.Kind
	for _, event := range c.Events() {
		out = append(out, event.Kind)
	}
	return out
}

func TestEventsKeepTheOrderAndTheTransactionOptions(t *testing.T) {
	ctx := context.Background()
	counter := querycount.Attach(t)
	sqlDB, _ := testdb.Open(t)
	counter.Reset()

	tx, err := sqlDB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT 1").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got, want := kinds(counter), []querycount.Kind{querycount.KindBegin, querycount.KindStatement, querycount.KindRollback}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if begin := counter.Events()[0]; begin.Isolation != sql.LevelSerializable || !begin.ReadOnly {
		t.Fatalf("begin = %+v, want serializable and read-only", begin)
	}
}

func TestAFailedStatementNeverReachesTheDatabase(t *testing.T) {
	ctx := context.Background()
	counter := querycount.Attach(t)
	sqlDB, _ := testdb.Open(t)
	counter.Reset()
	counter.FailMatching("SELECT 7", errInjected)
	counter.FailNthMatching("SELECT 8", 2, errInjected)

	run := func(query string) error { _, err := sqlDB.ExecContext(ctx, query); return err }
	for i, step := range []struct {
		query string
		want  error
	}{
		{"SELECT 7", errInjected}, {"SELECT 7", errInjected}, // every time
		{"SELECT 8", nil}, {"SELECT 8", errInjected}, {"SELECT 8", nil}, // only the second
		{"SELECT 9", nil},
	} {
		if err := run(step.query); !errors.Is(err, step.want) {
			t.Errorf("statement %d, %s: %v, want %v", i, step.query, err, step.want)
		}
	}
	var n int
	if err := sqlDB.QueryRowContext(ctx, "SELECT 7").Scan(&n); !errors.Is(err, errInjected) {
		t.Errorf("a query: %v, want the injected error", err)
	}
	if got := counter.Matching("SELECT 7"); got != 0 {
		t.Errorf("%d failed statements were counted", got)
	}
	if got := counter.Matching("SELECT 8"); got != 2 {
		t.Errorf("SELECT 8 counted %d times, want the 2 that ran", got)
	}
}

func TestAPreparedStatementCountsEachExecution(t *testing.T) {
	ctx := context.Background()
	counter := querycount.Attach(t)
	sqlDB, _ := testdb.Open(t)
	counter.Reset()
	stmt, err := sqlDB.PrepareContext(ctx, "SELECT 5")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	if got := counter.Matching("SELECT 5"); got != 0 {
		t.Fatalf("preparing counted %d", got)
	}
	if _, err := stmt.ExecContext(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := stmt.QueryRowContext(ctx).Scan(&n); err != nil || n != 5 {
		t.Fatalf("query = %d, %v", n, err)
	}
	if got := counter.Matching("SELECT 5"); got != 2 {
		t.Fatalf("counted %d, want 2", got)
	}
	counter.FailMatching("SELECT 5", errInjected)
	if _, err := stmt.ExecContext(ctx); !errors.Is(err, errInjected) {
		t.Errorf("exec: %v, want the injected error", err)
	}
	if err := stmt.QueryRowContext(ctx).Scan(&n); !errors.Is(err, errInjected) {
		t.Errorf("query: %v, want the injected error", err)
	}
}

func TestAFailedRollbackStillRollsBackAndFailsOnce(t *testing.T) {
	ctx := context.Background()
	counter := querycount.Attach(t)
	sqlDB, _ := testdb.Open(t)
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE note (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	counter.FailNextRollback(errInjected)
	for i, want := range []error{errInjected, nil} {
		tx, err := sqlDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO note (id) VALUES (1)"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); !errors.Is(err, want) {
			t.Errorf("rollback %d: %v, want %v", i, err, want)
		}
	}
	var rows int
	if err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM note").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d rows survived the rollbacks, %v", rows, err)
	}
}

func TestAHookRunsOnceBeforeTheNthMatch(t *testing.T) {
	ctx := context.Background()
	counter := querycount.Attach(t)
	sqlDB, _ := testdb.Open(t)
	counter.Reset()
	var seen []int
	counter.RunBeforeMatching("SELECT 3", 2, func() { seen = append(seen, counter.Matching("SELECT 3")) })
	for range 3 {
		if _, err := sqlDB.ExecContext(ctx, "SELECT 4"); err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(ctx, "SELECT 3"); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(seen, []int{1}) {
		t.Fatalf("the hook saw %v earlier matches, want it to run once, after 1", seen)
	}
}
