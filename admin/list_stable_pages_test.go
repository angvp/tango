package admin_test

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/internal/querycount"
)

// changelistOrderBy loads the product changelist at path and returns the ORDER
// BY clause of the statement that fetched its rows, with identifier quoting
// removed so the clause reads the same on every dialect.
func changelistOrderBy(t *testing.T, counter *querycount.Counter, handler http.Handler, path string) string {
	t.Helper()
	counter.Reset()
	response := doRequest(t, handler, http.MethodGet, path, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("changelist status = %d, want 200", response.Code)
	}
	unquote := strings.NewReplacer(`"`, "", "`", "")
	for _, statement := range counter.Statements() {
		plain := unquote.Replace(statement)
		if !strings.Contains(plain, "FROM crud_product") || !strings.Contains(plain, "LIMIT") {
			continue
		}
		_, after, found := strings.Cut(plain, "ORDER BY ")
		if !found {
			return ""
		}
		clause, _, _ := strings.Cut(after, " LIMIT")
		return clause
	}
	t.Fatalf("no row-fetching statement for crud_product among %q", counter.Statements())
	return ""
}

// TestChangelistBreaksTiesByPrimaryKey covers the order every changelist page
// is fetched in: the Default ordering, then the primary key, so a page never
// depends on the order the database happens to return rows in.
func TestChangelistBreaksTiesByPrimaryKey(t *testing.T) {
	cases := []struct {
		name     string
		ordering []string
		want     string
	}{
		{name: "no Ordering orders by the primary key", want: "id ASC"},
		{name: "a non-unique Ordering is followed by the primary key", ordering: []string{"Price"}, want: "price ASC, id ASC"},
		{name: "a descending Ordering is followed by the primary key", ordering: []string{"-Price"}, want: "price DESC, id ASC"},
		{name: "an Ordering on the primary key is not repeated", ordering: []string{"-ID"}, want: "id DESC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			counter := querycount.Attach(t)
			handler, sqlDB := buildProductAdminWithOptions(t, admin.Options{
				ListDisplay: []string{"Name", "Price"},
				Ordering:    tc.ordering,
			})
			seedProduct(t, sqlDB, "Alpha", 10.00)

			if got := changelistOrderBy(t, counter, handler, crudBasePath); got != tc.want {
				t.Fatalf("ORDER BY = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestChangelistPagesShowEveryRowOnce walks every page of a changelist whose
// Default ordering is all ties and checks each row appears on exactly one page.
func TestChangelistPagesShowEveryRowOnce(t *testing.T) {
	handler, sqlDB := buildProductAdminWithOptions(t, admin.Options{
		ListDisplay: []string{"Name", "Price"},
		Ordering:    []string{"Price"},
	})
	const rows = 30
	for i := rows; i >= 1; i-- {
		seedProduct(t, sqlDB, fmt.Sprintf("Row-%02d", i), 5.00)
	}

	name := regexp.MustCompile(`Row-\d\d`)
	seen := map[string]int{}
	for page := 1; page <= 2; page++ {
		response := doRequest(t, handler, http.MethodGet, fmt.Sprintf("%s?page=%d", crudBasePath, page), nil)
		if response.Code != http.StatusOK {
			t.Fatalf("page %d status = %d, want 200", page, response.Code)
		}
		onPage := map[string]bool{}
		for _, match := range name.FindAllString(response.Body.String(), -1) {
			onPage[match] = true
		}
		for match := range onPage {
			seen[match]++
		}
	}
	for i := 1; i <= rows; i++ {
		row := fmt.Sprintf("Row-%02d", i)
		if seen[row] != 1 {
			t.Errorf("%s appears on %d pages, want exactly 1", row, seen[row])
		}
	}
}
