package admin

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/adminregistry"
	"github.com/angvp/tango/model"
)

func listView(store *db.Store, models *model.Registry, adminReg *adminregistry.Registry, registration ModelRegistration, nav []navItem, brand Branding) tango.View {
	meta := registration.Model
	basePath := "/admin/" + db.ColumnName(meta.Name) + "/"

	return func(ctx *tango.Context) error {
		if ctx.Request().Method != http.MethodGet {
			return methodNotAllowed(ctx)
		}

		page := parsePage(ctx.Query("page"))
		q := ctx.Query("q")
		pk, err := primaryKeyField(meta)
		if err != nil {
			return err
		}
		sort := parseColumnSort(ctx.Query(sortParam), registration.Options.Sortable)
		query := db.Query{OrderBy: listOrder(sort, registration.Options.Ordering, pk.Name)}
		_, softDeletes := deletedFieldOf(meta)
		trash := softDeletes && ctx.Query(trashParam) == "1"
		if trash {
			query.Deleted = db.OnlyDeleted
		}
		if q != "" {
			for _, field := range registration.Options.Search {
				query.Any = append(query.Any, db.Condition{Field: field, Op: db.OpLike, Value: "%" + q + "%"})
			}
		}
		filters, err := resolveListFilters(ctx.Context(), store, models, adminReg, meta, registration.Options, ctx.Query)
		if err != nil {
			return err
		}
		query.Where = filters.Where

		// Count first so an out-of-range page is clamped to the last page
		// before any rows are fetched; rows and pager then describe the
		// same page.
		total, err := store.Count(ctx.Context(), meta, query)
		if err != nil {
			return err
		}
		totalPages := (total + pageSize - 1) / pageSize
		if totalPages < 1 {
			totalPages = 1
		}
		if page > totalPages {
			page = totalPages
		}
		// Fetch one extra row beyond the page size so HasNext reflects
		// whether a next page actually has rows, rather than assuming one
		// exists whenever this page happens to be exactly full.
		query.Limit = pageSize + 1
		query.Offset = (page - 1) * pageSize

		sliceType := reflect.SliceOf(meta.Type)
		destPtr := reflect.New(sliceType)

		if err := store.List(ctx.Context(), meta, query, destPtr.Interface()); err != nil {
			return err
		}

		// state is everything the operator has chosen except the sort and the
		// page. Sort links, the trash toggle and the search form build on it.
		state := listParams(q, filters.Params)
		clearSearch, clearFilters := filters.Params, listParams(q, nil)
		if trash {
			state = withTrash(state)
			clearSearch = withTrash(clearSearch)
			clearFilters = withTrash(clearFilters)
		}
		columns := withSortLinks(listColumns(meta, registration.Options), registration.Options.ListDisplay, registration.Options.Sortable, sort, basePath, state)
		rows, err := buildRows(ctx.Context(), store, models, adminReg, destPtr.Elem(), meta, registration.Options, columns)
		if err != nil {
			return err
		}

		hasNext := len(rows) > pageSize
		if hasNext {
			rows = rows[:pageSize]
		}
		pageStart := (page - 1) * pageSize

		// params is the page-to-page state: the sort, then the pager, Back and
		// bulk-delete return links all keep it.
		params := sort.withParam(state)

		returnTo := basePath + pageHref(params, page)
		themeReturn := changelistHref(basePath, params)
		if page > 1 {
			themeReturn = returnTo
		}
		data := listPageData{
			chrome:           chrome{Nav: nav, Active: meta.Name, Brand: brand}.withContext(ctx.Context()).withPageTitle(capitalizeFirst(pluralNoun(meta, registration.Options))).withReturnTo(themeReturn),
			Heading:          capitalizeFirst(pluralNoun(meta, registration.Options)),
			Singular:         displayNoun(meta, registration.Options),
			Plural:           pluralNoun(meta, registration.Options),
			BasePath:         basePath,
			Columns:          columns,
			Compact:          densityFromRequest(ctx.Request()) == densityCompact,
			DensityPath:      densityBasePath,
			Rows:             rows,
			SearchQuery:      q,
			SortValue:        sort.formValue(),
			ClearSearchHref:  changelistHref(basePath, sort.withParam(clearSearch)),
			Filters:          filters.Controls,
			HasLookupFilter:  hasLookupFilter(filters.Controls),
			AppliedFilters:   appliedFilterSummary(filters.Controls),
			ClearFiltersHref: changelistHref(basePath, sort.withParam(clearFilters)),
			ResultFirst:      pageStart + 1,
			ResultLast:       pageStart + len(rows),
			Criteria:         hasCriteria(q, filters),
			FilterActive:     len(filters.Params) > 0,
			Empty:            len(rows) == 0,
			TotalPages:       totalPages,
			TotalCount:       total,
			PageLinks:        withPageHrefs(paginationLinks(page, totalPages), params),
			HasPrev:          page > 1,
			PrevHref:         pageHref(params, page-1),
			HasNext:          hasNext,
			NextHref:         pageHref(params, page+1),
			BulkDelete:       registration.Options.BulkDelete && !trash,
			HasTrash:         softDeletes,
			Trash:            trash,
			TrashHref:        changelistHref(basePath, sort.withParam(url.Values{trashParam: {"1"}})),
			BackHref:         changelistHref(basePath, sort.withParam(nil)),
			ReturnTo:         returnTo,
		}

		return render(ctx, http.StatusOK, listTemplate, data)
	}
}

func buildRows(ctx context.Context, store *db.Store, models *model.Registry, adminReg *adminregistry.Registry, sliceValue reflect.Value, meta model.ModelMeta, opts adminregistry.Options, columns []listColumn) ([]listRow, error) {
	pkField, err := primaryKeyField(meta)
	if err != nil {
		return nil, err
	}

	cells := newListRenderer(ctx, store, models, adminReg, meta, opts).preloadLabels(sliceValue)
	rows := make([]listRow, 0, sliceValue.Len())
	for i := 0; i < sliceValue.Len(); i++ {
		elem := sliceValue.Index(i)
		row := listRow{
			PK:    fmt.Sprint(elem.FieldByName(pkField.Name).Interface()),
			Cells: make([]listCell, len(opts.ListDisplay)),
		}
		for j, column := range opts.ListDisplay {
			row.Cells[j] = cells.cell(elem, column)
			row.Cells[j].Label = columns[j].Label
			row.Cells[j].Numeric = columns[j].Numeric
		}
		first := ""
		if len(row.Cells) > 0 {
			first = row.Cells[0].Text
		}
		row.Identity = identityText(row.PK, first)
		rows = append(rows, row)
	}

	return rows, nil
}

func parsePage(raw string) int {
	page, err := strconv.Atoi(raw)
	if err != nil || page < 1 {
		return 1
	}
	return page
}

// pageLink is one entry in a rendered pagination control: either a page
// number (selectable, possibly the current page) or an ellipsis marker.
type pageLink struct {
	Number   int
	Current  bool
	Ellipsis bool
	Href     string
}

// Pagination truncation constants: three page links on each side of the
// current page and two at each end, producing a
// "1 2 … 7 8 9 10 11 12 13 … 19 20" shape for long page ranges.
const (
	paginationOnEachSide = 3
	paginationOnEnds     = 2
)

// paginationLinks builds the truncated page list for a
// paginator with totalPages pages, currently on page current.
func paginationLinks(current, totalPages int) []pageLink {
	if totalPages <= 1 {
		return nil
	}

	if totalPages <= (paginationOnEachSide+paginationOnEnds)*2 {
		links := make([]pageLink, totalPages)
		for i := range links {
			links[i] = pageLink{Number: i + 1, Current: i+1 == current}
		}
		return links
	}

	var numbers []int
	appendRange := func(from, to int) {
		for i := from; i <= to; i++ {
			numbers = append(numbers, i)
		}
	}

	if current > (1+paginationOnEachSide+paginationOnEnds)+1 {
		appendRange(1, paginationOnEnds)
		numbers = append(numbers, 0)
		appendRange(current-paginationOnEachSide, current)
	} else {
		appendRange(1, current)
	}

	if current < (totalPages-paginationOnEachSide-paginationOnEnds)-1 {
		appendRange(current+1, current+paginationOnEachSide)
		numbers = append(numbers, 0)
		appendRange(totalPages-paginationOnEnds+1, totalPages)
	} else {
		appendRange(current+1, totalPages)
	}

	links := make([]pageLink, len(numbers))
	for i, n := range numbers {
		if n == 0 {
			links[i] = pageLink{Ellipsis: true}
			continue
		}
		links[i] = pageLink{Number: n, Current: n == current}
	}
	return links
}

// withTrash returns a copy of params that also asks for the trash.
func withTrash(params url.Values) url.Values {
	copied := make(url.Values, len(params)+1)
	maps.Copy(copied, params)
	copied.Set(trashParam, "1")
	return copied
}

// stableOrder is ordering with the primary key appended unless ordering
// already names it, so rows that tie on ordering always come back in the same
// order and LIMIT/OFFSET pages neither repeat nor skip a row.
func stableOrder(ordering []string, pk string) []string {
	order := append([]string(nil), ordering...)
	for _, name := range order {
		if strings.TrimPrefix(name, "-") == pk {
			return order
		}
	}
	return append(order, pk)
}
