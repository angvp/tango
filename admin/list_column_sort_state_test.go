package admin_test

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

// stateBookOptions is a book changelist sortable by Title, searchable by
// Title, filterable by Published, with bulk delete on.
func stateBookOptions() admin.Options {
	return admin.Options{
		ListDisplay: []string{"Title", "Published", "AuthorID"},
		Search:      []string{"Title"},
		Ordering:    []string{"Title"},
		Sortable:    []string{"Title"},
		Filters:     []string{"Published", "AuthorID"},
		BulkDelete:  true,
	}
}

// seedStateBooks adds 26 published "Item NN" books, which fill two pages,
// and one unpublished book that the published filter hides.
func seedStateBooks(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	author := seedFilterAuthor(t, sqlDB, "Ada")
	for i := 1; i <= 26; i++ {
		seedBook(t, sqlDB, fmt.Sprintf("Item %02d", i), true, author)
	}
	seedBook(t, sqlDB, "Item draft", false, author)
}

// htmlAttr escapes a raw href the way html/template prints it in an attribute.
func htmlAttr(raw string) string {
	return strings.ReplaceAll(raw, "&", "&amp;")
}

// rowsOf returns the changelist body after its header.
func rowsOf(t *testing.T, body string) string {
	t.Helper()
	_, rows, found := strings.Cut(body, "</thead>")
	if !found {
		t.Fatalf("no </thead> in body:\n%s", body)
	}
	return rows
}

func TestSortLinksKeepSearchFiltersAndTrashButDropPage(t *testing.T) {
	handler, sqlDB := buildBookAdmin(t, stateBookOptions())
	seedStateBooks(t, sqlDB)

	body := doRequest(t, handler, http.MethodGet, flBookPath+"?filter_published=yes&o=Title&page=2&q=Item", nil).Body.String()
	title := headerCell(t, body, "Title")
	want := `href="` + htmlAttr(flBookPath+"?filter_published=yes&o=-Title&q=Item") + `"`
	if !strings.Contains(title, want) {
		t.Fatalf("Title header = %s, want link %s with no page", title, want)
	}
}

func TestSearchFormCarriesOnlyAValidSort(t *testing.T) {
	handler, sqlDB := buildBookAdmin(t, stateBookOptions())
	seedStateBooks(t, sqlDB)
	const hidden = `<input type="hidden" name="o" value="`

	cases := []struct {
		name  string
		query string
		want  string
	}{
		{name: "ascending sort", query: "?o=Title", want: hidden + `Title">`},
		{name: "descending sort", query: "?o=-Title", want: hidden + `-Title">`},
		{name: "invalid sort is not echoed", query: "?o=Bogus", want: ""},
		{name: "no sort", query: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := doRequest(t, handler, http.MethodGet, flBookPath+tc.query, nil).Body.String()
			if tc.want == "" {
				if strings.Contains(body, hidden) {
					t.Fatalf("search form should carry no sort for %q", tc.query)
				}
				return
			}
			if !strings.Contains(body, tc.want) {
				t.Fatalf("search form lacks %s", tc.want)
			}
		})
	}
}

func TestSearchFromASortedChangelistKeepsTheOrder(t *testing.T) {
	handler, sqlDB := buildBookAdmin(t, stateBookOptions())
	seedStateBooks(t, sqlDB)

	body := doRequest(t, handler, http.MethodGet, flBookPath+"?o=-Title&q=Item", nil).Body.String()
	assertOrder(t, rowsOf(t, body), "Item 26", "Item 25", "Item 24")
}

func TestPageLinksKeepTheSortAndSearch(t *testing.T) {
	handler, sqlDB := buildBookAdmin(t, stateBookOptions())
	seedStateBooks(t, sqlDB)

	body := doRequest(t, handler, http.MethodGet, flBookPath+"?filter_published=yes&o=-Title&q=Item", nil).Body.String()
	want := `href="` + htmlAttr("?filter_published=yes&o=-Title&page=2&q=Item") + `"`
	if !strings.Contains(body, want) {
		t.Fatalf("pager lacks next link %s", want)
	}
	assertOrder(t, rowsOf(t, body), "Item 26", "Item 25")
}

func TestClearLinksKeepTheSortButNotTheDroppedState(t *testing.T) {
	handler, sqlDB := buildBookAdmin(t, stateBookOptions())
	seedStateBooks(t, sqlDB)

	body := doRequest(t, handler, http.MethodGet, flBookPath+"?filter_published=yes&o=-Title&q=Item", nil).Body.String()
	cases := []struct {
		name string
		href string
	}{
		{name: "clear search keeps the filter and the sort", href: flBookPath + "?filter_published=yes&o=-Title"},
		{name: "clear filters keeps the search and the sort", href: flBookPath + "?o=-Title&q=Item"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if want := `href="` + htmlAttr(tc.href) + `"`; !strings.Contains(body, want) {
				t.Fatalf("list lacks %s", want)
			}
		})
	}
}

func TestInvalidSortIsNotCarriedForward(t *testing.T) {
	handler, sqlDB := buildBookAdmin(t, stateBookOptions())
	seedStateBooks(t, sqlDB)

	body := doRequest(t, handler, http.MethodGet, flBookPath+"?filter_published=yes&o=Bogus&q=Item", nil).Body.String()
	if strings.Contains(body, "Bogus") {
		t.Fatalf("invalid o must not be echoed into the page")
	}
	title := headerCell(t, body, "Title")
	want := `href="` + htmlAttr(flBookPath+"?filter_published=yes&o=Title&q=Item") + `"`
	if !strings.Contains(title, want) {
		t.Fatalf("Title header = %s, want link %s", title, want)
	}
}

func TestBulkDeleteReturnToKeepsTheSort(t *testing.T) {
	handler, sqlDB := buildBookAdmin(t, stateBookOptions())
	seedStateBooks(t, sqlDB)

	body := doRequest(t, handler, http.MethodGet, flBookPath+"?o=-Title&q=Item", nil).Body.String()
	if want := `name="return_to" value="` + htmlAttr("/admin/fl_book/?o=-Title&page=1&q=Item") + `"`; !strings.Contains(body, want) {
		t.Fatalf("list lacks %s", want)
	}

	t.Run("a valid sort is returned to", func(t *testing.T) {
		form := bulkForm(1, bookIDByTitle(t, sqlDB, "Item 26"))
		form.Set("return_to", "/admin/fl_book/?o=-Title&page=1&q=Item")
		response := doRequest(t, handler, http.MethodPost, flBookPath+"delete-selected/", form)
		if got, want := response.Header().Get("Location"), flBookPath+"?o=-Title&page=1&q=Item"; got != want {
			t.Fatalf("Location = %q, want %q", got, want)
		}
	})

	t.Run("an invalid sort falls back to the plain list", func(t *testing.T) {
		form := bulkForm(1, bookIDByTitle(t, sqlDB, "Item 25"))
		form.Set("return_to", "/admin/fl_book/?o=Bogus&page=1")
		response := doRequest(t, handler, http.MethodPost, flBookPath+"delete-selected/", form)
		if got := response.Header().Get("Location"); got != flBookPath {
			t.Fatalf("Location = %q, want %q", got, flBookPath)
		}
	})
}

func TestTrashToggleKeepsTheValidSort(t *testing.T) {
	handler, sqlDB := buildTrashSortAdmin(t)
	first := seedNote(t, sqlDB, "Alpha")
	second := seedNote(t, sqlDB, "Bravo")
	third := seedNote(t, sqlDB, "Charlie")
	for _, id := range []int64{first, second, third} {
		if _, err := sqlDB.Exec(`UPDATE trash_note SET deleted_at = $2 WHERE id = $1`, id, time.Now()); err != nil {
			t.Fatalf("soft delete note %d: %v", id, err)
		}
	}

	live := doRequest(t, handler, http.MethodGet, trashBase+"?o=Title", nil).Body.String()
	if want := `href="` + htmlAttr(trashBase+"?o=Title&trash=1") + `"`; !strings.Contains(live, want) {
		t.Fatalf("live list lacks trash toggle %s", want)
	}

	trash := doRequest(t, handler, http.MethodGet, trashBase+"?o=-Title&trash=1", nil).Body.String()
	if want := `href="` + htmlAttr(trashBase+"?o=-Title") + `"`; !strings.Contains(trash, want) {
		t.Fatalf("trash view lacks back link %s", want)
	}
	assertOrder(t, rowsOf(t, trash), "Charlie", "Bravo", "Alpha")
}

// buildTrashSortAdmin is the trash model with Title sortable and searchable.
func buildTrashSortAdmin(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	registry := tango.NewRegistry()
	if err := registry.Models().Register(trashNote{}); err != nil {
		t.Fatalf("register trashNote: %v", err)
	}
	if err := registry.Admin().Register(trashNote{}, admin.Options{
		ListDisplay: []string{"Title"},
		Search:      []string{"Title"},
		Sortable:    []string{"Title"},
	}); err != nil {
		t.Fatalf("register admin trashNote: %v", err)
	}
	sqlDB, store := migratedAdminDB(t, registry)
	seedAdminAccountAndSession(t, sqlDB, store)
	if err := registry.Register(admin.New(store)); err != nil {
		t.Fatalf("register admin app: %v", err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatalf("run registration: %v", err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatalf("build handler: %v", err)
	}
	return handler, sqlDB
}

// bookIDByTitle reads the id of the book with title.
func bookIDByTitle(t *testing.T, sqlDB *sql.DB, title string) int64 {
	t.Helper()
	var id int64
	if err := sqlDB.QueryRow(`SELECT id FROM fl_book WHERE title = $1`, title).Scan(&id); err != nil {
		t.Fatalf("read id of %q: %v", title, err)
	}
	return id
}
