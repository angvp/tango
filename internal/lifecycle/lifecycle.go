// Package lifecycle answers which field of a model carries the created,
// updated or deleted tag. The model package guarantees at most one of each, so
// every question here has a single answer. What a caller does with the field
// (skip it on update, refuse it on UpsertAdd, show it read-only) stays with the
// caller: those rules differ on purpose.
package lifecycle

import "github.com/angvp/tango/model"

// Created returns the model's tango:"created" field, if it has one.
func Created(meta model.ModelMeta) (model.FieldMeta, bool) {
	return find(meta, func(f model.FieldMeta) bool { return f.Created })
}

// Updated returns the model's tango:"updated" field, if it has one.
func Updated(meta model.ModelMeta) (model.FieldMeta, bool) {
	return find(meta, func(f model.FieldMeta) bool { return f.Updated })
}

// Deleted returns the model's tango:"deleted" field, if it has one.
func Deleted(meta model.ModelMeta) (model.FieldMeta, bool) {
	return find(meta, func(f model.FieldMeta) bool { return f.Deleted })
}

// Is reports whether field carries any of the three lifecycle tags.
func Is(field model.FieldMeta) bool {
	return field.Created || field.Updated || field.Deleted
}

func find(meta model.ModelMeta, tagged func(model.FieldMeta) bool) (model.FieldMeta, bool) {
	for _, field := range meta.Fields {
		if tagged(field) {
			return field, true
		}
	}
	return model.FieldMeta{}, false
}
