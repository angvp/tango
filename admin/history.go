package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/adminregistry"
	"github.com/angvp/tango/internal/lifecycle"
	"github.com/angvp/tango/internal/modelmeta"
	"github.com/angvp/tango/internal/storeexec"
	"github.com/angvp/tango/model"
)

// Actions a Change record can name, as stored in AdminChangeRecord.Action.
const (
	changeCreated  = "created"
	changeEdited   = "edited"
	changeDeleted  = "deleted"
	changeRestored = "restored"
)

// maxHistoryValue is the longest field value a Change record keeps, in
// characters. A longer one is cut and marked as cut.
const maxHistoryValue = 500

// maxHistoryText is the longest row key and label a Change record holds, in
// characters. It is the longest string key MySQL can store; a longer key on
// another database is cut, the same way when it is written and looked up.
const maxHistoryText = 255

// AdminChangeRecord is one change an Admin account made to one row from the
// admin's own pages. The admin writes it, in the transaction of the change
// itself, when it is installed with WithHistory. It refers to the account and
// the row by value and not by foreign key, so it outlives both.
//
// It is experimental: a minor release may change its fields.
type AdminChangeRecord struct {
	ID        int64     `tango:"pk"`
	CreatedAt time.Time `tango:"created,index"`
	// AccountID and Username are the AdminUser's, as they were at the time.
	AccountID int64 `tango:"index"`
	Username  string
	// Model is the changed row's Go model name, and RowKey the text of its
	// primary key.
	Model  string `tango:"varchar=255"`
	RowKey string `tango:"varchar=255"`
	// Label is what the admin called the row: its first ListDisplay column.
	// Where the row is only known inside the transaction (a create, and a row
	// a cascade took along) a Display function is not run, and the label is the
	// field Options.Label names, or the column's stored value, or the key.
	Label  string `tango:"varchar=255"`
	Action string `tango:"varchar=20"`
	// Changes is a JSON list with one object per field: "field" is its Go
	// name, and "before" and "after" its values as text, only for a field in
	// Options.HistoryValues. "before_cut" and "after_cut" mark a value cut at
	// 500 characters. A create or delete lists only fields with values.
	Changes string `tango:"json"`
	// OriginModel, OriginKey and OriginLabel name the row whose delete or
	// restore took this one along. They are empty for a row the account
	// changed itself.
	OriginModel string `tango:"varchar=255"`
	OriginKey   string `tango:"varchar=255"`
	OriginLabel string `tango:"varchar=255"`
}

// fieldChange is one element of AdminChangeRecord.Changes.
type fieldChange struct {
	Field     string  `json:"field"`
	Before    *string `json:"before,omitempty"`
	After     *string `json:"after,omitempty"`
	BeforeCut bool    `json:"before_cut,omitempty"`
	AfterCut  bool    `json:"after_cut,omitempty"`
}

// WithHistory makes the admin keep a history of the changes made from it: who
// created, edited, deleted or restored a row, when, and which fields changed.
// A row's edit page links to its history, and a page in the navigation lists
// every change; any staff account may read both. Options.HistoryValues keeps
// the values of chosen fields too, and Options.NoHistory leaves a model out.
//
// It adds the AdminChangeRecord model, so run "tango makemigrations" and
// "tango migrate" after turning it on: until its table exists, no change can
// be saved, because a change and its record are stored together or not at all.
// Changes your own code makes are not recorded. The row's label is stored with
// each record, so a model labelled by a name or an email keeps that text in
// its history after the row is gone. PurgeHistory deletes old records.
//
// Off by default, and experimental: a minor release may change it.
func WithHistory() Option {
	return func(c *adminConfig) { c.history = true }
}

// registerChangeRecord adds the history's model to models.
func registerChangeRecord(models *model.Registry) error {
	return models.Register(AdminChangeRecord{}, model.Index("Model", "RowKey"))
}

// changeRecordMeta is AdminChangeRecord's metadata, independent of the
// project's own model registry.
var changeRecordMeta = sync.OnceValue(func() model.ModelMeta {
	registry := model.NewRegistry()
	// A known-good model, so neither step can fail in practice.
	_ = registerChangeRecord(registry)
	meta, _ := registry.Get("AdminChangeRecord")
	return meta
})

// historyError is a Change record that could not be written. The record's own
// table can refuse a value the way the edited row's can, so a caller tells the
// two apart by this type before it reads the error as a problem with the form.
type historyError struct{ cause error }

func (e historyError) Error() string {
	return fmt.Sprintf("tango admin: write the change history: %v", e.cause)
}

func (e historyError) Unwrap() error { return e.cause }

// tracks reports whether changes to a model registered with opts are recorded.
func (s site) tracks(opts adminregistry.Options) bool { return s.history && !opts.NoHistory }

// on is s reading and writing through store.
func (s site) on(store *db.Store) site {
	s.store = store
	return s
}

// origin is the row a delete or restore was asked for, which a cascaded row's
// record names.
type origin struct{ model, key, label string }

// saveNew creates instance and, for a model with a history, its record, both
// or neither.
func (s site) saveNew(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, instance reflect.Value) error {
	if !s.tracks(opts) {
		return s.store.Create(ctx, meta, instance.Addr().Interface())
	}
	pkField, err := primaryKeyField(meta)
	if err != nil {
		return err
	}
	return s.store.InTx(ctx, func(tx *db.Store) error {
		// Create reads the rows its foreign keys name before it writes, and
		// SQLite refuses the write if another connection wrote in between. So
		// SQLite's write lock is taken first, with a key no row has. MySQL would
		// lock a range of the index instead, and two creates could deadlock.
		if !storeexec.IsMySQL(tx) {
			if err := storeexec.LockRow(ctx, tx, meta, reflect.Zero(pkField.Type).Interface()); err != nil {
				return err
			}
		}
		if err := tx.Create(ctx, meta, instance.Addr().Interface()); err != nil {
			return err
		}
		// Read back what the database made of it: its key, a rounded time.
		row, err := rowOf(ctx, tx, meta, pkField, instance.FieldByName(pkField.Name).Interface())
		if errors.Is(err, db.ErrNotFound) {
			// The form has no control for a text key, and SQLite accepts the row
			// without one. History must not refuse what the admin saves without it.
			row, err = instance, nil
		}
		if err != nil {
			return err
		}
		inTx := s.on(tx)
		label, err := inTx.storedLabel(ctx, meta, opts, row)
		if err != nil {
			return err
		}
		return inTx.record(ctx, meta, row, label, changeCreated, inTx.rowValues(ctx, meta, opts, row, changeCreated), origin{})
	})
}

// saveEdit writes instance, a row that exists, and for a model with a history
// its record, both or neither.
func (s site) saveEdit(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, key rowKey, instance reflect.Value) error {
	if !s.tracks(opts) {
		return s.store.Update(ctx, meta, instance.Addr().Interface())
	}
	// The label may run a host's Display function, which may read the database
	// on a connection of its own. Inside the transaction that could wait for
	// ever on a pool with one connection.
	label, err := s.newListRenderer(ctx, meta, opts).identityOf(instance)
	if err != nil {
		return err
	}
	return s.store.InTx(ctx, func(tx *db.Store) error {
		// The lock comes before the read, so no other save can land between the
		// values compared here and the write.
		if err := storeexec.LockRow(ctx, tx, meta, key.typed()); err != nil {
			return err
		}
		before, after := reflect.New(meta.Type), reflect.New(meta.Type)
		if err := tx.Get(ctx, meta, key.typed(), before.Interface()); err != nil {
			return err
		}
		if err := tx.Update(ctx, meta, instance.Addr().Interface()); err != nil {
			return err
		}
		// Read back rather than compare with instance: the database rounds a
		// time and rewrites a JSON document, and neither is a change.
		if err := tx.Get(ctx, meta, key.typed(), after.Interface()); err != nil {
			return err
		}
		inTx := s.on(tx)
		changes := inTx.changedFields(ctx, meta, opts, before.Elem(), after.Elem())
		if len(changes) == 0 {
			return nil
		}
		return inTx.record(ctx, meta, after.Elem(), label, changeEdited, changes, origin{})
	})
}

// deleteRow deletes a row, with its record and those of the rows its cascade
// takes along, all or nothing.
func (s site) deleteRow(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, key rowKey) error {
	return s.changeRows(ctx, meta, opts, []rowKey{key}, changeDeleted, func(ctx context.Context, store *db.Store) error {
		return store.Delete(ctx, meta, key.typed())
	})
}

// restoreRow is deleteRow for a restore from the trash.
func (s site) restoreRow(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, key rowKey) error {
	return s.changeRows(ctx, meta, opts, []rowKey{key}, changeRestored, func(ctx context.Context, store *db.Store) error {
		return store.Restore(ctx, meta, key.typed())
	})
}

// deleteSelection is deleteRow for the rows of a bulk delete. Each selected
// row gets one record as a row the account deleted, also when another selected
// row's cascade is what removes it.
func (s site) deleteSelection(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, field model.FieldMeta, keys []rowKey) error {
	remove := func(ctx context.Context, tx *db.Store) error { return deleteBulkKeys(ctx, tx, meta, field, keys) }
	if !s.history {
		return s.store.InTx(ctx, func(tx *db.Store) error { return remove(ctx, tx) })
	}
	err := s.changeRows(ctx, meta, opts, keys, changeDeleted, remove)
	if errors.Is(err, db.ErrNotFound) {
		return errBulkKeyMissing
	}
	return err
}

// changeRows runs change, which deletes or restores the rows keys names. With
// history on it does so in a transaction that first writes the rows' records,
// while there is still a row to read, and writes one for each cascaded row.
func (s site) changeRows(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, keys []rowKey, action string, change func(context.Context, *db.Store) error) error {
	if !s.history {
		return change(ctx, s.store)
	}
	pkField, err := primaryKeyField(meta)
	if err != nil {
		return err
	}
	origins := make(map[any]origin, len(keys))
	for _, key := range keys {
		from := origin{model: meta.Name, key: key.text()}
		// A model without a history is named by its key alone.
		if s.tracks(opts) {
			// Outside the transaction, for the reason saveEdit gives.
			row, err := rowOf(ctx, s.store, meta, pkField, key.typed())
			if err != nil {
				return err
			}
			if from.label, err = s.newListRenderer(ctx, meta, opts).identityOf(row); err != nil {
				return err
			}
		}
		origins[key.canon()] = from
	}
	return s.store.InTx(ctx, func(tx *db.Store) error {
		inTx := s.on(tx)
		if s.tracks(opts) {
			for _, key := range keys {
				if err := storeexec.LockRow(ctx, tx, meta, key.typed()); err != nil {
					return err
				}
				row, err := rowOf(ctx, tx, meta, pkField, key.typed())
				if err != nil {
					return err
				}
				if err := inTx.record(ctx, meta, row, origins[key.canon()].label, action, inTx.rowValues(ctx, meta, opts, row, action), origin{}); err != nil {
					return err
				}
			}
		}
		observe := func(root any, child model.ModelMeta, pk any) error {
			rootKey, _ := rowKeyOf(reflect.ValueOf(root))
			return inTx.recordCascaded(ctx, child, pk, action, origins[rootKey.canon()], origins)
		}
		return change(storeexec.ObserveCascade(ctx, observe), tx)
	})
}

// recordCascaded writes the record of a row a cascade is about to take along
// because of from. A model with no history costs no read, and a row that is
// itself one of the roots has its own record already.
func (s site) recordCascaded(ctx context.Context, meta model.ModelMeta, pk any, action string, from origin, roots map[any]origin) error {
	registration, ok := s.reg.Get(meta.Name)
	if !ok || !s.tracks(registration.Options) {
		return nil
	}
	pkField, err := primaryKeyField(meta)
	if err != nil {
		return err
	}
	row, err := rowOf(ctx, s.store, meta, pkField, pk)
	if err != nil {
		return err
	}
	if key, ok := rowKeyOf(row.FieldByName(pkField.Name)); ok && meta.Name == from.model {
		if _, selected := roots[key.canon()]; selected {
			return nil
		}
	}
	label, err := s.storedLabel(ctx, meta, registration.Options, row)
	if err != nil {
		return err
	}
	return s.record(ctx, meta, row, label, action, s.rowValues(ctx, meta, registration.Options, row, action), from)
}

// rowOf reads one row, soft-deleted or not. pk is a value of the key's Go type
// or what a driver scanned for it.
func rowOf(ctx context.Context, store *db.Store, meta model.ModelMeta, pkField model.FieldMeta, pk any) (reflect.Value, error) {
	if raw, ok := pk.([]byte); ok {
		pk = string(raw)
	}
	row := reflect.New(meta.Type)
	err := store.First(ctx, meta, db.Query{
		Where:   []db.Condition{{Field: pkField.Name, Op: db.OpEq, Value: pk}},
		Deleted: db.IncludeDeleted,
	}, row.Interface())
	return row.Elem(), err
}

// storedLabel is the row's label without running host code, for use inside a
// transaction. See AdminChangeRecord.Label.
func (s site) storedLabel(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, row reflect.Value) (string, error) {
	if len(opts.ListDisplay) > 0 && opts.Display[opts.ListDisplay[0]] != nil {
		first := opts.ListDisplay[0]
		opts.Display, opts.ListDisplay = nil, nil
		if opts.Label != "" {
			first = opts.Label
		}
		if _, ok := modelmeta.Field(meta, first); ok {
			opts.ListDisplay = []string{first}
		}
	}
	return s.newListRenderer(ctx, meta, opts).identityOf(row)
}

// changedFields lists the fields whose stored value differs between two reads
// of one row, in the model's order, with both values of a declared field. The
// fields tanGO fills by itself are not changes somebody made.
func (s site) changedFields(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, before, after reflect.Value) []fieldChange {
	var changes []fieldChange
	for _, field := range meta.Fields {
		if field.PrimaryKey || lifecycle.Is(field) {
			continue
		}
		was, is := before.FieldByName(field.Name), after.FieldByName(field.Name)
		if sameValue(was, is) {
			continue
		}
		change := fieldChange{Field: field.Name}
		if slices.Contains(opts.HistoryValues, field.Name) {
			change.Before, change.BeforeCut = s.historyValue(ctx, field, was)
			change.After, change.AfterCut = s.historyValue(ctx, field, is)
		}
		changes = append(changes, change)
	}
	return changes
}

// rowValues is the declared values of a whole row: its first ones when action
// created it, its last ones when action deletes it.
func (s site) rowValues(ctx context.Context, meta model.ModelMeta, opts adminregistry.Options, row reflect.Value, action string) []fieldChange {
	changes := []fieldChange{}
	if action == changeRestored {
		return changes
	}
	for _, field := range meta.Fields {
		if !slices.Contains(opts.HistoryValues, field.Name) {
			continue
		}
		change := fieldChange{Field: field.Name}
		if value, cut := s.historyValue(ctx, field, row.FieldByName(field.Name)); action == changeCreated {
			change.After, change.AfterCut = value, cut
		} else {
			change.Before, change.BeforeCut = value, cut
		}
		changes = append(changes, change)
	}
	return changes
}

func sameValue(a, b reflect.Value) bool {
	if at, ok := a.Interface().(time.Time); ok {
		return at.Equal(b.Interface().(time.Time))
	}
	return reflect.DeepEqual(a.Interface(), b.Interface())
}

// historyValue is a field's value as a record keeps it, and whether it was
// cut. An unset value is the empty string, and a foreign key is the related
// row's label with its key.
func (s site) historyValue(ctx context.Context, field model.FieldMeta, value reflect.Value) (*string, bool) {
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return new(string), false
		}
		value = value.Elem()
	}
	text := ""
	if at, ok := value.Interface().(time.Time); ok {
		if !at.IsZero() {
			text = at.UTC().Format(historyTimeLayout)
		}
	} else if field.ForeignKey == "" {
		text = formatFieldValue(value)
	} else if !value.IsZero() {
		text = rowKeyText(value)
		if label := s.relatedLabel(ctx, field.ForeignKey, value.Interface()); label != text {
			text = label + " (" + text + ")"
		}
	}
	kept := cutText(text, maxHistoryValue)
	return &kept, kept != text
}

// historyTimeLayout shows an instant with its fraction of a second only when
// it has one, so two values that differ never read the same.
const historyTimeLayout = "2006-01-02 15:04:05.999999 UTC"

// record writes one Change record through s, which is bound to the change's
// transaction.
func (s site) record(ctx context.Context, meta model.ModelMeta, row reflect.Value, label, action string, changes []fieldChange, from origin) error {
	who := signedInFrom(ctx)
	if who == nil {
		return historyError{errors.New("no signed-in account")}
	}
	pkField, err := primaryKeyField(meta)
	if err != nil {
		return err
	}
	document, err := json.Marshal(changes)
	if err != nil {
		return historyError{err}
	}
	entry := AdminChangeRecord{
		AccountID:   who.AccountID,
		Username:    who.Username,
		Model:       meta.Name,
		RowKey:      cutText(rowKeyText(row.FieldByName(pkField.Name)), maxHistoryText),
		Label:       cutText(label, maxHistoryText),
		Action:      action,
		Changes:     string(document),
		OriginModel: from.model,
		OriginKey:   cutText(from.key, maxHistoryText),
		OriginLabel: cutText(from.label, maxHistoryText),
	}
	if err := s.store.Create(ctx, changeRecordMeta(), &entry); err != nil {
		return historyError{err}
	}
	return nil
}

// cutText keeps the first limit characters of s.
func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}
