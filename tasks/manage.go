package tasks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/storeexec"
)

// ErrNoSuchTask is returned by Requeue and Delete for a Task that is not
// there, or that cannot be changed now.
var ErrNoSuchTask = errors.New("tasks: no such Task")

// defaultListLimit is how many rows Dead and Unhandled return when asked
// for none or for a negative number.
const defaultListLimit = 100

// Dead returns the Tasks that were given up on, the most recently buried
// first, at most limit of them (100 for a limit below 1). The rows are
// returned as stored, payload included: do not show a payload where it should
// not be read.
func Dead(ctx context.Context, store *db.Store, limit int) ([]TaskRecord, error) {
	filter := db.IsNotNull("DeadAt")
	return list(ctx, store, filter, []string{"-DeadAt", "-ID"}, limit)
}

// Unhandled returns the Tasks still waiting whose kind is not in handled,
// oldest first, at most limit of them (100 for a limit below 1). It finds
// Tasks of a kind this application no longer declares, or declares only in
// another process: a worker started with the kinds in handled never claims
// them. A Task of a kind that was never declared anywhere waits for ever.
func Unhandled(ctx context.Context, store *db.Store, handled []string, limit int) ([]TaskRecord, error) {
	filter := db.IsNull("DeadAt")
	if len(handled) > 0 {
		filter = db.And(filter, db.Not(db.Cond("Kind", db.OpIn, handled)))
	}
	return list(ctx, store, filter, []string{"RunAt", "ID"}, limit)
}

func list(ctx context.Context, store *db.Store, filter db.Expr, order []string, limit int) ([]TaskRecord, error) {
	if store == nil {
		return nil, errors.New("tasks: nil store")
	}
	if limit < 1 {
		limit = defaultListLimit
	}
	var rows []TaskRecord
	query := db.Query{Filter: &filter, OrderBy: order, Limit: limit}
	if err := store.List(ctx, taskRecordMeta(), query, &rows); err != nil {
		return nil, fmt.Errorf("tasks: list: %w", err)
	}
	return rows, nil
}

// The two changes are raw SQL, because Store.Update would write the unique
// column as an empty string.
const (
	requeueSQL = `UPDATE task_record SET dead_at = NULL, attempts = 0, run_at = $1, claim = '', locked_until = NULL, last_error = ''
WHERE id = $2 AND dead_at IS NOT NULL`
	deleteSQL = `DELETE FROM task_record WHERE id = $1 AND (dead_at IS NOT NULL OR locked_until IS NULL OR locked_until < $2)`
)

// Requeue gives a dead Task a fresh start: it is due now, with no attempts
// spent and no error kept. It returns ErrNoSuchTask for a Task that is
// missing or not dead.
func Requeue(ctx context.Context, store *db.Store, id int64) error {
	return change(ctx, store, requeueSQL, time.Now().UTC().Truncate(time.Microsecond), id)
}

// Delete removes a dead Task, or a waiting one no worker holds now. It
// returns ErrNoSuchTask for a Task that is missing or being run.
func Delete(ctx context.Context, store *db.Store, id int64) error {
	return change(ctx, store, deleteSQL, id, time.Now().UTC().Truncate(time.Microsecond))
}

func change(ctx context.Context, store *db.Store, query string, args ...any) error {
	if store == nil {
		return errors.New("tasks: nil store")
	}
	changed, err := storeexec.Exec(ctx, store, query, args...)
	if err != nil {
		return fmt.Errorf("tasks: %w", err)
	}
	if changed == 0 {
		return ErrNoSuchTask
	}
	return nil
}
