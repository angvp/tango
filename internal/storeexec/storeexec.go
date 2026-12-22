// Package storeexec lets tanGO's own packages run a statement on a db.Store
// and learn how many rows it changed, without adding that to db's public API.
package storeexec

import (
	"context"

	"github.com/angvp/tango/model"
)

// Exec runs query on store, which must be a *db.Store, inside the
// transaction the Store is bound to, if any. query numbers its placeholders
// $1, $2, … on every dialect. Package db sets it.
var Exec func(ctx context.Context, store any, query string, args ...any) (int64, error)

// IsMySQL reports whether store is a *db.Store of the MySQL dialect, for the
// few statements MySQL spells differently. Package db sets it.
var IsMySQL func(store any) bool

// LockRow makes the transaction store is bound to hold the row of meta whose
// primary key is pk until it ends, so what it reads from the row next cannot
// be changed by another transaction before it writes. On SQLite, which has no
// row locks, it takes the database's write lock instead. A row that does not
// exist is not an error. store must be a *db.Store. Package db sets it.
var LockRow func(ctx context.Context, store any, meta model.ModelMeta, pk any) error

// CascadeFunc is told of a row a cascade is about to delete, mark or restore
// because of root, the primary key Delete, HardDelete or Restore was called
// with. The row has not been touched yet. An error stops the whole call.
type CascadeFunc func(root any, meta model.ModelMeta, pk any) error

type cascadeKey struct{}

// ObserveCascade returns a context under which Store.Delete, HardDelete and
// Restore tell observe of each row their cascade takes along, never of the row
// they were called for. observe runs between the cascade's statements, so call
// them on a Store bound to a transaction and use that Store inside observe.
func ObserveCascade(ctx context.Context, observe CascadeFunc) context.Context {
	return context.WithValue(ctx, cascadeKey{}, observe)
}

// Cascaded returns what a cascade started by root calls for each row it takes
// along: a no-op when nothing observes ctx.
func Cascaded(ctx context.Context, root any) func(meta model.ModelMeta, pk any) error {
	observe, ok := ctx.Value(cascadeKey{}).(CascadeFunc)
	if !ok {
		return func(model.ModelMeta, any) error { return nil }
	}
	return func(meta model.ModelMeta, pk any) error { return observe(root, meta, pk) }
}
