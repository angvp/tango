package db

import (
	"fmt"

	"github.com/angvp/tango/model"
)

// DeletedMode says how a read treats the soft-deleted rows of a model that has
// a tango:"deleted" field. See Query.Deleted.
type DeletedMode int

const (
	// ExcludeDeleted, the zero value, leaves soft-deleted rows out.
	ExcludeDeleted DeletedMode = iota
	// IncludeDeleted returns live and soft-deleted rows together.
	IncludeDeleted
	// OnlyDeleted returns the soft-deleted rows alone.
	OnlyDeleted
)

// deletedField returns meta's soft-delete field, if it declares one.
func deletedField(meta model.ModelMeta) (model.FieldMeta, bool) {
	for _, field := range meta.Fields {
		if field.Deleted {
			return field, true
		}
	}
	return model.FieldMeta{}, false
}

// deletedPredicate is the WHERE group a read adds for mode on meta: "" when
// nothing is filtered. It has no bind arguments.
func (s *Store) deletedPredicate(meta model.ModelMeta, mode DeletedMode) (string, error) {
	field, tagged := deletedField(meta)
	switch mode {
	case ExcludeDeleted:
		if !tagged {
			return "", nil
		}
		return s.ident(field.Name) + " IS NULL", nil
	case IncludeDeleted:
		return "", nil
	case OnlyDeleted:
		if !tagged {
			return "", &QueryError{Model: meta.Name, Reason: fmt.Sprintf("Deleted is OnlyDeleted but model %s has no tango:\"deleted\" field", meta.Name)}
		}
		return s.ident(field.Name) + " IS NOT NULL", nil
	}
	return "", &QueryError{Model: meta.Name, Reason: fmt.Sprintf("unknown Deleted mode %d", int(mode))}
}
