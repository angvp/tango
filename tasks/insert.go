package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/storeexec"
)

// The insert is raw SQL for two reasons: a Task without a key must store
// NULL, which a model field cannot say, and a taken key must add nothing
// without failing the statement, which would abort a PostgreSQL transaction.
const (
	insertColumns = `INTO task_record (kind, payload, run_at, attempts, claim, last_error, unique_key, created_at)
VALUES ($1, $2, $3, 0, '', '', $4, $5)`
	insertSQL      = `INSERT ` + insertColumns + ` ON CONFLICT (unique_key) DO NOTHING`
	insertMySQLSQL = `INSERT IGNORE ` + insertColumns
)

// insert stores one Task, and reports ErrAlreadyQueued when its key is taken.
func insert(ctx context.Context, store *db.Store, kind string, payload []byte, cfg enqueueConfig) error {
	now := time.Now().UTC().Truncate(time.Microsecond)
	runAt := cfg.runAt.UTC().Truncate(time.Microsecond)
	// A zero instant would be stored as NULL, which is never due.
	if cfg.runAt.IsZero() {
		runAt = now
	}
	var key any
	if cfg.unique {
		key = keyDigest(kind, cfg.key)
	}
	query := insertSQL
	if storeexec.IsMySQL(store) {
		query = insertMySQLSQL
	}
	added, err := storeexec.Exec(ctx, store, query, kind, string(payload), runAt, key, now)
	if err != nil {
		return err
	}
	if added == 0 {
		return ErrAlreadyQueued
	}
	return nil
}

// keyDigest is what the unique column holds: one length whatever the key's,
// compared byte for byte whatever the database's collation.
func keyDigest(kind, key string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + key))
	return hex.EncodeToString(sum[:])
}
