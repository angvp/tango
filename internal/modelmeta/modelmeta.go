// Package modelmeta finds one field of a model: by its Go name, or the primary
// key. What a missing field means (an error, a default, nothing) stays with the
// caller, because each package words that error its own way.
package modelmeta

import "github.com/angvp/tango/model"

// Field returns the field of meta with the given Go name, if it has one.
func Field(meta model.ModelMeta, name string) (model.FieldMeta, bool) {
	for _, field := range meta.Fields {
		if field.Name == name {
			return field, true
		}
	}
	return model.FieldMeta{}, false
}

// PrimaryKey returns the primary key field of meta, if it has one.
func PrimaryKey(meta model.ModelMeta) (model.FieldMeta, bool) {
	for _, field := range meta.Fields {
		if field.PrimaryKey {
			return field, true
		}
	}
	return model.FieldMeta{}, false
}
