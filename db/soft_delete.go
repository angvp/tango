package db

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/angvp/tango/internal/lifecycle"
	"github.com/angvp/tango/internal/storeexec"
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

// isLive is the condition that a row's deleted field is unset: the row has
// not been soft-deleted. Every statement that must leave soft-deleted rows
// out builds it here.
func (s *Store) isLive(field model.FieldMeta) string {
	return s.ident(field.Name) + " IS NULL"
}

// liveCondition is isLive for meta's tango:"deleted" field, or false when the
// model has none and every row is live.
func (s *Store) liveCondition(meta model.ModelMeta) (string, bool) {
	field, tagged := lifecycle.Deleted(meta)
	if !tagged {
		return "", false
	}
	return s.isLive(field), true
}

// deletedPredicate is the WHERE group a read adds for mode on meta: "" when
// nothing is filtered. It has no bind arguments.
func (s *Store) deletedPredicate(meta model.ModelMeta, mode DeletedMode) (string, error) {
	field, tagged := lifecycle.Deleted(meta)
	switch mode {
	case ExcludeDeleted:
		if !tagged {
			return "", nil
		}
		return s.isLive(field), nil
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

// ErrHasDependents is returned by Delete when soft-deleting a row would leave
// a row of a model without a tango:"deleted" field pointing at it: that row
// could only be removed for good, which a reversible delete must not do.
// Nothing is changed.
var ErrHasDependents = errors.New("tango db: row has dependents that cannot be soft-deleted")

// errNoDeletedField is the refusal of HardDelete and Restore on a model that
// has no tango:"deleted" field, where Delete already removes for good.
func errNoDeletedField(call string, meta model.ModelMeta) error {
	return fmt.Errorf("tango db: %s needs model %s to have a tango:\"deleted\" field; Delete already removes its rows", call, meta.Name)
}

// HardDelete removes the row for good, whether or not it is soft-deleted, and
// with UseModels every row that references it, in one transaction. It is what
// Delete does on a model without a tango:"deleted" field, and how a
// soft-deleted row is purged.
func (s *Store) HardDelete(ctx context.Context, meta model.ModelMeta, pk any) error {
	if _, tagged := lifecycle.Deleted(meta); !tagged {
		return errNoDeletedField("HardDelete", meta)
	}
	return s.hardDelete(ctx, meta, pk)
}

// softTarget is one row a soft-delete cascade marks.
type softTarget struct {
	meta model.ModelMeta
	pk   any
}

// softDelete marks the row, and with UseModels the rows that reference it,
// with one instant. A live row of a model that cannot be marked refuses the
// whole delete before anything changes. The row must be live: a missing or
// already-marked row is ErrNotFound.
func (s *Store) softDelete(ctx context.Context, meta model.ModelMeta, field model.FieldMeta, pk any) error {
	pkField, err := findPrimaryKeyField(meta)
	if err != nil {
		return err
	}
	now := s.now()
	mark := columnValue(field, reflect.ValueOf(now), s.dialect)

	return s.withTx(ctx, func(tx execer) error {
		var targets []softTarget
		if s.models != nil {
			visited := map[string]bool{cascadeKey(meta.Name, pk): true}
			if err := s.collectSoftCascade(ctx, tx, meta, pk, visited, &targets); err != nil {
				return err
			}
		}
		observe := storeexec.Cascaded(ctx, pk)
		for _, target := range targets {
			if err := observe(target.meta, target.pk); err != nil {
				return err
			}
		}
		if err := s.markRow(ctx, tx, meta, field, pkField, pk, mark, true); err != nil {
			return err
		}
		for _, target := range targets {
			targetField, _ := lifecycle.Deleted(target.meta)
			targetPK, err := findPrimaryKeyField(target.meta)
			if err != nil {
				return err
			}
			targetMark := columnValue(targetField, reflect.ValueOf(now), s.dialect)
			if err := s.markRow(ctx, tx, target.meta, targetField, targetPK, target.pk, targetMark, false); err != nil {
				return err
			}
		}
		return nil
	})
}

// markRow sets a row's deleted field where it is still NULL. With
// checkAffected it returns ErrNotFound when no live row matched.
func (s *Store) markRow(ctx context.Context, tx execer, meta model.ModelMeta, field, pkField model.FieldMeta, pk, mark any, checkAffected bool) error {
	query := fmt.Sprintf(
		"UPDATE %s SET %s = %s WHERE %s = %s AND %s",
		s.ident(meta.Name), s.ident(field.Name), placeholder(s.dialect, 1),
		s.ident(pkField.Name), placeholder(s.dialect, 2), s.isLive(field),
	)
	result, err := tx.ExecContext(ctx, query, mark, pk)
	if err != nil {
		return err
	}
	if !checkAffected {
		return nil
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: %v", ErrNotFound, pk)
	}
	return nil
}

// collectSoftCascade gathers, depth first, every live row that references
// (meta, pk) through a foreign key, so the delete can refuse before it marks
// anything. A referencing row whose model has no deleted field refuses with
// ErrHasDependents. visited stops circular and self references.
func (s *Store) collectSoftCascade(ctx context.Context, tx execer, meta model.ModelMeta, pk any, visited map[string]bool, out *[]softTarget) error {
	for _, other := range s.models.All() {
		otherPK, err := findPrimaryKeyField(other)
		if err != nil {
			continue
		}
		for _, field := range other.Fields {
			if field.ForeignKey != meta.Name {
				continue
			}
			childPKs, err := s.referencingPrimaryKeysWhere(ctx, tx, other, otherPK, field, pk, liveOnly)
			if err != nil {
				return err
			}
			for _, childPK := range childPKs {
				key := cascadeKey(other.Name, childPK)
				if visited[key] {
					continue
				}
				visited[key] = true
				if _, tagged := lifecycle.Deleted(other); !tagged {
					return fmt.Errorf("%w: %s %v references %s %v and has no deleted field", ErrHasDependents, other.Name, childPK, meta.Name, pk)
				}
				*out = append(*out, softTarget{meta: other, pk: childPK})
				if err := s.collectSoftCascade(ctx, tx, other, childPK, visited, out); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Restore unmarks a soft-deleted row. With UseModels it also unmarks the rows
// that were soft-deleted in the same cascade, those whose mark is exactly the
// row's own; rows deleted earlier on their own stay deleted. A live or missing
// row is ErrNotFound.
func (s *Store) Restore(ctx context.Context, meta model.ModelMeta, pk any) error {
	field, tagged := lifecycle.Deleted(meta)
	if !tagged {
		return errNoDeletedField("Restore", meta)
	}
	pkField, err := findPrimaryKeyField(meta)
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx execer) error {
		marked, err := s.rowIsMarked(ctx, tx, meta, field, pkField, pk)
		if err != nil {
			return err
		}
		if !marked {
			return fmt.Errorf("%w: %v", ErrNotFound, pk)
		}
		if s.models != nil {
			if err := s.checkParentsAreLive(ctx, tx, meta, pkField, pk); err != nil {
				return err
			}
			visited := map[string]bool{cascadeKey(meta.Name, pk): true}
			if err := s.restoreCascade(ctx, tx, meta, field, pkField, pk, visited, storeexec.Cascaded(ctx, pk)); err != nil {
				return err
			}
		}
		return s.unmarkRow(ctx, tx, meta, field, pkField, pk)
	})
}

// rowIsMarked reports whether the row exists with its deleted field set.
func (s *Store) rowIsMarked(ctx context.Context, tx execer, meta model.ModelMeta, field, pkField model.FieldMeta, pk any) (bool, error) {
	query := fmt.Sprintf(
		"SELECT 1 FROM %s WHERE %s = %s AND %s IS NOT NULL",
		s.ident(meta.Name), s.ident(pkField.Name), placeholder(s.dialect, 1), s.ident(field.Name),
	)
	rows, err := tx.QueryContext(ctx, query, pk)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := rows.Next()
	return found, rows.Err()
}

func (s *Store) unmarkRow(ctx context.Context, tx execer, meta model.ModelMeta, field, pkField model.FieldMeta, pk any) error {
	query := fmt.Sprintf(
		"UPDATE %s SET %s = NULL WHERE %s = %s",
		s.ident(meta.Name), s.ident(field.Name), s.ident(pkField.Name), placeholder(s.dialect, 1),
	)
	_, err := tx.ExecContext(ctx, query, pk)
	return err
}

// restoreCascade unmarks, depth first, the rows of every model that references
// (meta, pk) and carries exactly the mark the row carries. It runs before the
// row itself is unmarked, so the comparison reads the row's mark in SQL.
func (s *Store) restoreCascade(ctx context.Context, tx execer, meta model.ModelMeta, field, pkField model.FieldMeta, pk any, visited map[string]bool, observe func(model.ModelMeta, any) error) error {
	for _, other := range s.models.All() {
		otherField, tagged := lifecycle.Deleted(other)
		otherPK, err := findPrimaryKeyField(other)
		if !tagged || err != nil {
			continue
		}
		for _, fk := range other.Fields {
			if fk.ForeignKey != meta.Name {
				continue
			}
			sameMark := fmt.Sprintf(
				"%s = (SELECT %s FROM %s WHERE %s = %s)",
				s.ident(otherField.Name), s.ident(field.Name), s.ident(meta.Name), s.ident(pkField.Name), placeholder(s.dialect, 2),
			)
			childPKs, err := s.referencingPrimaryKeysWhere(ctx, tx, other, otherPK, fk, pk, sameMark, pk)
			if err != nil {
				return err
			}
			for _, childPK := range childPKs {
				key := cascadeKey(other.Name, childPK)
				if visited[key] {
					continue
				}
				visited[key] = true
				if err := observe(other, childPK); err != nil {
					return err
				}
				if err := s.restoreCascade(ctx, tx, other, otherField, otherPK, childPK, visited, observe); err != nil {
					return err
				}
				if err := s.unmarkRow(ctx, tx, other, otherField, otherPK, childPK); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// liveOnly is the extra predicate that keeps a cascade to rows not yet marked.
const liveOnly = "\x00live"

// referencingPrimaryKeysWhere is referencingPrimaryKeys with one more
// predicate on the referencing rows: liveOnly for rows whose deleted field is
// NULL (or no predicate when the model has none), or a SQL fragment whose
// placeholders start at $2 and take extra as their arguments.
func (s *Store) referencingPrimaryKeysWhere(ctx context.Context, tx execer, other model.ModelMeta, otherPK, fk model.FieldMeta, pk any, predicate string, extra ...any) ([]any, error) {
	query := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = %s",
		s.ident(otherPK.Name), s.ident(other.Name), s.ident(fk.Name), placeholder(s.dialect, 1),
	)
	args := []any{pk}
	switch {
	case predicate == liveOnly:
		if live, ok := s.liveCondition(other); ok {
			query += " AND " + live
		}
	case predicate != "":
		query += " AND " + predicate
		args = append(args, extra...)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pks []any
	for rows.Next() {
		var v any
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		pks = append(pks, v)
	}
	return pks, rows.Err()
}

// checkParentsAreLive refuses to restore a row while a row it references is
// still soft-deleted, so a visible row never points at a hidden one. It is the
// check Create and Update make, with the same ErrInvalidForeignKey.
func (s *Store) checkParentsAreLive(ctx context.Context, tx execer, meta model.ModelMeta, pkField model.FieldMeta, pk any) error {
	for _, field := range meta.Fields {
		if field.ForeignKey == "" {
			continue
		}
		parent, ok := s.models.Get(field.ForeignKey)
		if !ok {
			continue
		}
		parentDeleted, tagged := lifecycle.Deleted(parent)
		parentPK, err := findPrimaryKeyField(parent)
		if !tagged || err != nil {
			continue
		}
		query := fmt.Sprintf(
			"SELECT 1 FROM %s p WHERE p.%s IS NOT NULL AND EXISTS (SELECT 1 FROM %s c WHERE c.%s = %s AND c.%s = p.%s)",
			s.ident(parent.Name), s.ident(parentDeleted.Name),
			s.ident(meta.Name), s.ident(pkField.Name), placeholder(s.dialect, 1), s.ident(field.Name), s.ident(parentPK.Name),
		)
		rows, err := tx.QueryContext(ctx, query, pk)
		if err != nil {
			return err
		}
		found := rows.Next()
		closeErr := rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if found {
			return fmt.Errorf("%w: %s.%s references soft-deleted %s", ErrInvalidForeignKey, meta.Name, field.Name, field.ForeignKey)
		}
	}
	return nil
}
