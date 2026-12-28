package querycount

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
)

// decliningConn is a driver that, as MySQL's does with arguments, declines a
// statement at connection level so that database/sql prepares it.
type decliningConn struct{ executed *int }

func (c decliningConn) Connect(context.Context) (driver.Conn, error) { return c, nil }
func (c decliningConn) Driver() driver.Driver                        { return nil }
func (c decliningConn) Prepare(string) (driver.Stmt, error)          { return decliningStmt(c), nil }
func (c decliningConn) PrepareContext(context.Context, string) (driver.Stmt, error) {
	return decliningStmt(c), nil
}
func (decliningConn) Close() error              { return nil }
func (decliningConn) Begin() (driver.Tx, error) { return nil, errors.New("not used") }
func (decliningConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return nil, driver.ErrSkip
}
func (decliningConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return nil, driver.ErrSkip
}

type decliningStmt struct{ executed *int }

func (decliningStmt) Close() error                               { return nil }
func (decliningStmt) NumInput() int                              { return -1 }
func (decliningStmt) Exec([]driver.Value) (driver.Result, error) { return nil, errors.New("not used") }
func (decliningStmt) Query([]driver.Value) (driver.Rows, error)  { return nil, errors.New("not used") }
func (s decliningStmt) ExecContext(context.Context, []driver.NamedValue) (driver.Result, error) {
	*s.executed++
	return driver.RowsAffected(1), nil
}
func (s decliningStmt) QueryContext(context.Context, []driver.NamedValue) (driver.Rows, error) {
	*s.executed++
	return nil, errors.New("no rows here")
}

// A declined statement and its prepared fallback are one statement: it is
// counted once and uses up one armed failure, not two.
func TestADeclinedStatementIsCountedOnce(t *testing.T) {
	ctx := context.Background()
	executed, counter := 0, &Counter{}
	sqlDB := sql.OpenDB(countingConnector{inner: decliningConn{&executed}, counter: counter})
	defer sqlDB.Close()

	injected := errors.New("injected")
	counter.FailNthMatching("UPDATE", 2, injected)
	for i, want := range []error{nil, injected, nil} {
		if _, err := sqlDB.ExecContext(ctx, "UPDATE note SET id = ?", i); !errors.Is(err, want) {
			t.Errorf("statement %d: %v, want %v", i, err, want)
		}
	}
	if _, err := sqlDB.QueryContext(ctx, "SELECT ?", 1); err == nil { //nolint:rowserrcheck // it always fails
		t.Error("the driver's own error was lost")
	}
	if got := len(counter.Statements()); got != 3 || executed != 3 {
		t.Errorf("counted %d and executed %d, want the 3 that ran", got, executed)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		t.Errorf("ping through a driver without one: %v", err)
	}
}
