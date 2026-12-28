package admin

import (
	"context"
	"reflect"
	"testing"

	"github.com/angvp/tango/internal/adminregistry"
	"github.com/angvp/tango/model"
)

// TestMissingFieldErrorsNameTheField pins the text of the error for a field,
// or a primary key, that a hand-built ModelMeta does not have.
func TestMissingFieldErrorsNameTheField(t *testing.T) {
	meta := model.ModelMeta{Name: "Note", Fields: []model.FieldMeta{{Name: "Views", Type: reflect.TypeFor[int]()}}}
	tests := []struct {
		name string
		call func() error
		want string
	}{
		{"primary key", func() error { _, err := primaryKeyField(meta); return err },
			"model Note has no primary key field"},
		{"filter", func() error {
			_, err := site{}.resolveListFilters(context.Background(), meta, adminregistry.Options{Filters: []string{"Nope"}}, nil)
			return err
		}, `tango admin: filter field "Nope" not found on Note`},
		{"lookup search field", func() error { return checkSearchField(meta, "Nope") },
			`search field "Nope" is not a field of Note`},
		{"lookup search field that is not a string", func() error { return checkSearchField(meta, "Views") },
			`search field "Views" on Note is int, and must be a string`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); err == nil || err.Error() != tt.want {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestPreviewWidgetForSkipsFieldsTheFormDoesNotEdit(t *testing.T) {
	meta := model.ModelMeta{Name: "Note", Fields: []model.FieldMeta{
		{Name: "ID", PrimaryKey: true}, {Name: "Body"}, {Name: "Fixed"}, {Name: "Plain"},
	}}
	markdown := markdownPreviewWidget{}
	opts := adminregistry.Options{
		ReadOnly: []string{"Fixed"},
		Widgets:  map[string]Widget{"ID": markdown, "Body": markdown, "Fixed": markdown, "Nope": markdown},
	}
	for name, want := range map[string]bool{"Body": true, "ID": false, "Fixed": false, "Plain": false, "Nope": false} {
		if widget, ok := previewWidgetFor(meta, opts, name); ok != want || (widget != nil) != want {
			t.Errorf("previewWidgetFor(%s) = %v, %v; want %v", name, widget, ok, want)
		}
	}
}
