package admin_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/migration"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

type historyOwner struct {
	ID   int64 `tango:"pk"`
	Name string
}

type historyNote struct {
	ID           int64  `tango:"pk"`
	Title        string `tango:"unique,varchar=100"`
	Body         string
	Pinned       bool
	Price        float64
	StartsAt     time.Time
	Settings     string        `tango:"json"`
	HistoryOwner int64         `tango:"fk=historyOwner"`
	UpdatedAt    time.Time     `tango:"updated"`
	Cost         model.Decimal `tango:"decimal=10:2"`
}

const notePath = "/admin/history_note/"

type historyFixture struct {
	handler http.Handler
	sqlDB   *sql.DB
	store   *db.Store
	models  *model.Registry
	note    historyNote
}

func (f historyFixture) meta(t *testing.T, name string) model.ModelMeta {
	t.Helper()
	meta, ok := f.models.Get(name)
	if !ok {
		t.Fatalf("model %s is not registered", name)
	}
	return meta
}

// createChangeTable adds the history's table the way a project gets it when it
// turns the history on: a later migration than the one with its other tables.
func createChangeTable(t *testing.T, sqlDB *sql.DB, models *model.Registry) {
	t.Helper()
	meta, ok := models.Get("AdminChangeRecord")
	if !ok {
		t.Fatal("the history's model is not registered")
	}
	migrations, err := migration.Diff([]model.ModelMeta{meta}, migration.SchemaState{})
	if err != nil || len(migrations) != 1 {
		t.Fatalf("diff = %d migrations, %v; want one", len(migrations), err)
	}
	migrations[0].Name = "0002_history"
	if err := migration.ApplyPending(context.Background(), sqlDB, testdb.Dialect(), migrations); err != nil {
		t.Fatalf("create the history's table: %v", err)
	}
}

func newHistoryFixture(t *testing.T, noteOptions admin.Options, opts ...admin.Option) historyFixture {
	t.Helper()
	registry := tango.NewRegistry()
	for _, spec := range []bulkSpec{{historyOwner{}, admin.Options{ListDisplay: []string{"Name"}, Label: "Name"}}, {historyNote{}, noteOptions}} {
		if err := registry.Models().Register(spec.value); err != nil {
			t.Fatalf("register %T: %v", spec.value, err)
		}
		if err := registry.Admin().Register(spec.value, spec.options); err != nil {
			t.Fatalf("register admin %T: %v", spec.value, err)
		}
	}
	sqlDB, store := migratedAdminDB(t, registry)
	seedAdminAccountAndSession(t, sqlDB, store)
	if err := registry.Register(admin.New(store, append([]admin.Option{admin.WithHistory()}, opts...)...)); err != nil {
		t.Fatalf("register admin app: %v", err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatalf("run registration: %v", err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatalf("build handler: %v", err)
	}
	createChangeTable(t, sqlDB, registry.Models())

	f := historyFixture{handler: handler, sqlDB: sqlDB, store: store, models: registry.Models()}
	owner := historyOwner{Name: "Ana"}
	if err := store.Create(context.Background(), f.meta(t, "historyOwner"), &owner); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	cost, err := model.ParseDecimal("12.50")
	if err != nil {
		t.Fatal(err)
	}
	f.note = historyNote{
		Title: "First", Body: "two\r\nlines", Price: 9.99, Settings: `{"b": 1, "a": [1, 2]}`, HistoryOwner: owner.ID,
		StartsAt: time.Date(2026, 5, 4, 10, 30, 0, 0, time.UTC), Cost: cost,
	}
	f.create(t, &f.note)
	return f
}

func (f historyFixture) create(t *testing.T, note *historyNote) {
	t.Helper()
	if err := f.store.Create(context.Background(), f.meta(t, "historyNote"), note); err != nil {
		t.Fatalf("seed note: %v", err)
	}
}

func (f historyFixture) stored(t *testing.T) historyNote {
	t.Helper()
	var note historyNote
	if err := f.store.Get(context.Background(), f.meta(t, "historyNote"), f.note.ID, &note); err != nil {
		t.Fatalf("read the note: %v", err)
	}
	return note
}

func (f historyFixture) records(t *testing.T) []admin.AdminChangeRecord {
	t.Helper()
	var records []admin.AdminChangeRecord
	if err := f.store.List(context.Background(), f.meta(t, "AdminChangeRecord"), db.Query{OrderBy: []string{"ID"}}, &records); err != nil {
		t.Fatalf("list the records: %v", err)
	}
	return records
}

func (f historyFixture) path() string { return fmt.Sprintf("%s%d/", notePath, f.note.ID) }

// form is what a browser would send back from the note's edit page as it is.
func (f historyFixture) form(t *testing.T) url.Values {
	t.Helper()
	page := doRequest(t, f.handler, http.MethodGet, f.path(), nil)
	if page.Code != http.StatusOK {
		t.Fatalf("edit page: status = %d", page.Code)
	}
	form := url.Values{}
	doc := parseShell(t, page.Body.String())
	for _, input := range findAll(doc, func(n *html.Node) bool { return n.Data == "input" }) {
		name, _ := attrOf(input, "name")
		kind, _ := attrOf(input, "type")
		_, checked := attrOf(input, "checked")
		if name == "" || kind == "checkbox" && !checked {
			continue
		}
		value, _ := attrOf(input, "value")
		form.Set(name, value)
	}
	for _, area := range findAll(doc, func(n *html.Node) bool { return n.Data == "textarea" }) {
		name, _ := attrOf(area, "name")
		text := ""
		if area.FirstChild != nil {
			text = area.FirstChild.Data
		}
		form.Set(name, strings.ReplaceAll(text, "\n", "\r\n"))
	}
	for _, sel := range findAll(doc, func(n *html.Node) bool { return n.Data == "select" }) {
		name, _ := attrOf(sel, "name")
		for _, option := range findAll(sel, func(n *html.Node) bool { return n.Data == "option" }) {
			if _, selected := attrOf(option, "selected"); selected {
				value, _ := attrOf(option, "value")
				form.Set(name, value)
			}
		}
	}
	for _, name := range []string{"Title", "Body", "StartsAt", "Settings", "HistoryOwner", "Cost"} {
		if !form.Has(name) {
			t.Fatalf("the edit page has no %s", name)
		}
	}
	return form
}

func (f historyFixture) edit(t *testing.T, changes url.Values) int {
	t.Helper()
	form := f.form(t)
	for name, values := range changes {
		form[name] = values
	}
	return doRequest(t, f.handler, http.MethodPost, f.path(), form).Code
}

func changedFieldNames(t *testing.T, record admin.AdminChangeRecord) []string {
	t.Helper()
	var changes []struct {
		Field string `json:"field"`
	}
	if err := json.Unmarshal([]byte(record.Changes), &changes); err != nil {
		t.Fatalf("changes %q: %v", record.Changes, err)
	}
	names := make([]string, len(changes))
	for i, change := range changes {
		names[i] = change.Field
	}
	return names
}

var titleFirst = admin.Options{ListDisplay: []string{"Title"}, Widgets: map[string]admin.Widget{"Body": admin.Textarea()}}

func TestHistoryIsOffByDefault(t *testing.T) {
	registry := tango.NewRegistry()
	if err := registry.Models().Register(crudProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Admin().Register(crudProduct{}, admin.Options{ListDisplay: []string{"Name"}}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(admin.New(testdb.Store(t))); err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Models().Get("AdminChangeRecord"); ok {
		t.Error("the history's model is registered without WithHistory")
	}

	handler, sqlDB := buildProductAdmin(t)
	path := fmt.Sprintf("%s%d/", crudBasePath, seedProduct(t, sqlDB, "Widget", 1))
	if body := doRequest(t, handler, http.MethodGet, path, nil).Body.String(); strings.Contains(body, `href="history/"`) {
		t.Error("the edit page links to a history that is not kept")
	}
	if code := doRequest(t, handler, http.MethodGet, path+"history/", nil).Code; code != http.StatusNotFound {
		t.Errorf("history page: status = %d, want 404", code)
	}
	if code := doRequest(t, handler, http.MethodPost, path, url.Values{"Name": {"Gadget"}, "Price": {"2"}}).Code; code != http.StatusFound {
		t.Errorf("edit: status = %d, want a redirect", code)
	}
}

func TestHistoryModelNeedsOneMigration(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	all := f.models.All()
	migrations, err := migration.Diff(all, migration.SchemaState{})
	if err != nil {
		t.Fatal(err)
	}
	state, err := migration.Replay(migrations)
	if err != nil {
		t.Fatal(err)
	}
	again, err := migration.Diff(all, state)
	if err != nil || len(again) != 0 {
		t.Fatalf("a second diff = %+v, %v; want no changes", again, err)
	}
}

func TestHistoryRecordsAnEdit(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	before := time.Now().Add(-time.Minute)

	if code := f.edit(t, url.Values{"Title": {"Second"}, "Pinned": {"on"}}); code != http.StatusFound {
		t.Fatalf("status = %d, want a redirect", code)
	}

	records := f.records(t)
	if len(records) != 1 {
		t.Fatalf("%d records, want 1", len(records))
	}
	got := records[0]
	var accountID int64
	if err := f.sqlDB.QueryRow(`SELECT id FROM admin_user WHERE username = $1`, "admin").Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if got.AccountID != accountID || got.Username != "admin" || got.Model != "historyNote" ||
		got.RowKey != fmt.Sprint(f.note.ID) || got.Label != "Second" || got.Action != "edited" {
		t.Errorf("record = %+v", got)
	}
	if got.CreatedAt.Before(before) || got.CreatedAt.After(time.Now().Add(time.Minute)) {
		t.Errorf("CreatedAt = %v, want about now", got.CreatedAt)
	}
	if names := changedFieldNames(t, got); !reflect.DeepEqual(names, []string{"Title", "Pinned"}) {
		t.Errorf("changed fields = %v, want Title and Pinned", names)
	}
	for _, field := range f.meta(t, "AdminChangeRecord").Fields {
		if field.ForeignKey != "" {
			t.Errorf("%s is a foreign key", field.Name)
		}
	}
}

func TestHistoryIgnoresASaveThatChangesNothing(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	form := f.form(t)
	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	if _, err := f.sqlDB.Exec(`UPDATE history_note SET updated_at = $1`, past); err != nil {
		t.Fatal(err)
	}

	if code := doRequest(t, f.handler, http.MethodPost, f.path(), form).Code; code != http.StatusFound {
		t.Fatalf("status = %d, want a redirect", code)
	}

	if !f.stored(t).UpdatedAt.After(past) {
		t.Fatal("the save did not touch the updated field, so this test shows nothing")
	}
	if records := f.records(t); len(records) != 0 {
		t.Errorf("records = %+v, want none", records)
	}
}

// A browser sends a line break as CRLF, and the textarea stores what it is
// sent, so the first save from the admin rewrites a text your code wrote with
// LF. The column does change, and the history says so.
func TestHistoryShowsLineBreaksTheBrowserRewrote(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	if _, err := f.sqlDB.Exec(`UPDATE history_note SET body = $1`, "two\nlines"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if code := f.edit(t, nil); code != http.StatusFound {
			t.Fatalf("status = %d, want a redirect", code)
		}
	}
	records := f.records(t)
	if len(records) != 1 || !reflect.DeepEqual(changedFieldNames(t, records[0]), []string{"Body"}) || f.stored(t).Body != "two\r\nlines" {
		t.Errorf("records = %+v, want Body once, from the first save", records)
	}
}

func TestHistoryCutsALongLabel(t *testing.T) {
	f := newHistoryFixture(t, admin.Options{ListDisplay: []string{"Body"}})
	long := strings.Repeat("ñ", 300)

	if code := f.edit(t, url.Values{"Body": {long}}); code != http.StatusFound {
		t.Fatalf("status = %d, want a redirect", code)
	}

	records := f.records(t)
	if len(records) != 1 || records[0].Label != long[:255*len("ñ")] {
		t.Errorf("records = %+v, want one with the label's first 255 characters", records)
	}
}

// parseHook runs then while the form is parsed, which is between the edit
// reading the row and saving it.
type parseHook struct {
	admin.Widget
	then *func()
}

func (h parseHook) Parse(ctx context.Context, f admin.FieldContext, form admin.FieldValues, dest reflect.Value) error {
	if *h.then != nil {
		(*h.then)()
	}
	return h.Widget.Parse(ctx, f, form, dest)
}

func hookedOptions() (admin.Options, *func()) {
	then := new(func())
	return admin.Options{
		ListDisplay: []string{"Title"},
		Widgets:     map[string]admin.Widget{"Body": parseHook{admin.Textarea(), then}},
	}, then
}

func TestHistoryComparesWithTheRowAnotherSaveLeft(t *testing.T) {
	options, then := hookedOptions()
	f := newHistoryFixture(t, options)
	form := f.form(t)
	form.Set("Title", "Mine")
	*then = func() {
		if _, err := f.sqlDB.Exec(`UPDATE history_note SET body = $1`, "theirs"); err != nil {
			t.Errorf("the other save: %v", err)
		}
	}

	if code := doRequest(t, f.handler, http.MethodPost, f.path(), form).Code; code != http.StatusFound {
		t.Fatalf("status = %d, want a redirect", code)
	}

	records := f.records(t)
	if len(records) != 1 {
		t.Fatalf("%d records, want 1", len(records))
	}
	// This form sent the body as it was, over the other save's.
	if names := changedFieldNames(t, records[0]); !reflect.DeepEqual(names, []string{"Title", "Body"}) {
		t.Errorf("changed fields = %v, want Title and the overwritten Body", names)
	}
}

func TestHistoryAndTheChangeAreStoredTogether(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	form := f.form(t)
	form.Set("Title", "Second")
	if _, err := f.sqlDB.Exec(`DROP TABLE admin_change_record`); err != nil {
		t.Fatal(err)
	}

	if code := doRequest(t, f.handler, http.MethodPost, f.path(), form).Code; code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", code)
	}
	if got := f.stored(t).Title; got != "First" {
		t.Errorf("Title = %q: the change was saved without its record", got)
	}
}

func TestHistoryFailureIsNotShownAsAProblemWithTheForm(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	form := f.form(t)
	form.Set("Title", "Second")
	// The record is refused as a duplicate, which on the row's own table would
	// be a message beside a field.
	if _, err := f.sqlDB.Exec(`CREATE UNIQUE INDEX one_record ON admin_change_record (account_id)`); err != nil {
		t.Fatal(err)
	}
	first := doRequest(t, f.handler, http.MethodPost, f.path(), form)
	form.Set("Title", "Third")
	second := doRequest(t, f.handler, http.MethodPost, f.path(), form)

	if first.Code != http.StatusFound || second.Code != http.StatusInternalServerError {
		t.Errorf("status = %d then %d, want a redirect then 500", first.Code, second.Code)
	}
	if got := f.stored(t).Title; got != "Second" {
		t.Errorf("Title = %q, want the first change only", got)
	}
}

func TestHistoryRefusedSaveShowsTheFormAndLeavesNoRecord(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	other := f.note
	other.ID, other.Title = 0, "Taken"
	f.create(t, &other)
	form := f.form(t)
	form.Set("Title", "Taken")

	response := doRequest(t, f.handler, http.MethodPost, f.path(), form)

	body := response.Body.String()
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "already uses this value") {
		t.Fatalf("status = %d, want 422 with the reason; body: %s", response.Code, body)
	}
	// The owner's select is read from the database after the refusal.
	if !strings.Contains(body, ">Ana</option>") || !strings.Contains(body, `href="history/"`) {
		t.Errorf("the form shown again is incomplete: %s", body)
	}
	if len(f.records(t)) != 0 || f.stored(t).Title != "First" {
		t.Error("a refused save left a record or a change")
	}
}

func TestHistoryEditOfARowDeletedMeanwhileIsNotFound(t *testing.T) {
	options, then := hookedOptions()
	f := newHistoryFixture(t, options)
	form := f.form(t)
	*then = func() {
		if _, err := f.sqlDB.Exec(`DELETE FROM history_note`); err != nil {
			t.Errorf("delete: %v", err)
		}
	}
	if code := doRequest(t, f.handler, http.MethodPost, f.path(), form).Code; code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", code)
	}
	if len(f.records(t)) != 0 {
		t.Error("a save that found no row left a record")
	}
}

func TestHistoryRetiresAReplacedFileOnlyAfterTheCommit(t *testing.T) {
	files := newRecordingStore()
	var registry *tango.Registry
	handler, sqlDB, cookie, err := buildFileAdmin(t, func(r *tango.Registry) { registry = r }, logoField(files), admin.WithHistory())
	if err != nil {
		t.Fatal(err)
	}
	createChangeTable(t, sqlDB, registry.Models())
	path, old := createWithLogo(t, handler, sqlDB, cookie, "acme")
	replace := func() int {
		return submitFiles(t, handler, cookie, path, [][2]string{{"Name", "Acme"}, {"Code", "acme"}}, upload{"Logo", "new.png", pngBytes}).Code
	}

	rename := func(from, to string) {
		if _, err := sqlDB.Exec(`ALTER TABLE ` + from + ` RENAME TO ` + to); err != nil {
			t.Fatal(err)
		}
	}
	// Without its table the record cannot be written, so the save rolls back.
	rename("admin_change_record", "moved_away")
	if code := replace(); code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", code)
	}
	if rowLogo(t, sqlDB, "acme") != old || !files.has(t, old) || len(files.deleted) != 1 || files.deleted[0] == old {
		t.Fatalf("a rolled back save: deleted = %v, want only the new file", files.deleted)
	}

	rename("moved_away", "admin_change_record")
	if code := replace(); code != http.StatusFound {
		t.Fatalf("status = %d, want a redirect", code)
	}
	if current := rowLogo(t, sqlDB, "acme"); current == old || files.has(t, old) || !files.has(t, current) {
		t.Fatalf("a saved replacement: key = %q, deleted = %v, want the old file gone", current, files.deleted)
	}
}

func TestHistoryPageListsTheRowsChanges(t *testing.T) {
	f := newHistoryFixture(t, admin.Options{ListDisplay: []string{"Title"}, Labels: map[string]string{"Body": "Main <text>"}})
	if body := doRequest(t, f.handler, http.MethodGet, f.path(), nil).Body.String(); !strings.Contains(body, `href="history/"`) {
		t.Error("the edit page does not link to the history")
	}
	page := func() string {
		response := doRequest(t, f.handler, http.MethodGet, f.path()+"history/", nil)
		if response.Code != http.StatusOK {
			t.Fatalf("history page: status = %d; body: %s", response.Code, response.Body.String())
		}
		return response.Body.String()
	}
	if body := page(); !strings.Contains(body, "No changes yet.") || !strings.Contains(body, "Changes made from the admin.") {
		t.Errorf("the empty page lacks its text: %s", body)
	}

	other := f.note
	other.ID, other.Title = 0, "Other"
	f.create(t, &other)
	f.edit(t, url.Values{"Title": {"<script>x</script>"}, "Body": {"new"}})
	otherForm := f.form(t)
	otherForm.Set("Title", "Other two")
	if code := doRequest(t, f.handler, http.MethodPost, fmt.Sprintf("%s%d/", notePath, other.ID), otherForm).Code; code != http.StatusFound {
		t.Fatalf("edit the other note: status = %d", code)
	}
	if _, err := f.sqlDB.Exec(`UPDATE admin_change_record SET username = $1`, "<b>mallory</b>"); err != nil {
		t.Fatal(err)
	}

	body := page()
	for _, want := range []string{"&lt;b&gt;mallory&lt;/b&gt;", "<div>Title</div><div>Main &lt;text&gt;</div>", "Edited", " UTC", "&lt;script&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q: %s", want, body)
		}
	}
	for _, raw := range []string{"<b>mallory", "<script>x", "Main <text>"} {
		if strings.Contains(body, raw) {
			t.Errorf("%q is not escaped", raw)
		}
	}
	if rows := strings.Count(body, "&lt;b&gt;mallory"); rows != 1 {
		t.Errorf("%d changes listed, want only this row's one", rows)
	}
}

func TestHistoryPageIsPagedNewestFirst(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	meta := f.meta(t, "AdminChangeRecord")
	for i := range 30 {
		record := admin.AdminChangeRecord{
			Username: fmt.Sprintf("user-%02d", i), Model: "historyNote", RowKey: fmt.Sprint(f.note.ID), Action: "edited", Changes: `[]`,
		}
		if err := f.store.Create(context.Background(), meta, &record); err != nil {
			t.Fatal(err)
		}
	}
	first := doRequest(t, f.handler, http.MethodGet, f.path()+"history/", nil).Body.String()
	second := doRequest(t, f.handler, http.MethodGet, f.path()+"history/?page=2", nil).Body.String()

	if !strings.Contains(first, "user-29") || strings.Contains(first, "user-04") || strings.Index(first, "user-29") > strings.Index(first, "user-28") {
		t.Error("the first page does not hold the 25 newest, newest first")
	}
	if !strings.Contains(second, "user-04") || strings.Contains(second, "user-05") || !strings.Contains(first, "page=2") {
		t.Error("the second page does not hold the rest")
	}
}

func TestHistoryPageAccess(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	path := f.path() + "history/"
	if response := performAdminRequest(f.handler, http.MethodGet, path, nil); response.Code != http.StatusFound || !strings.HasPrefix(response.Header().Get("Location"), "/admin/login/") {
		t.Errorf("signed out: status = %d, Location = %q", response.Code, response.Header().Get("Location"))
	}
	for name, missing := range map[string]string{"no such row": notePath + "9999/history/", "not a key": notePath + "abc/history/"} {
		if code := doRequest(t, f.handler, http.MethodGet, missing, nil).Code; code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", name, code)
		}
	}
	if code := doRequest(t, f.handler, http.MethodPost, path, url.Values{}).Code; code != http.StatusMethodNotAllowed {
		t.Errorf("post: status = %d, want 405", code)
	}
	if _, err := f.sqlDB.Exec(`UPDATE admin_user SET is_staff = FALSE`); err != nil {
		t.Fatal(err)
	}
	if code := doRequest(t, f.handler, http.MethodGet, path, nil).Code; code == http.StatusOK {
		t.Error("an account without staff access read the history")
	}
}

func TestHistoryPageTranslates(t *testing.T) {
	f := newHistoryFixture(t, titleFirst, admin.WithMiddleware(adminI18NMiddleware()))
	i18n.RegisterCatalog(adminI18NLocale, map[string]string{
		"admin.history.title": "Historial", "admin.history.scope": "Cambios del admin.", "admin.history.empty": "Sin cambios.",
		"admin.history.when": "Cuándo", "admin.history.who": "Quién", "admin.history.action": "Acción",
		"admin.history.fields": "Cambió", "admin.history.edited": "Editado",
	})
	empty := doRequest(t, f.handler, http.MethodGet, f.path()+"history/", nil).Body.String()
	f.edit(t, url.Values{"Title": {"Second"}})
	listed := doRequest(t, f.handler, http.MethodGet, f.path()+"history/", nil).Body.String()
	if !strings.Contains(empty, "Sin cambios.") {
		t.Error("the empty page is not translated")
	}
	for _, want := range []string{"Historial", "Cambios del admin.", "Cuándo", "Quién", "Acción", "Cambió", "Editado"} {
		if !strings.Contains(listed, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}
