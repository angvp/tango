package db

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/angvp/tango/internal/modelmeta"
	"github.com/angvp/tango/model"
)

// whereClause validates query's Where, Any and Filter against meta and
// renders them as one WHERE clause: (Where-AND) AND (Any-OR) AND (Filter),
// each part only when present, with placeholders numbered in that order. It
// never modifies query. List, Count and every later read share it.
func (s *Store) whereClause(meta model.ModelMeta, query Query) (string, []any, error) {
	for _, group := range [][]Condition{query.Where, query.Any} {
		for _, condition := range group {
			if _, err := validateCondition(meta, condition, "Where "); err != nil {
				return "", nil, legacyQueryError(meta, condition.Field, err)
			}
		}
	}
	if query.Filter != nil {
		if err := s.validateFilter(meta, *query.Filter); err != nil {
			return "", nil, err
		}
	}

	scope := queryScope{meta: meta}
	var groups []string
	var args []any
	for _, conditions := range []struct {
		items []Condition
		join  string
	}{{query.Where, " AND "}, {query.Any, " OR "}} {
		if len(conditions.items) == 0 {
			continue
		}
		clauses := make([]string, len(conditions.items))
		for i, condition := range conditions.items {
			clauses[i] = s.renderCondition(scope, condition, &args)
		}
		groups = append(groups, "("+strings.Join(clauses, conditions.join)+")")
	}
	if query.Filter != nil {
		groups = append(groups, s.renderFilter(scope, *query.Filter, &args))
	}
	if len(args) > MaxQueryArgs {
		return "", nil, &QueryLimitError{Limit: limitBindValues, Max: MaxQueryArgs, Got: len(args)}
	}
	deletedGroup, err := s.deletedPredicate(meta, query.Deleted)
	if err != nil {
		return "", nil, err
	}
	if deletedGroup != "" {
		groups = append(groups, deletedGroup)
	}
	if len(groups) == 0 {
		return "", nil, nil
	}
	return " WHERE " + strings.Join(groups, " AND "), args, nil
}

// renderCondition renders one validated condition, appending its bind
// argument to args.
func (s *Store) renderCondition(scope queryScope, condition Condition, args *[]any) string {
	if condition.Op == OpIn {
		return s.renderIn(scope, condition, args)
	}
	if isLiteralTextOp(condition.Op) {
		return s.renderLiteralText(scope, condition, args)
	}
	if isNullOp(condition.Op) {
		return s.column(scope, condition.Field) + " " + string(condition.Op)
	}
	clause := s.column(scope, condition.Field) + " " + string(condition.Op) + " " + placeholder(s.dialect, len(*args)+1)
	*args = append(*args, argumentValue(s.dialect, condition.Value))
	return clause
}

// renderFilter renders a validated Filter tree as one parenthesized
// expression.
func (s *Store) renderFilter(scope queryScope, expr Expr, args *[]any) string {
	rendered := s.renderExpr(scope, expr, args)
	if expr.Op == ExprCond || expr.Op == ExprNot {
		return "(" + rendered + ")"
	}
	return rendered
}

func (s *Store) renderExpr(scope queryScope, expr Expr, args *[]any) string {
	switch expr.Op {
	case ExprCond:
		return s.renderCondition(scope, expr.Cond, args)
	case ExprNot:
		return "NOT (" + s.renderExpr(scope, expr.Children[0], args) + ")"
	case ExprHas:
		return s.renderHas(scope, expr, args)
	}
	join := " AND "
	if expr.Op == ExprOr {
		join = " OR "
	}
	parts := make([]string, len(expr.Children))
	for i, child := range expr.Children {
		parts[i] = s.renderExpr(scope, child, args)
	}
	return "(" + strings.Join(parts, join) + ")"
}

// validateFilter checks the shape limits first (so a hostile or cyclic tree
// is refused without being walked in full), then the structure and every leaf.
func (s *Store) validateFilter(meta model.ModelMeta, root Expr) error {
	nodes := 0
	if err := checkFilterLimits(root, 1, &nodes); err != nil {
		return err
	}
	return s.checkFilterNode(meta, root, 0)
}

// checkFilterLimits stops at the first node or level over the limit.
func checkFilterLimits(expr Expr, depth int, nodes *int) error {
	if depth > MaxFilterDepth {
		return &QueryLimitError{Limit: limitFilterDepth, Max: MaxFilterDepth, Got: depth}
	}
	*nodes++
	if *nodes > MaxFilterNodes {
		return &QueryLimitError{Limit: limitFilterNodes, Max: MaxFilterNodes, Got: *nodes}
	}
	for _, child := range expr.Children {
		if err := checkFilterLimits(child, depth+1, nodes); err != nil {
			return err
		}
	}
	return nil
}

// checkFilterNode checks one node and its children against meta. hasDepth is
// how many Has nodes enclose it.
func (s *Store) checkFilterNode(meta model.ModelMeta, expr Expr, hasDepth int) error {
	invalid := func(format string, args ...any) error {
		return &QueryError{Model: meta.Name, Reason: fmt.Sprintf(format, args...)}
	}
	if expr.Relation != "" && expr.Op != ExprHas {
		return invalid("%s node names relation %q; only Has takes one", expr.Op, expr.Relation)
	}
	switch expr.Op {
	case "":
		return invalid("expression has no operator")
	case ExprCond:
		if len(expr.Children) > 0 {
			return invalid("condition has children")
		}
		if _, err := validateCondition(meta, expr.Cond, ""); err != nil {
			if limit := (*QueryLimitError)(nil); errors.As(err, &limit) {
				return err
			}
			return &QueryError{Model: meta.Name, Field: expr.Cond.Field, Reason: err.Error()}
		}
		return nil
	case ExprAnd, ExprOr, ExprNot, ExprHas:
		if expr.Cond.Field != "" || expr.Cond.Op != "" || expr.Cond.Value != nil {
			return invalid("%s group carries a condition", expr.Op)
		}
		if expr.Op == ExprHas {
			return s.checkHasNode(meta, expr, hasDepth)
		}
		if expr.Op == ExprNot && len(expr.Children) != 1 {
			return invalid("NOT needs exactly one child, got %d", len(expr.Children))
		}
		if len(expr.Children) == 0 {
			return invalid("%s group has no children", expr.Op)
		}
		for _, child := range expr.Children {
			if err := s.checkFilterNode(meta, child, hasDepth); err != nil {
				return err
			}
		}
		return nil
	}
	return invalid("unknown expression operator %q", string(expr.Op))
}

// legacyQueryError wraps a Where or Any validation error so it matches
// ErrInvalidQuery while keeping its text exactly as it always read.
func legacyQueryError(meta model.ModelMeta, field string, err error) error {
	if limit := (*QueryLimitError)(nil); errors.As(err, &limit) {
		return err
	}
	return &QueryError{Model: meta.Name, Field: field, text: err.Error(), Reason: err.Error()}
}

// validateCondition checks condition against meta. label is "Where " for
// the Where and Any lists, whose messages predate Filter, and "" for Filter
// leaves.
func validateCondition(meta model.ModelMeta, condition Condition, label string) (model.FieldMeta, error) {
	field, ok := modelmeta.Field(meta, condition.Field)
	if !ok {
		return field, conditionError(label, "unknown %sfield %q for model %s", label, condition.Field, meta.Name)
	}
	return validateKnownCondition(field, condition, label)
}

// conditionError formats a condition problem. Where and Any messages keep the
// "tango db: " prefix they always had; a Filter leaf's reason is wrapped by
// QueryError, which adds its own.
func conditionError(label, format string, args ...any) error {
	if label != "" {
		format = "tango db: " + format
	}
	return fmt.Errorf(format, args...)
}

// isNullOp reports whether op tests for NULL and so has no bind argument.
func isNullOp(op Op) bool { return op == OpIsNull || op == OpIsNotNull }

func validateKnownCondition(field model.FieldMeta, condition Condition, label string) (model.FieldMeta, error) {
	fail := func(format string, args ...any) error { return conditionError(label, format, args...) }

	switch condition.Op {
	case OpEq, OpNe, OpGt, OpGte, OpLt, OpLte, OpLike, OpContains, OpStartsWith, OpEndsWith:
	case OpIn:
		return field, validateIn(field, condition, label)
	case OpIsNull, OpIsNotNull:
		if condition.Value != nil {
			return field, fail("operator %q takes no value (field %q)", condition.Op, field.Name)
		}
		return field, nil
	default:
		return field, fail("unsupported %soperator %q", label, condition.Op)
	}

	fieldKind := field.Type.Kind()
	if isTextOp(condition.Op) && fieldKind != reflect.String {
		return field, fail("%soperator %q is only supported for string fields, got %q", label, condition.Op, field.Name)
	}
	if condition.Op != OpEq && condition.Op != OpNe && !isTextOp(condition.Op) && !isCalendarType(field.Type) && field.Type != decimalType {
		switch fieldKind {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64:
		default:
			return field, fail("%soperator %q is not supported for field %q of kind %s", label, condition.Op, field.Name, fieldKind)
		}
	}

	if condition.Value == nil {
		if label == "" {
			return field, fail("operator %q needs a value (field %q)", condition.Op, field.Name)
		}
		return field, fail("nil Where value for field %q is not supported", field.Name)
	}
	valueType := reflect.TypeOf(condition.Value)
	if valueType.Kind() != fieldKind || (fieldKind == reflect.Struct && valueType != field.Type) {
		return field, fail("%svalue for field %q has type %s, want %s", label, field.Name, valueType, field.Type)
	}
	return field, rejectZeroQueryValue(field, condition.Value, label)
}

// selectSQL builds the SELECT statement and bind arguments for query. List,
// First and every other row read go through it, so they validate and render
// identically.
func (s *Store) selectSQL(meta model.ModelMeta, query Query) (string, []any, error) {
	columns := make([]string, len(meta.Fields))
	for i, field := range meta.Fields {
		columns[i] = s.ident(field.Name)
	}

	sqlQuery := fmt.Sprintf("SELECT %s FROM %s", strings.Join(columns, ", "), s.ident(meta.Name))
	whereSQL, args, err := s.whereClause(meta, query)
	if err != nil {
		return "", nil, err
	}
	sqlQuery += whereSQL

	if len(query.OrderBy) > 0 {
		orderClauses := make([]string, len(query.OrderBy))
		for i, entry := range query.OrderBy {
			fieldName := entry
			direction := "ASC"
			if strings.HasPrefix(entry, "-") {
				fieldName = entry[1:]
				direction = "DESC"
			}

			if _, ok := modelmeta.Field(meta, fieldName); !ok {
				return "", nil, legacyQueryError(meta, fieldName, fmt.Errorf("tango db: unknown OrderBy field %q for model %s", fieldName, meta.Name))
			}

			orderClauses[i] = s.ident(fieldName) + " " + direction
		}
		sqlQuery += " ORDER BY " + strings.Join(orderClauses, ", ")
	}

	if query.Limit > 0 {
		sqlQuery += fmt.Sprintf(" LIMIT %d", query.Limit)
	} else if query.Offset > 0 && s.dialect.offsetNeedsLimit() {
		// SQLite and MySQL refuse OFFSET without LIMIT.
		sqlQuery += " LIMIT " + s.dialect.noLimit()
	}
	if query.Offset > 0 {
		sqlQuery += fmt.Sprintf(" OFFSET %d", query.Offset)
	}

	return sqlQuery, args, nil
}
