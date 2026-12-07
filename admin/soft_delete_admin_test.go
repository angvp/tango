package admin_test

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

type trashNote struct {
	ID        int64 `tango:"pk"`
	Title     string
	DeletedAt time.Time `tango:"deleted"`
}

type trashReply struct {
	ID     int64 `tango:"pk"`
	NoteID int64 `tango:"fk=trashNote"`
	Body   string
}

type trashTag struct {
	ID        int64 `tango:"pk"`
	NoteID    int64 `tango:"fk=trashNote"`
	Label     string
	DeletedAt time.Time `tango:"deleted"`
}

const trashBase = "/admin/trash_note/"

func buildTrashAdmin(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	registry := tango.NewRegistry()
	for _, m := range []any{trashNote{}, trashReply{}, trashTag{}} {
		if err := registry.Models().Register(m); err != nil {
			t.Fatalf("register %T: %v", m, err)
		}
	}
	if err := registry.Admin().Register(trashNote{}, admin.Options{ListDisplay: []string{"Title"}, BulkDelete: true}); err != nil {
		t.Fatalf("register admin note: %v", err)
	}
	if err := registry.Admin().Register(trashTag{}, admin.Options{ListDisplay: []string{"Label"}}); err != nil {
		t.Fatalf("register admin tag: %v", err)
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

func seedNote(t *testing.T, sqlDB *sql.DB, title string) int64 {
	t.Helper()
	return insertReturningID(t, sqlDB, `INSERT INTO trash_note (title) VALUES ($1) RETURNING id`, title)
}

func noteIsMarked(t *testing.T, sqlDB *sql.DB, id int64) bool {
	t.Helper()
	var marked int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM trash_note WHERE id = $1 AND deleted_at IS NOT NULL`, id).Scan(&marked); err != nil {
		t.Fatalf("read mark: %v", err)
	}
	return marked == 1
}

func noteRows(t *testing.T, sqlDB *sql.DB) int {
	t.Helper()
	var n int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM trash_note`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func TestAdminDeleteMarksTheRowAndLeavesTheChangelist(t *testing.T) {
	handler, sqlDB := buildTrashAdmin(t)
	keep, gone := seedNote(t, sqlDB, "keep me"), seedNote(t, sqlDB, "remove me")

	response := doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/delete/", trashBase, gone), url.Values{})
	if response.Code != http.StatusFound {
		t.Fatalf("delete status = %d: %s", response.Code, response.Body.String())
	}
	if !noteIsMarked(t, sqlDB, gone) || noteIsMarked(t, sqlDB, keep) || noteRows(t, sqlDB) != 2 {
		t.Fatalf("rows: gone marked = %v, keep marked = %v, total = %d; want the row marked, not removed", noteIsMarked(t, sqlDB, gone), noteIsMarked(t, sqlDB, keep), noteRows(t, sqlDB))
	}

	list := doRequest(t, handler, http.MethodGet, trashBase, nil).Body.String()
	if !strings.Contains(list, "keep me") || strings.Contains(list, "remove me") {
		t.Errorf("changelist = %s, want only the live row", list)
	}
	if !strings.Contains(list, "?trash=1") {
		t.Error("changelist has no link to the trash")
	}
}

func TestAdminTrashListsMarkedRowsWithARestoreButton(t *testing.T) {
	handler, sqlDB := buildTrashAdmin(t)
	seedNote(t, sqlDB, "live row")
	gone := seedNote(t, sqlDB, "trashed row")
	doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/delete/", trashBase, gone), url.Values{})

	trash := doRequest(t, handler, http.MethodGet, trashBase+"?trash=1", nil).Body.String()
	if !strings.Contains(trash, "trashed row") || strings.Contains(trash, "live row") {
		t.Fatalf("trash = %s, want only the marked row", trash)
	}
	restoreAction := fmt.Sprintf(`action="%s%d/restore/"`, trashBase, gone)
	if !strings.Contains(trash, restoreAction) {
		t.Errorf("trash has no restore form %s", restoreAction)
	}
	if strings.Contains(trash, fmt.Sprintf(`href="%s%d/delete/"`, trashBase, gone)) {
		t.Error("trash still offers the delete link for a marked row")
	}
}

func TestAdminRestoreBringsTheRowBack(t *testing.T) {
	handler, sqlDB := buildTrashAdmin(t)
	gone := seedNote(t, sqlDB, "comes back")
	doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/delete/", trashBase, gone), url.Values{})

	response := doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/restore/", trashBase, gone), url.Values{})
	if response.Code != http.StatusFound {
		t.Fatalf("restore status = %d: %s", response.Code, response.Body.String())
	}
	if noteIsMarked(t, sqlDB, gone) {
		t.Fatal("row still marked after restore")
	}
	if list := doRequest(t, handler, http.MethodGet, trashBase, nil).Body.String(); !strings.Contains(list, "comes back") {
		t.Errorf("changelist = %s, want the restored row", list)
	}

	again := doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/restore/", trashBase, gone), url.Values{})
	if again.Code != http.StatusNotFound {
		t.Errorf("restoring a live row status = %d, want %d", again.Code, http.StatusNotFound)
	}
}

func TestAdminRestoreNeedsTheCSRFToken(t *testing.T) {
	handler, sqlDB := buildTrashAdmin(t)
	gone := seedNote(t, sqlDB, "x")
	doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/delete/", trashBase, gone), url.Values{})

	request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("%s%d/restore/", trashBase, gone), strings.NewReader(""))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(&http.Cookie{Name: "tango_admin_session", Value: testSessionToken})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("restore without a token status = %d, want %d", response.Code, http.StatusForbidden)
	}
	if !noteIsMarked(t, sqlDB, gone) {
		t.Fatal("a forged restore unmarked the row")
	}
}

func TestAdminBulkDeleteMarksTheRows(t *testing.T) {
	handler, sqlDB := buildTrashAdmin(t)
	a, b := seedNote(t, sqlDB, "a"), seedNote(t, sqlDB, "b")

	response := doRequest(t, handler, http.MethodPost, trashBase+"delete-selected/", url.Values{
		"pk": {fmt.Sprint(a), fmt.Sprint(b)}, "count": {"2"},
	})
	if response.Code != http.StatusFound {
		t.Fatalf("bulk status = %d: %s", response.Code, response.Body.String())
	}
	if !noteIsMarked(t, sqlDB, a) || !noteIsMarked(t, sqlDB, b) || noteRows(t, sqlDB) != 2 {
		t.Fatal("bulk delete removed rows instead of marking them")
	}
}

func TestAdminDeleteRefusedWhenAnUnmarkableRowReferencesIt(t *testing.T) {
	handler, sqlDB := buildTrashAdmin(t)
	note := seedNote(t, sqlDB, "has a reply")
	insertReturningID(t, sqlDB, `INSERT INTO trash_reply (note_id, body) VALUES ($1, $2) RETURNING id`, note, "hi")

	response := doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/delete/", trashBase, note), url.Values{})
	if response.Code != http.StatusConflict {
		t.Fatalf("delete status = %d, want %d: %s", response.Code, http.StatusConflict, response.Body.String())
	}
	if noteIsMarked(t, sqlDB, note) {
		t.Fatal("the refused delete marked the row")
	}
}

func TestAdminForeignKeySelectDoesNotOfferMarkedRows(t *testing.T) {
	handler, sqlDB := buildTrashAdmin(t)
	seedNote(t, sqlDB, "offered note")
	gone := seedNote(t, sqlDB, "hidden note")
	doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/delete/", trashBase, gone), url.Values{})

	form := doRequest(t, handler, http.MethodGet, "/admin/trash_tag/new/", nil).Body.String()
	if !strings.Contains(form, fmt.Sprintf(`value="%d"`, 1)) && !strings.Contains(form, "offered note") {
		t.Fatalf("select offers no live row: %s", form)
	}
	if strings.Contains(form, fmt.Sprintf(`value="%d"`, gone)) {
		t.Errorf("select offers the marked row %d", gone)
	}
}

func TestAdminModelWithoutTheTagHasNoTrash(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "widget", 1)
	list := doRequest(t, handler, http.MethodGet, crudBasePath, nil).Body.String()
	if strings.Contains(list, "trash=1") {
		t.Error("a model without a deleted field links to a trash")
	}
	if response := doRequest(t, handler, http.MethodPost, crudBasePath+"1/restore/", url.Values{}); response.Code != http.StatusNotFound {
		t.Errorf("restore on an untagged model status = %d, want 404", response.Code)
	}
}

// A row whose parent is still in the trash cannot come back on its own: the
// admin answers 409 with the reason and leaves the row marked.
func TestAdminRestoreIsRefusedWhileTheParentIsDeleted(t *testing.T) {
	handler, sqlDB := buildTrashAdmin(t)
	note := seedNote(t, sqlDB, "parent")
	tag := insertReturningID(t, sqlDB, `INSERT INTO trash_tag (note_id, label) VALUES ($1, 'child') RETURNING id`, note)
	for _, table := range []string{"trash_note", "trash_tag"} {
		if _, err := sqlDB.Exec(`UPDATE ` + table + ` SET deleted_at = CURRENT_TIMESTAMP`); err != nil {
			t.Fatal(err)
		}
	}

	response := doRequest(t, handler, http.MethodPost, fmt.Sprintf("/admin/trash_tag/%d/restore/", tag), url.Values{})
	if response.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "cannot be restored because a row it belongs to is still deleted") {
		t.Errorf("the refusal does not explain why: %s", response.Body.String())
	}
	var marked int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM trash_tag WHERE deleted_at IS NOT NULL`).Scan(&marked); err != nil || marked != 1 {
		t.Errorf("tag marked = %d, %v; want it still in the trash", marked, err)
	}
}
