package auth

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

// ErrSessionNotFound is what RevokeSession returns for a key that names no
// session of the user. A session that exists but belongs to someone else
// gets the same error, so a caller cannot probe other users' sessions.
var ErrSessionNotFound = errors.New("tango auth: session not found")

// SessionInfo describes one live session in a listing. Key is the row's
// primary key, the Session listing key: it names the session for
// RevokeSession and is never the cookie. CreatedAt is zero unless the
// session model has a CreatedAt time.Time field.
type SessionInfo struct {
	Key       any
	CreatedAt time.Time
	ExpiresAt time.Time
	Current   bool
}

// ListSessions returns userID's unexpired sessions, oldest first, with the
// one whose token is currentToken marked Current. It never returns a token.
func ListSessions(ctx context.Context, store *db.Store, sessionMeta model.ModelMeta, userID any, currentToken string) ([]SessionInfo, error) {
	fields, err := inspectSessionModel(sessionMeta)
	if err != nil {
		return nil, err
	}
	rows, err := sessionsOfUser(ctx, store, sessionMeta, fields, userID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var infos []SessionInfo
	for i := 0; i < rows.Len(); i++ {
		row := rows.Index(i)
		expiresAt := row.FieldByName(fields.expiresAt.Name).Interface().(time.Time)
		if !expiresAt.After(now) {
			continue
		}
		info := SessionInfo{
			Key:       row.FieldByName(fields.primaryKey.Name).Interface(),
			ExpiresAt: expiresAt,
			Current:   currentToken != "" && row.FieldByName(fields.token.Name).String() == currentToken,
		}
		if created := row.FieldByName("CreatedAt"); created.IsValid() {
			if at, ok := created.Interface().(time.Time); ok {
				info.CreatedAt = at
			}
		}
		infos = append(infos, info)
	}
	return infos, nil
}

// RevokeSession deletes the session of userID that key names, a Key from
// ListSessions or its string form from a request. A key that names no
// session of this user returns ErrSessionNotFound.
func RevokeSession(ctx context.Context, store *db.Store, sessionMeta model.ModelMeta, userID any, key any) error {
	fields, err := inspectSessionModel(sessionMeta)
	if err != nil {
		return err
	}
	rows, err := sessionsOfUser(ctx, store, sessionMeta, fields, userID)
	if err != nil {
		return err
	}
	for i := 0; i < rows.Len(); i++ {
		pk := rows.Index(i).FieldByName(fields.primaryKey.Name).Interface()
		if fmt.Sprint(pk) == fmt.Sprint(key) {
			return store.Delete(ctx, sessionMeta, pk)
		}
	}
	return ErrSessionNotFound
}

// RevokeOtherSessions deletes every session of userID except the one whose
// token is currentToken, expired ones included, and returns how many it
// removed.
func RevokeOtherSessions(ctx context.Context, store *db.Store, sessionMeta model.ModelMeta, userID any, currentToken string) (int, error) {
	fields, err := inspectSessionModel(sessionMeta)
	if err != nil {
		return 0, err
	}
	rows, err := sessionsOfUser(ctx, store, sessionMeta, fields, userID)
	if err != nil {
		return 0, err
	}
	removed := 0
	for i := 0; i < rows.Len(); i++ {
		row := rows.Index(i)
		if currentToken != "" && row.FieldByName(fields.token.Name).String() == currentToken {
			continue
		}
		if err := store.Delete(ctx, sessionMeta, row.FieldByName(fields.primaryKey.Name).Interface()); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// sessionsOfUser loads every session row of userID, oldest first, through
// Store.List so the query uses the store's dialect.
func sessionsOfUser(ctx context.Context, store *db.Store, sessionMeta model.ModelMeta, fields sessionFields, userID any) (reflect.Value, error) {
	dest := reflect.New(reflect.SliceOf(sessionMeta.Type))
	query := db.Query{
		Where:   []db.Condition{{Field: fields.userID.Name, Op: db.OpEq, Value: userID}},
		OrderBy: []string{fields.primaryKey.Name},
	}
	if err := store.List(ctx, sessionMeta, query, dest.Interface()); err != nil {
		return reflect.Value{}, err
	}
	return dest.Elem(), nil
}
