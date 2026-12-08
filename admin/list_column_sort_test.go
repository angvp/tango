package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/internal/querycount"
)

const (
	sortNameHref      = `href="/admin/crud_product/?o=Name"`
	sortPriceHref     = `href="/admin/crud_product/?o=Price"`
	sortPriceDescHref = `href="/admin/crud_product/?o=-Price"`
)

// sortableProducts is a product changelist whose Name and Price headers sort.
func sortableProducts(ordering ...string) admin.Options {
	return admin.Options{
		ListDisplay: []string{"Name", "Price"},
		Sortable:    []string{"Name", "Price"},
		Ordering:    ordering,
	}
}

// seedSortProducts adds three products whose name order and price order
// differ, so a test can tell which column sorted the page.
func seedSortProducts(t *testing.T, handler http.Handler, seed func(string, float64)) {
	t.Helper()
	seed("Bravo", 10.00)
	seed("Charlie", 30.00)
	seed("Alpha", 20.00)
}

// headerCell returns the <th> of the changelist header whose text holds label.
func headerCell(t *testing.T, body, label string) string {
	t.Helper()
	head, _, found := strings.Cut(body, "</thead>")
	if !found {
		t.Fatalf("no </thead> in body:\n%s", body)
	}
	for _, cell := range strings.Split(head, "<th")[1:] {
		cell, _, _ = strings.Cut(cell, "</th>")
		if strings.Contains(cell, ">"+label+"<") {
			return "<th" + cell + "</th>"
		}
	}
	t.Fatalf("no header cell %q in:\n%s", label, head)
	return ""
}

func TestColumnSortOrdersRowsByTheChosenColumn(t *testing.T) {
	cases := []struct {
		query string
		order []string
	}{
		{query: "?o=Price", order: []string{"Bravo", "Alpha", "Charlie"}},
		{query: "?o=-Price", order: []string{"Charlie", "Alpha", "Bravo"}},
		{query: "?o=Name", order: []string{"Alpha", "Bravo", "Charlie"}},
		{query: "?o=-Name", order: []string{"Charlie", "Bravo", "Alpha"}},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			handler, sqlDB := buildProductAdminWithOptions(t, sortableProducts())
			seedSortProducts(t, handler, func(name string, price float64) { seedProduct(t, sqlDB, name, price) })

			response := doRequest(t, handler, http.MethodGet, crudBasePath+tc.query, nil)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", response.Code)
			}
			_, rows, _ := strings.Cut(response.Body.String(), "</thead>")
			assertOrder(t, rows, tc.order...)
		})
	}
}

func TestColumnSortHeaderLinksAndAriaSort(t *testing.T) {
	handler, sqlDB := buildProductAdminWithOptions(t, sortableProducts())
	seedProduct(t, sqlDB, "Alpha", 10.00)

	t.Run("no sort chosen: every sortable header links ascending, none is marked", func(t *testing.T) {
		body := doRequest(t, handler, http.MethodGet, crudBasePath, nil).Body.String()
		for label, href := range map[string]string{"Name": sortNameHref, "Price": sortPriceHref} {
			cell := headerCell(t, body, label)
			if !strings.Contains(cell, href) {
				t.Errorf("%s header = %s, want link %s", label, cell, href)
			}
			if strings.Contains(cell, "aria-sort") {
				t.Errorf("%s header = %s, want no aria-sort without a Column sort", label, cell)
			}
		}
	})

	t.Run("ascending sort: active header is ascending and links descending", func(t *testing.T) {
		body := doRequest(t, handler, http.MethodGet, crudBasePath+"?o=Price", nil).Body.String()
		price := headerCell(t, body, "Price")
		if !strings.Contains(price, `aria-sort="ascending"`) || !strings.Contains(price, sortPriceDescHref) {
			t.Errorf("Price header = %s, want aria-sort ascending and link %s", price, sortPriceDescHref)
		}
		if name := headerCell(t, body, "Name"); strings.Contains(name, "aria-sort") || !strings.Contains(name, sortNameHref) {
			t.Errorf("Name header = %s, want no aria-sort and link %s", name, sortNameHref)
		}
	})

	t.Run("descending sort: active header is descending and links ascending", func(t *testing.T) {
		body := doRequest(t, handler, http.MethodGet, crudBasePath+"?o=-Price", nil).Body.String()
		price := headerCell(t, body, "Price")
		if !strings.Contains(price, `aria-sort="descending"`) || !strings.Contains(price, sortPriceHref) {
			t.Errorf("Price header = %s, want aria-sort descending and link %s", price, sortPriceHref)
		}
	})
}

func TestColumnSortComesBeforeOrderingAndThePrimaryKey(t *testing.T) {
	cases := []struct {
		name     string
		ordering []string
		query    string
		want     string
	}{
		{name: "sort, then Ordering, then key", ordering: []string{"Name"}, query: "?o=-Price", want: "price DESC, name ASC, id ASC"},
		{name: "Ordering on the sorted field is not repeated", ordering: []string{"-Price"}, query: "?o=Price", want: "price ASC, id ASC"},
		{name: "no Ordering: sort, then key", query: "?o=Name", want: "name ASC, id ASC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			counter := querycount.Attach(t)
			handler, sqlDB := buildProductAdminWithOptions(t, sortableProducts(tc.ordering...))
			seedProduct(t, sqlDB, "Alpha", 10.00)

			if got := changelistOrderBy(t, counter, handler, crudBasePath+tc.query); got != tc.want {
				t.Fatalf("ORDER BY = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestColumnSortIgnoresAnInvalidChoice(t *testing.T) {
	options := sortableProducts("-Price")
	options.ListDisplay = append(options.ListDisplay, "Badge")
	options.Display = map[string]admin.DisplayFunc{"Badge": func(context.Context, any) admin.Display { return admin.Display{Text: "b"} }}
	options.Labels = map[string]string{"Badge": "Badge"}
	for _, query := range []string{"?o=Missing", "?o=-Missing", "?o=ID", "?o=Badge", "?o=-", "?o=", "?o=--Price", "?o=price"} {
		t.Run(query, func(t *testing.T) {
			counter := querycount.Attach(t)
			handler, sqlDB := buildProductAdminWithOptions(t, options)
			seedProduct(t, sqlDB, "Alpha", 10.00)

			if got := changelistOrderBy(t, counter, handler, crudBasePath+query); got != "price DESC, id ASC" {
				t.Fatalf("ORDER BY = %q, want the Default ordering %q", got, "price DESC, id ASC")
			}
		})
	}
}

func TestColumnSortByStoredValueWhenDisplayRewritesTheCell(t *testing.T) {
	options := sortableProducts()
	options.Display = map[string]admin.DisplayFunc{"Price": func(_ context.Context, row any) admin.Display {
		return admin.Display{Text: fmt.Sprintf("cost-%v", row)}
	}}
	handler, sqlDB := buildProductAdminWithOptions(t, options)
	seedSortProducts(t, handler, func(name string, price float64) { seedProduct(t, sqlDB, name, price) })

	_, rows, _ := strings.Cut(doRequest(t, handler, http.MethodGet, crudBasePath+"?o=Price", nil).Body.String(), "</thead>")
	assertOrder(t, rows, "Bravo", "Alpha", "Charlie")
}

func TestChangelistWithoutSortableKeepsPlainHeaders(t *testing.T) {
	handler, sqlDB := buildProductAdminWithOptions(t, admin.Options{ListDisplay: []string{"Name", "Price"}})
	seedProduct(t, sqlDB, "Alpha", 10.00)

	body := doRequest(t, handler, http.MethodGet, crudBasePath+"?o=Price", nil).Body.String()
	for _, want := range []string{`<th scope="col">Name</th>`, `<th scope="col" class="cell-num">Price</th>`} {
		if !strings.Contains(body, want) {
			t.Errorf("want unchanged header %s in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "?o=") || strings.Contains(body, "aria-sort") {
		t.Errorf("a changelist without Sortable has a sort link or aria-sort:\n%s", body)
	}
}
