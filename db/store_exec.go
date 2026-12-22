package db

import (
	"context"
	"fmt"

	"github.com/angvp/tango/internal/sqlbind"
	"github.com/angvp/tango/internal/storeexec"
	"github.com/angvp/tango/model"
)

func init() {
	storeexec.Exec = execRows
	storeexec.LockRow = lockRow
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

// lockRow is storeexec.LockRow.
func lockRow(ctx context.Context, store any, meta model.ModelMeta, pk any) error {
	s, ok := store.(*Store)
	if !ok || s == nil {
		return fmt.Errorf("tango db: lock needs a *Store, got %T", store)
	}
	field, err := findPrimaryKeyField(meta)
	if err != nil {
		return err
	}
	table, column := s.ident(meta.Name), s.ident(field.Name)
	match := fmt.Sprintf(" WHERE %s = %s", column, placeholder(s.dialect, 1))
	if s.dialect == SQLite {
		_, err := s.conn().ExecContext(ctx, "UPDATE "+table+" SET "+column+" = "+column+match, pk)
		return err
	}
	rows, err := s.conn().QueryContext(ctx, "SELECT "+column+" FROM "+table+match+" FOR UPDATE", pk)
	if err != nil {
		return err
	}
	for rows.Next() {
		// Reading to the end is what takes the lock; the key is known already.
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	return rows.Close()
}
