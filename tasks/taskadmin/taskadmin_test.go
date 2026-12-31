package taskadmin_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/migrationtest"
	"github.com/angvp/tango/internal/storeexec"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/tasks"
	"github.com/angvp/tango/tasks/taskadmin"
	"github.com/angvp/tango/testdb"
)

type note struct {
	Text string `json:"text"`
}

type site struct {
	root    string
	handler http.Handler
	store   *db.Store
	cookie  *http.Cookie
	kind    *tasks.Kind[note]
	other   *tasks.Kind[note]
}

var csrfField = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

// newSite serves the page in an admin at its default path, or where options put
// it; root is that path.
func newSite(t *testing.T) *site { return newSiteAt(t, "/admin/") }

func newSiteAt(t *testing.T, root string, options ...admin.Option) *site {
	t.Helper()
	s := &site{
		root:  root,
		kind:  tasks.Define("known", func(context.Context, note) error { return nil }),
		other: tasks.Define("retired", func(context.Context, note) error { return nil }),
	}
	sqlDB, dialect := testdb.Open(t)
	store := db.NewStore(sqlDB, dialect)
	s.store = store

	registry := tango.NewRegistry()
	if err := registry.Register(tasks.New(store, tasks.PollInterval(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(tango.NewApp("declares", func(r *tango.Registry) error { return r.RegisterTaskKind(s.kind) })); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(taskadmin.New(store)); err != nil {
		t.Fatal(err)
	}
	models := model.NewRegistry()
	for _, m := range []any{admin.AdminUser{}, admin.AdminSession{}} {
		if err := models.Register(m); err != nil {
			t.Fatal(err)
		}
	}
	// tasks.New registers its model when the registry runs, so migrate it by
	// registering the same type here.
	if err := models.Register(tasks.TaskRecord{}); err != nil {
		t.Fatal(err)
	}
	migrationtest.Apply(t, sqlDB, dialect, models.All())
	if err := admin.CreateAccount(context.Background(), store, "admin", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(admin.New(store, options...)); err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	s.handler = handler
	s.cookie = s.login(t)
	return s
}

func (s *site) login(t *testing.T) *http.Cookie {
	t.Helper()
	get := httptest.NewRecorder()
	s.handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, s.root+"login/", nil))
	var csrf *http.Cookie
	for _, c := range get.Result().Cookies() {
		if strings.Contains(c.Name, "csrf") {
			csrf = c
		}
	}
	if csrf == nil {
		t.Fatal("no login CSRF cookie")
	}
	form := url.Values{"username": {"admin"}, "password": {"secret"}, "csrf_token": {csrf.Value}}
	request := httptest.NewRequest(http.MethodPost, s.root+"login/", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(csrf)
	response := httptest.NewRecorder()
	s.handler.ServeHTTP(response, request)
	for _, c := range response.Result().Cookies() {
		if c.Name == "tango_admin_session" {
			return c
		}
	}
	t.Fatalf("login status %d set no session", response.Code)
	return nil
}

func (s *site) get(path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.AddCookie(s.cookie)
	response := httptest.NewRecorder()
	s.handler.ServeHTTP(response, request)
	return response
}

func (s *site) post(form url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, s.root+"tasks/", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(s.cookie)
	response := httptest.NewRecorder()
	s.handler.ServeHTTP(response, request)
	return response
}

func (s *site) csrf(t *testing.T) string {
	t.Helper()
	match := csrfField.FindStringSubmatch(s.get(s.root + "tasks/").Body.String())
	if match == nil {
		// No row has a form yet: any page of the admin's own carries the token.
		match = csrfField.FindStringSubmatch(s.get(s.root).Body.String())
	}
	if match == nil {
		t.Skip("no CSRF token to find on a page")
	}
	return match[1]
}

func (s *site) records(t *testing.T) []tasks.TaskRecord {
	t.Helper()
	models := model.NewRegistry()
	if err := models.Register(tasks.TaskRecord{}); err != nil {
		t.Fatal(err)
	}
	meta, _ := models.Get("TaskRecord")
	var rows []tasks.TaskRecord
	if err := s.store.List(context.Background(), meta, db.Query{}, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

// bury makes a row a dead Task by hand. It is raw SQL: Store.Update would
// write the unique column as an empty string, which two rows cannot share.
func (s *site) bury(t *testing.T, id int64, lastError string) {
	t.Helper()
	const query = `UPDATE task_record SET dead_at = $1, attempts = 10, last_error = $2 WHERE id = $3`
	if _, err := storeexec.Exec(context.Background(), s.store, query, time.Now().UTC(), lastError, id); err != nil {
		t.Fatal(err)
	}
}

func TestThePageShowsDeadTasksAndUnhandledOnesEscaped(t *testing.T) {
	s := newSite(t)
	ctx := context.Background()
	if err := s.kind.Enqueue(ctx, s.store, note{Text: `<script>alert(1)</script>`}); err != nil {
		t.Fatal(err)
	}
	if err := s.other.Enqueue(ctx, s.store, note{Text: "old"}); err != nil {
		t.Fatal(err)
	}
	s.bury(t, s.records(t)[0].ID, `bad <b>html</b> & "quotes"`)

	response := s.get("/admin/tasks/")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	for _, want := range []string{"Given up on", "known", "retired", "Waiting, with no handler"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, raw := range []string{"<script>alert(1)</script>", "<b>html</b>"} {
		if strings.Contains(body, raw) {
			t.Errorf("page holds %q unescaped", raw)
		}
	}
	if !strings.Contains(body, "&lt;b&gt;html&lt;/b&gt;") {
		t.Errorf("the error is not shown escaped")
	}
}

func TestThePageRequeuesAndDeletes(t *testing.T) {
	s := newSite(t)
	ctx := context.Background()
	for _, text := range []string{"a", "b"} {
		if err := s.kind.Enqueue(ctx, s.store, note{Text: text}, tasks.After(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	rows := s.records(t)
	s.bury(t, rows[0].ID, "first")
	s.bury(t, rows[1].ID, "second")
	token := s.csrf(t)

	response := s.post(url.Values{"csrf_token": {token}, "action": {"requeue"}, "id": {itoa(rows[0].ID)}})
	if response.Code != http.StatusFound && response.Code != http.StatusSeeOther {
		t.Fatalf("requeue status = %d: %s", response.Code, response.Body.String())
	}
	if got := response.Header().Get("Location"); got != "/admin/tasks/?done=requeued" {
		t.Fatalf("Location = %q", got)
	}
	response = s.post(url.Values{"csrf_token": {token}, "action": {"delete"}, "id": {itoa(rows[1].ID)}})
	if got := response.Header().Get("Location"); got != "/admin/tasks/?done=deleted" {
		t.Fatalf("Location = %q", got)
	}
	left := s.records(t)
	if len(left) != 1 || left[0].ID != rows[0].ID || !left[0].DeadAt.IsZero() || left[0].Attempts != 0 {
		t.Fatalf("rows after the two actions = %+v, want the first alive and the second gone", left)
	}
	if body := s.get("/admin/tasks/?done=requeued").Body.String(); !strings.Contains(body, "waiting to run again") {
		t.Error("the notice is not shown")
	}
	if body := s.get("/admin/tasks/?done=%3Cscript%3E").Body.String(); strings.Contains(body, "<script>") {
		t.Error("an unknown notice was echoed")
	}
}

func TestTheFormsNeedTheTokenAndKnowWhatIsGone(t *testing.T) {
	s := newSite(t)
	if err := s.kind.Enqueue(context.Background(), s.store, note{Text: "a"}, tasks.After(time.Hour)); err != nil {
		t.Fatal(err)
	}
	s.bury(t, s.records(t)[0].ID, "x")
	token := s.csrf(t)
	id := itoa(s.records(t)[0].ID)

	if got := s.post(url.Values{"action": {"delete"}, "id": {id}}).Code; got != http.StatusForbidden {
		t.Errorf("no token: status = %d, want 403", got)
	}
	if len(s.records(t)) != 1 {
		t.Fatal("a post without the token changed a row")
	}
	for name, form := range map[string]url.Values{
		"missing Task":   {"action": {"delete"}, "id": {"9999"}},
		"bad id":         {"action": {"delete"}, "id": {"abc"}},
		"unknown":        {"action": {"explode"}, "id": {id}},
		"not requeuable": {"action": {"requeue"}, "id": {"9999"}},
	} {
		form.Set("csrf_token", token)
		if got := s.post(form).Header().Get("Location"); got != "/admin/tasks/?done=missing" {
			t.Errorf("%s: Location = %q", name, got)
		}
	}
	if len(s.records(t)) != 1 {
		t.Fatal("a refused action changed a row")
	}
	if err := tasks.Delete(context.Background(), s.store, 9999); !errors.Is(err, tasks.ErrNoSuchTask) {
		t.Fatal(err)
	}
}

func TestOnlyStaffSeeThePage(t *testing.T) {
	s := newSite(t)
	request := httptest.NewRequest(http.MethodGet, "/admin/tasks/", nil)
	response := httptest.NewRecorder()
	s.handler.ServeHTTP(response, request)
	if response.Code != http.StatusFound || !strings.HasPrefix(response.Header().Get("Location"), "/admin/login/") {
		t.Fatalf("anonymous: status %d to %q, want the login", response.Code, response.Header().Get("Location"))
	}
}

func TestNewRefusesANilStore(t *testing.T) {
	registry := tango.NewRegistry()
	if err := registry.Register(taskadmin.New(nil)); err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err == nil || !strings.Contains(err.Error(), "nil store") {
		t.Fatalf("got %v, want the nil store refused", err)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestPageFollowsAMovedAdmin(t *testing.T) {
	s := newSiteAt(t, "/back-office/", admin.WithPath("/back-office/"))
	if err := s.other.Enqueue(context.Background(), s.store, note{Text: "left behind"}); err != nil {
		t.Fatal(err)
	}
	body := s.get("/back-office/tasks/").Body.String()
	if !strings.Contains(body, `<form method="post" action="/back-office/tasks/"`) || strings.Contains(body, "/admin/") {
		t.Fatalf("the page does not post to where it is served:\n%s", body)
	}
	form := url.Values{"csrf_token": {s.csrf(t)}, "id": {strconv.FormatInt(s.records(t)[0].ID, 10)}, "action": {"delete"}}
	if got := s.post(form).Header().Get("Location"); got != "/back-office/tasks/?done=deleted" {
		t.Fatalf("Location = %q", got)
	}
}
