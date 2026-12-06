package admin_test

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

type stampedNote struct {
	ID        int64 `tango:"pk"`
	Title     string
	CreatedAt time.Time `tango:"created"`
	UpdatedAt time.Time `tango:"updated"`
}

const stampedBasePath = "/admin/stamped_note/"

func buildStampedAdmin(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	registry := tango.NewRegistry()
	if err := registry.Models().Register(stampedNote{}); err != nil {
		t.Fatalf("register model: %v", err)
	}
	if err := registry.Admin().Register(stampedNote{}, admin.Options{ListDisplay: []string{"Title", "CreatedAt"}}); err != nil {
		t.Fatalf("register admin model: %v", err)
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

func readStamps(t *testing.T, sqlDB *sql.DB, id int64) (created, updated time.Time) {
	t.Helper()
	if err := sqlDB.QueryRow(`SELECT created_at, updated_at FROM stamped_note WHERE id = $1`, id).Scan(&created, &updated); err != nil {
		t.Fatalf("read stamps: %v", err)
	}
	return created.UTC(), updated.UTC()
}

func TestAdminCreateHidesTheTimestampFieldsAndFillsThem(t *testing.T) {
	handler, sqlDB := buildStampedAdmin(t)

	form := doRequest(t, handler, http.MethodGet, stampedBasePath+"new/", nil).Body.String()
	if !strings.Contains(form, `name="Title"`) {
		t.Fatalf("create form lost the Title input: %s", form)
	}
	for _, name := range []string{"CreatedAt", "UpdatedAt", "created_at", "updated_at"} {
		if strings.Contains(form, `name="`+name+`"`) || strings.Contains(form, `id="field-`+name+`"`) {
			t.Errorf("create form renders the %s field", name)
		}
	}

	response := doRequest(t, handler, http.MethodPost, stampedBasePath+"new/", url.Values{
		"Title": {"hello"}, "CreatedAt": {"1999-01-01 00:00:00"},
	})
	if response.Code != http.StatusFound {
		t.Fatalf("create status = %d, want %d: %s", response.Code, http.StatusFound, response.Body.String())
	}
	var id int64
	if err := sqlDB.QueryRow(`SELECT id FROM stamped_note`).Scan(&id); err != nil {
		t.Fatalf("read id: %v", err)
	}
	created, updated := readStamps(t, sqlDB, id)
	if created.Year() < 2026 || !created.Equal(updated) {
		t.Errorf("created %v updated %v, want equal and current (the submitted CreatedAt is ignored)", created, updated)
	}
}

func TestAdminEditShowsTimestampsReadOnlyAndChangesOnlyUpdated(t *testing.T) {
	handler, sqlDB := buildStampedAdmin(t)
	created := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	id := insertReturningID(t, sqlDB, `INSERT INTO stamped_note (title, created_at, updated_at) VALUES ($1, $2, $3) RETURNING id`, "old", created, created)

	path := fmt.Sprintf("%s%d/", stampedBasePath, id)
	form := doRequest(t, handler, http.MethodGet, path, nil).Body.String()
	if !strings.Contains(form, "2025-03-04T05:06") || !strings.Contains(form, "readonly") {
		t.Fatalf("edit form does not show created_at read-only: %s", form)
	}
	if strings.Contains(form, `name="CreatedAt"`) {
		t.Error("edit form lets CreatedAt be submitted")
	}

	response := doRequest(t, handler, http.MethodPost, path, url.Values{"Title": {"new"}, "CreatedAt": {"1999-01-01 00:00:00"}})
	if response.Code != http.StatusFound {
		t.Fatalf("edit status = %d: %s", response.Code, response.Body.String())
	}
	gotCreated, gotUpdated := readStamps(t, sqlDB, id)
	if !gotCreated.Equal(created) {
		t.Errorf("created = %v after an edit, want it untouched at %v", gotCreated, created)
	}
	if !gotUpdated.After(created) || gotUpdated.Year() < 2026 {
		t.Errorf("updated = %v, want a current time after the edit", gotUpdated)
	}
}
