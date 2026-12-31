package db

import (
	"reflect"
	"strings"
)

// Contains returns a leaf matching rows whose string field holds text
// anywhere, ignoring case. text is literal, so % and _ match themselves, and
// it is one phrase. An empty text matches every row whose field is not NULL,
// which lets a blank search box show the whole list.
//
// Accents count on every database. SQLite ignores case in unaccented letters
// only.
func Contains(field, text string) Expr { return Cond(field, OpContains, text) }

// StartsWith returns a leaf matching rows whose string field begins with
// text, which is read as Contains reads it.
func StartsWith(field, text string) Expr { return Cond(field, OpStartsWith, text) }

// EndsWith returns a leaf matching rows whose string field ends with text,
// which is read as Contains reads it.
func EndsWith(field, text string) Expr { return Cond(field, OpEndsWith, text) }

// likeEscaper makes a text literal inside a LIKE pattern. The escape character
// is "!" because a backslash is already special in MySQL string literals.
var likeEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// isLiteralTextOp reports whether op searches for a text as it was written.
func isLiteralTextOp(op Op) bool {
	return op == OpContains || op == OpStartsWith || op == OpEndsWith
}

// isTextOp reports whether op takes string fields only.
func isTextOp(op Op) bool { return op == OpLike || isLiteralTextOp(op) }

// renderLiteralText renders a validated OpContains, OpStartsWith or OpEndsWith
// condition.
func (s *Store) renderLiteralText(scope queryScope, condition Condition, args *[]any) string {
	// Reflect, because the value may be of a named string type.
	pattern := likeEscaper.Replace(reflect.ValueOf(condition.Value).String())
	if condition.Op != OpStartsWith {
		pattern = "%" + pattern
	}
	if condition.Op != OpEndsWith {
		pattern += "%"
	}
	clause := s.column(scope, condition.Field) + s.dialect.ignoreCaseLike(placeholder(s.dialect, len(*args)+1)) + " ESCAPE '!'"
	*args = append(*args, pattern)
	return clause
}

// ignoreCaseLike renders a LIKE against pattern that ignores case.
func (d Dialect) ignoreCaseLike(pattern string) string {
	switch d {
	case SQLite:
		return " LIKE " + pattern
	case Postgres:
		return " ILIKE " + pattern
	case MySQL:
		// The tables are utf8mb4_bin, which compares case exactly. This
		// collation ignores case and still tells accents apart.
		return " LIKE " + pattern + " COLLATE utf8mb4_0900_as_ci"
	}
	panic(unsupportedDialect(d))
}
