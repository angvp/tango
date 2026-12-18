package tasks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/storeexec"
)

// claimCandidates is how many due Tasks one claim looks at: another worker
// may take some of them first.
const claimCandidates = 10

// Claiming is one conditional UPDATE, the same on every dialect: of two
// workers that saw a Task as free, only one changes its row.
const (
	claimSQL = `UPDATE task_record SET claim = $1, locked_until = $2, attempts = attempts + 1, unique_key = NULL
WHERE id = $3 AND dead_at IS NULL AND (locked_until IS NULL OR locked_until < $4)`
	releaseSQL = `UPDATE task_record SET claim = '', locked_until = NULL, attempts = attempts - 1
WHERE id = $1 AND claim = $2`
	completeSQL = `DELETE FROM task_record WHERE id = $1 AND claim = $2`
	retrySQL    = `UPDATE task_record SET claim = '', locked_until = NULL, run_at = $1, last_error = $2
WHERE id = $3 AND claim = $4`
	burySQL = `UPDATE task_record SET claim = '', locked_until = NULL, dead_at = $1, last_error = $2
WHERE id = $3 AND claim = $4`
)

// claim takes the longest-due free Task of one of the worker's kinds. ok is
// false when there is none.
func (w *worker) claim(ctx context.Context) (row TaskRecord, ok bool, err error) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	free := db.Or(db.IsNull("LockedUntil"), db.Cond("LockedUntil", db.OpLt, now))
	filter := db.And(db.Cond("Kind", db.OpIn, w.names), db.Cond("RunAt", db.OpLte, now), db.IsNull("DeadAt"), free)

	var due []TaskRecord
	query := db.Query{Filter: &filter, OrderBy: []string{"RunAt", "ID"}, Limit: claimCandidates}
	if err := w.store.List(ctx, taskRecordMeta(), query, &due); err != nil {
		return TaskRecord{}, false, fmt.Errorf("tasks: find due Tasks: %w", err)
	}
	for _, candidate := range due {
		claim, err := newClaim()
		if err != nil {
			return TaskRecord{}, false, err
		}
		until := now.Add(w.kinds[candidate.Kind].policy.lease)
		changed, err := storeexec.Exec(ctx, w.store, claimSQL, claim, until, candidate.ID, now)
		if err != nil {
			return TaskRecord{}, false, fmt.Errorf("tasks: claim Task %d: %w", candidate.ID, err)
		}
		if changed == 1 {
			candidate.Claim, candidate.LockedUntil = claim, until
			candidate.Attempts++
			return candidate, true, nil
		}
	}
	return TaskRecord{}, false, nil
}

func newClaim() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("tasks: claim token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
