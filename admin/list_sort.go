package admin

import (
	"maps"
	"net/url"
	"slices"
	"strings"
)

// sortParam is the changelist query parameter that carries a Column sort:
// a Sortable field name, prefixed with "-" for descending.
const sortParam = "o"

// columnSort is the operator's Column sort for one changelist URL. The zero
// value means none was chosen.
type columnSort struct {
	Field string
	Desc  bool
}

// parseColumnSort reads raw, the "o" query value, against the model's
// Sortable fields. Anything else (empty, unknown, not sortable, a doubled
// "-") is no Column sort, so a stale or edited link falls back to the
// Default ordering instead of failing.
func parseColumnSort(raw string, sortable []string) columnSort {
	name := strings.TrimPrefix(raw, "-")
	if name == "" || !slices.Contains(sortable, name) {
		return columnSort{}
	}
	return columnSort{Field: name, Desc: name != raw}
}

func (s columnSort) chosen() bool { return s.Field != "" }

// term is the sort as a db.Query.OrderBy entry, and as its "o" value.
func (s columnSort) term() string {
	if s.Desc {
		return "-" + s.Field
	}
	return s.Field
}

// formValue is the "o" value a GET form carries, or empty when no Column sort
// is chosen.
func (s columnSort) formValue() string {
	if !s.chosen() {
		return ""
	}
	return s.term()
}

// withParam returns a copy of params that carries this Column sort as "o".
// With no Column sort chosen, the copy has no "o" at all.
func (s columnSort) withParam(params url.Values) url.Values {
	next := make(url.Values, len(params)+1)
	maps.Copy(next, params)
	next.Del(sortParam)
	if s.chosen() {
		next.Set(sortParam, s.term())
	}
	return next
}

// isCanonicalSort reports whether raw is exactly the "o" value of a valid
// Column sort, so a return link can keep it without echoing anything else.
func isCanonicalSort(raw string, sortable []string) bool {
	sort := parseColumnSort(raw, sortable)
	return sort.chosen() && sort.term() == raw
}

// listOrder is the changelist's full order: the Column sort, when one was
// chosen, then the Default ordering without the sorted field, then the
// primary key.
func listOrder(sort columnSort, ordering []string, pk string) []string {
	if !sort.chosen() {
		return stableOrder(ordering, pk)
	}
	order := []string{sort.term()}
	for _, name := range ordering {
		if strings.TrimPrefix(name, "-") != sort.Field {
			order = append(order, name)
		}
	}
	return stableOrder(order, pk)
}

// withSortLinks returns a copy of columns where each Sortable column links to
// its sort. The active column links to the opposite direction and carries its
// aria-sort state; the others link ascending. Each link keeps state (the
// search, filters and trash view, never a page) and sets the new sort.
func withSortLinks(columns []listColumn, names, sortable []string, sort columnSort, basePath string, state url.Values) []listColumn {
	out := make([]listColumn, len(columns))
	for i, column := range columns {
		name := names[i]
		if slices.Contains(sortable, name) {
			next := columnSort{Field: name}
			if sort.Field == name {
				next.Desc = !sort.Desc
				column.AriaSort = "ascending"
				if sort.Desc {
					column.AriaSort = "descending"
				}
			}
			column.SortHref = changelistHref(basePath, next.withParam(state))
		}
		out[i] = column
	}
	return out
}
