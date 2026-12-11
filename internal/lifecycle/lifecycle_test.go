package lifecycle_test

import (
	"testing"

	"github.com/angvp/tango/internal/lifecycle"
	"github.com/angvp/tango/model"
)

func meta(fields ...model.FieldMeta) model.ModelMeta {
	return model.ModelMeta{Name: "Post", Fields: fields}
}

func TestFindsTheFieldEachTagMarks(t *testing.T) {
	m := meta(
		model.FieldMeta{Name: "ID", PrimaryKey: true},
		model.FieldMeta{Name: "MadeAt", Created: true},
		model.FieldMeta{Name: "ChangedAt", Updated: true},
		model.FieldMeta{Name: "RemovedAt", Deleted: true},
	)

	for _, tc := range []struct {
		name string
		find func(model.ModelMeta) (model.FieldMeta, bool)
		want string
	}{
		{"created", lifecycle.Created, "MadeAt"},
		{"updated", lifecycle.Updated, "ChangedAt"},
		{"deleted", lifecycle.Deleted, "RemovedAt"},
	} {
		field, ok := tc.find(m)
		if !ok || field.Name != tc.want {
			t.Errorf("%s: got (%q, %v), want (%q, true)", tc.name, field.Name, ok, tc.want)
		}
	}
}

func TestReportsAModelWithoutTheTag(t *testing.T) {
	m := meta(model.FieldMeta{Name: "ID", PrimaryKey: true}, model.FieldMeta{Name: "Title"})

	for name, find := range map[string]func(model.ModelMeta) (model.FieldMeta, bool){
		"created": lifecycle.Created, "updated": lifecycle.Updated, "deleted": lifecycle.Deleted,
	} {
		if field, ok := find(m); ok {
			t.Errorf("%s: found %q on a model that has none", name, field.Name)
		}
	}
}

func TestIsTrueForAnyOfTheThreeTagsOnly(t *testing.T) {
	for _, tc := range []struct {
		field model.FieldMeta
		want  bool
	}{
		{model.FieldMeta{Name: "A", Created: true}, true},
		{model.FieldMeta{Name: "B", Updated: true}, true},
		{model.FieldMeta{Name: "C", Deleted: true}, true},
		{model.FieldMeta{Name: "ID", PrimaryKey: true}, false},
		{model.FieldMeta{Name: "Title"}, false},
	} {
		if got := lifecycle.Is(tc.field); got != tc.want {
			t.Errorf("Is(%s) = %v, want %v", tc.field.Name, got, tc.want)
		}
	}
}
