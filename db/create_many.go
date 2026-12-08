package db

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/angvp/tango/model"
)

// maxStatementParams is the most bind parameters one statement may carry:
// PostgreSQL's protocol allows 65,535 and SQLite's default build 32,766.
func (d Dialect) maxStatementParams() int {
	if d == SQLite {
		return 32766
	}
	return 65535
}

// CreateMany inserts every row of rows, a slice of model structs or a
// pointer to one, in one transaction: any failure, a refused value or a
// unique violation, leaves none of them inserted. Each row is validated and
// timestamped as Create does it, all with the same instant, and gets its
// primary key, in input order.
//
// On SQLite and PostgreSQL, rows without a primary key go in multi-row
// statements, as many rows a statement as the dialect's parameter limit
// allows. On MySQL, and when any row has its primary key set, rows go in
// one at a time. An empty slice does nothing.
func (s *Store) CreateMany(ctx context.Context, meta model.ModelMeta, rows any) error {
	slice, err := batchRows(meta.Name, rows)
	if err != nil {
		return err
	}
	if slice.Len() == 0 {
		return nil
	}
	if err := checkModelFields(meta, slice.Type().Elem()); err != nil {
		return err
	}
	pkField, err := findPrimaryKeyField(meta)
	if err != nil {
		return err
	}
	return s.InTx(ctx, func(tx *Store) error {
		if tx.dialect == MySQL || anyKeySet(slice, pkField) {
			return tx.createEach(ctx, meta, slice)
		}
		return tx.createInChunks(ctx, meta, slice, pkField)
	})
}

func anyKeySet(slice reflect.Value, pkField model.FieldMeta) bool {
	for i := range slice.Len() {
		if !slice.Index(i).FieldByName(pkField.Name).IsZero() {
			return true
		}
	}
	return false
}

func (s *Store) createEach(ctx context.Context, meta model.ModelMeta, slice reflect.Value) error {
	now := s.now()
	fixed := *s
	fixed.clock = func() time.Time { return now }
	for i := range slice.Len() {
		if err := fixed.Create(ctx, meta, slice.Index(i).Addr().Interface()); err != nil {
			return fmt.Errorf("row %d: %w", i, err)
		}
	}
	return nil
}

// createInChunks validates every row, then inserts them in multi-row
// statements whose RETURNING keys fill the rows.
func (s *Store) createInChunks(ctx context.Context, meta model.ModelMeta, slice reflect.Value, pkField model.FieldMeta) error {
	now := s.now()
	for i := range slice.Len() {
		row := slice.Index(i)
		if err := s.validateForWrite(ctx, meta, row); err != nil {
			return fmt.Errorf("row %d: %w", i, err)
		}
		if err := fillCreateTimestamps(meta, row, now); err != nil {
			return err
		}
	}
	fields := slices.DeleteFunc(slices.Clone(meta.Fields), func(field model.FieldMeta) bool { return field.PrimaryKey })
	perStatement := max(1, s.dialect.maxStatementParams()/max(1, len(fields)))
	for start := 0; start < slice.Len(); start += perStatement {
		end := min(start+perStatement, slice.Len())
		if err := s.insertChunk(ctx, meta, slice.Slice(start, end), fields, pkField); err != nil {
			return err
		}
	}
	return nil
}

// insertChunk inserts rows in one statement. The keys a statement draws
// rise in the order its VALUES are inserted, while RETURNING may list them
// in any order, so they are sorted before they are handed out.
func (s *Store) insertChunk(ctx context.Context, meta model.ModelMeta, rows reflect.Value, fields []model.FieldMeta, pkField model.FieldMeta) error {
	columns := make([]string, len(fields))
	for i, field := range fields {
		columns[i] = s.ident(field.Name)
	}
	tuples := make([]string, rows.Len())
	args := make([]any, 0, rows.Len()*len(fields))
	for r := range rows.Len() {
		marks := make([]string, len(fields))
		for c, field := range fields {
			args = append(args, columnValue(field, rows.Index(r).FieldByName(field.Name), s.dialect))
			marks[c] = placeholder(s.dialect, len(args))
		}
		tuples[r] = "(" + strings.Join(marks, ", ") + ")"
	}
	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES %s RETURNING %s",
		s.ident(meta.Name), strings.Join(columns, ", "), strings.Join(tuples, ", "), s.ident(pkField.Name))
	result, err := s.conn().QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer result.Close()
	ids := make([]int64, 0, rows.Len())
	for result.Next() {
		var id int64
		if err := result.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := result.Err(); err != nil {
		return err
	}
	if len(ids) != rows.Len() {
		return fmt.Errorf("tango db: CreateMany inserted %d rows of %s but got %d keys", rows.Len(), meta.Name, len(ids))
	}
	slices.Sort(ids)
	for r, id := range ids {
		if err := setPrimaryKeyValue(rows.Index(r).FieldByName(pkField.Name), id); err != nil {
			return err
		}
	}
	return nil
}
