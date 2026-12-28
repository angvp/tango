package modelmeta

import (
	"testing"

	"github.com/angvp/tango/model"
)

func TestFieldReportsAMissingName(t *testing.T) {
	meta := model.ModelMeta{Fields: []model.FieldMeta{{Name: "ID", PrimaryKey: true}, {Name: "Title"}}}
	if field, ok := Field(meta, "Title"); !ok || field.Name != "Title" {
		t.Fatalf("Field(Title) = %q, %v; want Title, true", field.Name, ok)
	}
	if field, ok := Field(meta, "Body"); ok || field.Name != "" {
		t.Fatalf("Field(Body) = %q, %v; want zero value, false", field.Name, ok)
	}
}

func TestPrimaryKeyReportsAModelWithoutOne(t *testing.T) {
	fields := []model.FieldMeta{{Name: "Title"}, {Name: "ID", PrimaryKey: true}}
	if field, ok := PrimaryKey(model.ModelMeta{Fields: fields}); !ok || field.Name != "ID" {
		t.Fatalf("PrimaryKey = %q, %v; want ID, true", field.Name, ok)
	}
	if field, ok := PrimaryKey(model.ModelMeta{Fields: fields[:1]}); ok || field.Name != "" {
		t.Fatalf("PrimaryKey without one = %q, %v; want zero value, false", field.Name, ok)
	}
}
