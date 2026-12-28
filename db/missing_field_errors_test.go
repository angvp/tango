package db_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/angvp/tango/db"
)

// TestMissingFieldErrorsNameTheField pins the type and text of the error each
// call gives for a field, or a primary key, that the model does not have. All
// of them are refused before any SQL.
func TestMissingFieldErrorsNameTheField(t *testing.T) {
	meta := registerModel(t, createWidget{})
	keyless := noPKMeta()
	ctx := context.Background()
	tests := []struct {
		name  string
		call  func(*db.Store) error
		is    error
		field string // the QueryError's Field; "" when it is not a QueryError
		want  string
	}{
		{"Sum", func(s *db.Store) error { _, err := s.Sum(ctx, meta, "Nope", db.Query{}); return err },
			db.ErrInvalidQuery, "Nope", `tango db: invalid query: "Nope" is not a stored field`},
		{"SumDecimal", func(s *db.Store) error { _, err := s.SumDecimal(ctx, meta, "Nope", db.Query{}); return err },
			db.ErrInvalidQuery, "Nope", `tango db: invalid query: "Nope" is not a stored field`},
		{"GroupBy", func(s *db.Store) error { _, err := s.GroupBy(ctx, meta, "Nope", "", db.Query{}); return err },
			db.ErrInvalidQuery, "Nope", `tango db: invalid query: "Nope" is not a stored field`},
		{"RelatedMany", func(s *db.Store) error {
			return s.RelatedMany(ctx, []createWidget{{ID: 1}}, "ID", meta, "Nope", db.Query{}, map[int64][]createWidget{})
		}, db.ErrInvalidQuery, "Nope", `tango db: invalid query: unknown field "Nope" for model createWidget`},
		{"UpsertAdd", func(s *db.Store) error {
			return s.Upsert(ctx, meta, &createWidget{ID: 1, Name: "a"}, []string{"ID"}, db.UpsertAdd("Nope"))
		}, db.ErrUpsertTarget, "", db.ErrUpsertTarget.Error() + `: createWidget has no field "Nope"`},
		{"Upsert without a primary key", func(s *db.Store) error {
			return s.Upsert(ctx, keyless, &noPKModel{Name: "a"}, []string{"Name"})
		}, nil, "", "tango db: model noPKModel has no primary key field"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recorder{}
			err := tt.call(db.NewStore(sql.OpenDB(rec), db.SQLite))
			if err == nil || err.Error() != tt.want {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("errors.Is(err, %v) = false", tt.is)
			}
			var queryError *db.QueryError
			if errors.As(err, &queryError) != (tt.field != "") {
				t.Fatalf("error is %T", err)
			}
			if queryError != nil && (queryError.Model != meta.Name || queryError.Field != tt.field) {
				t.Errorf("QueryError names %s.%s, want %s.%s", queryError.Model, queryError.Field, meta.Name, tt.field)
			}
			if n := len(rec.statements()); n != 0 {
				t.Errorf("sent %d statements, want 0", n)
			}
		})
	}
}
