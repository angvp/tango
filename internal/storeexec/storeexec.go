// Package storeexec lets tanGO's own packages run a statement on a db.Store
// and learn how many rows it changed, without adding that to db's public API.
package storeexec

import "context"

// Exec runs query on store, which must be a *db.Store, inside the
// transaction the Store is bound to, if any. query numbers its placeholders
// $1, $2, … on every dialect. Package db sets it.
var Exec func(ctx context.Context, store any, query string, args ...any) (int64, error)

// IsMySQL reports whether store is a *db.Store of the MySQL dialect, for the
// few statements MySQL spells differently. Package db sets it.
var IsMySQL func(store any) bool
