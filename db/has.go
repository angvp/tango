package db

import (
	"fmt"

	"github.com/angvp/tango/internal/lifecycle"
	"github.com/angvp/tango/model"
)

// MaxHasDepth is the most relations deep Has may nest: a Has inside a Has
// inside a Has.
const MaxHasDepth = 3

const limitHasDepth = "has depth"

// Has returns a node matching rows with at least one related row, through the
// relation field named relation, that meets every condition. With no
// condition any related row will do, so Not(Has("Comments")) matches the rows
// without comments.
//
// relation is a belongs_to or has_many field of the model, and conditions name
// fields of the related model. The conditions of one Has are about the same
// related row; two Has on one relation may be met by different rows.
// Conditions may hold And, Or, Not and Has, up to MaxHasDepth relations deep.
// Soft-deleted related rows never match, whatever Query.Deleted says.
//
// Has only chooses rows: it never repeats one, and it does not change what
// Preload loads. The Store must have called UseModels.
func Has(relation string, conditions ...Expr) Expr {
	return Expr{Op: ExprHas, Relation: relation, Children: conditions}
}

// hasTarget returns the relation a Has node names on meta and the model it
// reaches.
func (s *Store) hasTarget(meta model.ModelMeta, name string) (model.RelationMeta, model.ModelMeta, error) {
	invalid := func(reason string) (model.RelationMeta, model.ModelMeta, error) {
		return model.RelationMeta{}, model.ModelMeta{}, &QueryError{Model: meta.Name, Field: name, Reason: reason}
	}
	if s.models == nil {
		return invalid("Has needs the Store's model registry; call UseModels first")
	}
	relation, ok := relationNamed(meta, name)
	if !ok {
		return invalid(fmt.Sprintf("unknown relation %q for model %s", name, meta.Name))
	}
	target, ok := s.models.Get(relation.Target)
	if !ok {
		return invalid(fmt.Sprintf("relation %q targets %s, which is not registered", name, relation.Target))
	}
	return relation, target, nil
}

// checkHasNode validates a Has node of meta and everything inside it. depth
// is how many Has nodes enclose it.
func (s *Store) checkHasNode(meta model.ModelMeta, expr Expr, depth int) error {
	if depth >= MaxHasDepth {
		return &QueryLimitError{Limit: limitHasDepth, Max: MaxHasDepth, Got: depth + 1}
	}
	relation, target, err := s.hasTarget(meta, expr.Relation)
	if err != nil {
		return err
	}
	if _, _, err := joinFields(meta, relation, target); err != nil {
		return err
	}
	for _, child := range expr.Children {
		if err := s.checkFilterNode(target, child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// joinFields returns the field of owner and the field of target that a
// relation matches: the foreign key on one side, the primary key on the other.
func joinFields(owner model.ModelMeta, relation model.RelationMeta, target model.ModelMeta) (ownerField, targetField string, err error) {
	keyed := target
	if relation.Direction == "has_many" {
		keyed = owner
	}
	primaryKey, err := findPrimaryKeyField(keyed)
	if err != nil {
		return "", "", &QueryError{Model: keyed.Name, Field: relation.Name, Reason: err.Error()}
	}
	switch relation.Direction {
	case "belongs_to":
		return relation.ForeignKey, primaryKey.Name, nil
	case "has_many":
		return primaryKey.Name, relation.ForeignKey, nil
	}
	return "", "", &QueryError{Model: owner.Name, Field: relation.Name, Reason: fmt.Sprintf("unsupported relation direction %q", relation.Direction)}
}

// queryScope is where a condition's columns live: the model they belong to
// and, inside a Has, the alias of its subquery. The query's own table has no
// alias, so its columns stay unqualified.
type queryScope struct {
	meta  model.ModelMeta
	alias string
	depth int
}

// column renders a field of the scope's model.
func (s *Store) column(scope queryScope, field string) string {
	if scope.alias == "" {
		return s.ident(field)
	}
	return s.ident(scope.alias) + "." + s.ident(field)
}

// renderHas renders a validated Has node as a correlated EXISTS. The related
// table always has an alias, so a relation from a model to itself still tells
// the two rows apart.
func (s *Store) renderHas(scope queryScope, expr Expr, args *[]any) string {
	relation, target, _ := s.hasTarget(scope.meta, expr.Relation)          // checked by checkHasNode
	ownerField, targetField, _ := joinFields(scope.meta, relation, target) // checked by checkHasNode
	inner := queryScope{meta: target, alias: fmt.Sprintf("tango_has_%d", scope.depth+1), depth: scope.depth + 1}

	outer := scope
	if outer.alias == "" {
		outer.alias = scope.meta.Name
	}
	sqlText := "EXISTS (SELECT 1 FROM " + s.ident(target.Name) + " " + s.ident(inner.alias) +
		" WHERE " + s.column(inner, targetField) + " = " + s.column(outer, ownerField)
	for _, child := range expr.Children {
		sqlText += " AND " + s.renderExpr(inner, child, args)
	}
	if deleted, tagged := lifecycle.Deleted(target); tagged {
		sqlText += " AND " + s.column(inner, deleted.Name) + " IS NULL"
	}
	return sqlText + ")"
}
