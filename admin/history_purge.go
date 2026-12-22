package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/storeexec"
)

// PurgeHistory deletes the Change records older than before and reports how
// many. Nothing else deletes them: call it from a Job to keep the history for
// a fixed time. On a Store bound by db.Store.InTx it joins that transaction.
// It returns an error when the history's table does not exist.
//
// It is experimental, like WithHistory.
func PurgeHistory(ctx context.Context, store *db.Store, before time.Time) (int64, error) {
	if store == nil {
		return 0, errors.New("tango admin: purge the change history: nil store")
	}
	// Records are written in UTC to the microsecond, so before is compared so.
	deleted, err := storeexec.Exec(ctx, store, "DELETE FROM admin_change_record WHERE created_at < $1", before.UTC().Truncate(time.Microsecond))
	if err != nil {
		return 0, fmt.Errorf("tango admin: purge the change history: %w", err)
	}
	return deleted, nil
}
