package migration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/angvp/tango/db"
)

// RunData is a step that changes rows, not the schema: merging duplicates
// before a unique key is added, or filling a new column. Unlike the other
// steps it is meant to be written by hand, in the file `tango makemigrations
// --data app.name` creates.
//
// It is the only step of its migration's Up. Run and the row that records the
// migration commit in one transaction, so a Run that fails, or panics, changes
// nothing and the migration can be applied again. To make the migration
// reversible, set Reversible and give Down one RunData, or none when there is
// nothing to undo.
//
// Run uses tx for everything, and neither commits nor rolls it back. It writes
// SQL and not models: a model describes today's table, which may have columns
// this migration comes before. It does not change the schema: on MySQL such a
// statement commits by itself and ends the guarantee above.
type RunData struct {
	Run func(ctx context.Context, tx *sql.Tx, dialect db.Dialect) error
}

func (RunData) isMigrationStep() {}

// hasRunData reports whether m changes rows with a RunData step.
func hasRunData(m Migration) bool {
	for _, step := range append(append([]Step(nil), m.Up...), m.Down...) {
		if _, ok := step.(RunData); ok {
			return true
		}
	}
	return false
}

// stepProblems returns an error for each step no migration can run, and for
// each migration that mixes a RunData with anything else.
func stepProblems(migrations []Migration) []error {
	var problems []error
	for _, m := range migrations {
		for _, step := range append(append([]Step(nil), m.Up...), m.Down...) {
			// A pointer to a step, or a type that embeds one, is a Step to the
			// compiler but not to ApplyStep, which would refuse it halfway.
			if step == nil || reflect.TypeOf(step).PkgPath() != reflect.TypeFor[RunData]().PkgPath() {
				problems = append(problems, fmt.Errorf("tango migration: app %q: migration %q: unsupported step type %T; use a step of the migration package, not a pointer to one", m.App, m.Name, step))
			}
		}
		if hasRunData(m) && (!onlyRunData(m.Up) || len(m.Up) == 0 || !onlyRunData(m.Down)) {
			problems = append(problems, fmt.Errorf(
				"tango migration: app %q: migration %q: a RunData step must be the only step of Up, and of Down when it has one; put schema changes in a migration of their own",
				m.App, m.Name))
		}
	}
	return problems
}

func onlyRunData(steps []Step) bool {
	if len(steps) == 0 {
		return true
	}
	_, ok := steps[0].(RunData)
	return ok && len(steps) == 1
}

// checkDataFunctions refuses a RunData with no function. Validate cannot: the
// CLI reads migrations from their files, where a function has no value.
func checkDataFunctions(migrations []Migration) error {
	for _, m := range migrations {
		for _, step := range append(append([]Step(nil), m.Up...), m.Down...) {
			if data, ok := step.(RunData); ok && data.Run == nil {
				return fmt.Errorf("tango migration: app %q: migration %q: its RunData step has no Run function", m.App, m.Name)
			}
		}
	}
	return nil
}

// runData runs step and record, which writes or removes the migration's
// tango_migrations row, in one transaction.
func runData(ctx context.Context, sqlDB *sql.DB, dialect db.Dialect, step RunData, record func(tx *sql.Tx) error) (err error) {
	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // for a Run that ends its goroutine, as t.Fatal does
	committing := false
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("the data step panicked: %v", value)
		}
		if err != nil {
			err = fmt.Errorf("%w; %s", err, outcome(ctx, dialect, committing, tx.Rollback()))
		}
	}()
	if err := step.Run(ctx, tx, dialect); err != nil {
		return err
	}
	if err := record(tx); err != nil {
		return fmt.Errorf("recording it in tango_migrations: %w", err)
	}
	committing = true
	return tx.Commit()
}

// outcome says what a failed data step left behind, and no more than is known.
func outcome(ctx context.Context, dialect db.Dialect, committing bool, rollback error) string {
	switch {
	case committing:
		return "the commit failed, so either all of it was saved, with its tango_migrations row, or none of it"
	case rollback == nil && dialect == db.MySQL:
		return "its transaction was rolled back, but if it ran a schema statement, that statement and the changes before it are saved"
	case rollback == nil:
		return "its transaction was rolled back"
	case errors.Is(rollback, sql.ErrTxDone) && ctx.Err() != nil:
		return "its transaction was rolled back, unless the data step had already committed it"
	}
	return "the data step or the database ended the transaction, so changes may be saved without a tango_migrations row"
}

// applyData runs m's one Up step and records m.
func applyData(ctx context.Context, sqlDB *sql.DB, dialect db.Dialect, m Migration) error {
	err := runData(ctx, sqlDB, dialect, m.Up[0].(RunData), func(tx *sql.Tx) error {
		return recordApplied(ctx, tx, dialect, m, time.Now().UTC())
	})
	if err != nil {
		return fmt.Errorf("migration %q: %w", m.Name, err)
	}
	return nil
}

// rollBackData runs m's one Down step and removes m's record.
func rollBackData(ctx context.Context, sqlDB *sql.DB, dialect db.Dialect, m Migration) error {
	err := runData(ctx, sqlDB, dialect, m.Down[0].(RunData), func(tx *sql.Tx) error {
		removed, err := removeRecord(ctx, tx, dialect, m)
		if err == nil && removed == 0 {
			return errors.New("another process has already rolled it back")
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("migration %q: rolling back: %w", m.Name, err)
	}
	return nil
}
