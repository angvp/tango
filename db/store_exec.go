package db

import (
	"context"
	"fmt"

	"github.com/angvp/tango/internal/sqlbind"
	"github.com/angvp/tango/internal/storeexec"
)

func init() {
	storeexec.Exec = execRows
	storeexec.IsMySQL = func(store any) bool {
		s, ok := store.(*Store)
		return ok && s != nil && s.dialect == MySQL
	}
}

// execRows is storeexec.Exec.
func execRows(ctx context.Context, store any, query string, args ...any) (int64, error) {
	s, ok := store.(*Store)
	if !ok || s == nil {
		return 0, fmt.Errorf("tango db: exec needs a *Store, got %T", store)
	}
	if s.dialect != Postgres {
		rewritten, order := sqlbind.RebindArgs(query)
		if order != nil {
			ordered := make([]any, len(order))
			for i, n := range order {
				if n < 1 || n > len(args) {
					return 0, fmt.Errorf("tango db: exec: no argument for $%d", n)
				}
				ordered[i] = args[n-1]
			}
			args = ordered
		}
		query = rewritten
	}
	result, err := s.conn().ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
