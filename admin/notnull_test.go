package admin_test

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/model"
)

type nnAuthor struct {
	ID   int64 `tango:"pk"`
	Name string
}

type nnPost struct {
	ID         int64      `tango:"pk"`
	Title      string     `tango:"notnull"`
	AuthorID   int64      `tango:"fk=nnAuthor,notnull"`
	EditorID   int64      `tango:"fk=nnAuthor"`
	At         time.Time  `tango:"notnull"`
	Day        model.Date `tango:"notnull"`
	Rank       int64      `tango:"notnull"`
	ReviewedAt time.Time
}

const (
	requiredMessage = "This field is required."
	chooseOption    = `<option value="" selected>Choose nn author</option>`
	chooseText      = `>Choose nn author</option>`
	noEditorOption  = `<option value="" selected>No nn author selected</option>`
)

func buildNotNullAdmin(t *testing.T, postOptions admin.Options) (http.Handler, *sql.DB) {
	t.Helper()
	registry := tango.NewRegistry()
	for _, m := range []any{nnAuthor{}, nnPost{}} {
		if err := registry.Models().Register(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.Admin().Register(nnAuthor{}, admin.Options{Label: "Name"}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Admin().Register(nnPost{}, postOptions); err != nil {
		t.Fatal(err)
	}
	sqlDB, store := migratedAdminDB(t, registry)
	seedAdminAccountAndSession(t, sqlDB, store)
	if err := registry.Register(admin.New(store)); err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	return handler, sqlDB
}

func nnForm(author string) url.Values {
	return url.Values{"Title": {""}, "AuthorID": {author}, "EditorID": {""}, "At": {"2026-01-02T10:30"}, "Day": {"2026-01-02"}, "Rank": {""}, "ReviewedAt": {""}}
}

func seedNNAuthor(t *testing.T, sqlDB *sql.DB) int64 {
	t.Helper()
	return insertReturningID(t, sqlDB, `INSERT INTO nn_author (name) VALUES ($1) RETURNING id`, "Jane Doe")
}

func nnRows(t *testing.T, sqlDB *sql.DB, table string) int {
	t.Helper()
	var count int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestCreateRefusesAnEmptyNotNullFieldThatWouldBeStoredAsNull(t *testing.T) {
	for _, field := range []string{"AuthorID", "At", "Day"} {
		t.Run(field, func(t *testing.T) {
			handler, sqlDB := buildNotNullAdmin(t, admin.Options{})
			form := nnForm(itoa(seedNNAuthor(t, sqlDB)))
			form.Set(field, "")

			response := doRequest(t, handler, http.MethodPost, "/admin/nn_post/new/", form)

			body := response.Body.String()
			if response.Code != http.StatusUnprocessableEntity || strings.Count(body, requiredMessage) != 1 {
				t.Fatalf("status = %d, want 422 with one required message:\n%s", response.Code, body)
			}
			if got := nnRows(t, sqlDB, "nn_post"); got != 0 {
				t.Fatalf("rows = %d, want 0", got)
			}
		})
	}
}

// Without JavaScript a lookup is a text input, which can be emptied.
func TestCreateRefusesAnEmptyNotNullLookup(t *testing.T) {
	handler, sqlDB := buildNotNullAdmin(t, admin.Options{Widgets: map[string]admin.Widget{
		"AuthorID": admin.Lookup(admin.LookupOptions{Search: []string{"Name"}}),
	}})
	form := nnForm(itoa(seedNNAuthor(t, sqlDB)))
	form.Set("AuthorID", "")

	response := doRequest(t, handler, http.MethodPost, "/admin/nn_post/new/", form)

	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), requiredMessage) {
		t.Fatalf("status = %d, want 422 with the required message:\n%s", response.Code, response.Body.String())
	}
}

func TestCreateAcceptsEmptyValuesThatAreNotStoredAsNull(t *testing.T) {
	handler, sqlDB := buildNotNullAdmin(t, admin.Options{})

	response := doRequest(t, handler, http.MethodPost, "/admin/nn_post/new/", nnForm(itoa(seedNNAuthor(t, sqlDB))))

	if response.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302:\n%s", response.Code, response.Body.String())
	}
}

func TestCreateRefusesAReadOnlyNotNullFieldInsteadOfFailing(t *testing.T) {
	handler, sqlDB := buildNotNullAdmin(t, admin.Options{ReadOnly: []string{"At"}})

	response := doRequest(t, handler, http.MethodPost, "/admin/nn_post/new/", nnForm(itoa(seedNNAuthor(t, sqlDB))))

	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), requiredMessage) {
		t.Fatalf("status = %d, want 422 with the required message:\n%s", response.Code, response.Body.String())
	}
}

func TestCreateKeepsTheParseMessageOfAnUnreadableNotNullValue(t *testing.T) {
	handler, sqlDB := buildNotNullAdmin(t, admin.Options{})
	form := nnForm(itoa(seedNNAuthor(t, sqlDB)))
	form.Set("At", "soon")

	body := doRequest(t, handler, http.MethodPost, "/admin/nn_post/new/", form).Body.String()

	if strings.Contains(body, requiredMessage) {
		t.Fatalf("a value that does not parse is not a missing one:\n%s", body)
	}
}

func TestEditRefusesEmptyingANotNullForeignKeyAndKeepsTheRow(t *testing.T) {
	handler, sqlDB := buildNotNullAdmin(t, admin.Options{})
	author := seedNNAuthor(t, sqlDB)
	doRequest(t, handler, http.MethodPost, "/admin/nn_post/new/", nnForm(itoa(author)))

	response := doRequest(t, handler, http.MethodPost, "/admin/nn_post/1/", nnForm(""))

	body := response.Body.String()
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(body, requiredMessage) || !strings.Contains(body, chooseOption) {
		t.Fatalf("status = %d, want 422 with the message and the empty choice:\n%s", response.Code, body)
	}
	var stored int64
	if err := sqlDB.QueryRow(`SELECT author_id FROM nn_post WHERE id = 1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != author {
		t.Fatalf("author_id = %d, want %d", stored, author)
	}
}

func TestNotNullForeignKeySelectOffersTheEmptyChoiceOnlyWhileNoRowIsChosen(t *testing.T) {
	handler, sqlDB := buildNotNullAdmin(t, admin.Options{})
	author := seedNNAuthor(t, sqlDB)

	blank := doRequest(t, handler, http.MethodGet, "/admin/nn_post/new/", nil).Body.String()
	if !strings.Contains(blank, chooseOption) || !strings.Contains(blank, noEditorOption) {
		t.Fatalf("a new form should offer Choose for the required key and None for the optional one:\n%s", blank)
	}

	doRequest(t, handler, http.MethodPost, "/admin/nn_post/new/", nnForm(itoa(author)))
	set := doRequest(t, handler, http.MethodGet, "/admin/nn_post/1/", nil).Body.String()
	if strings.Contains(set, chooseText) || !strings.Contains(set, noEditorOption) {
		t.Fatalf("a chosen required key should have no empty choice:\n%s", set)
	}

}

// A key pointing at a row the list does not hold keeps the empty choice, so
// the browser does not choose another row by itself.
func TestNotNullForeignKeySelectKeepsTheEmptyChoiceForADanglingKey(t *testing.T) {
	handler, sqlDB := buildNotNullAdmin(t, admin.Options{})
	doRequest(t, handler, http.MethodPost, "/admin/nn_post/new/", nnForm(itoa(seedNNAuthor(t, sqlDB))))
	if _, err := sqlDB.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Skipf("cannot make a dangling key on this database: %v", err)
	}
	if _, err := sqlDB.Exec(`UPDATE nn_post SET author_id = 999 WHERE id = 1`); err != nil {
		t.Skipf("cannot make a dangling key on this database: %v", err)
	}
	dangling := doRequest(t, handler, http.MethodGet, "/admin/nn_post/1/", nil).Body.String()
	if !strings.Contains(dangling, chooseText) {
		t.Fatalf("a dangling required key should keep the empty choice:\n%s", dangling)
	}
}
