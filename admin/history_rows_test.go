package admin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/querycount"
	"github.com/angvp/tango/testdb"
)

// Three levels deleted for good.
type histShow struct {
	ID   int64 `tango:"pk"`
	Name string
}

type histSeat struct {
	ID       int64 `tango:"pk"`
	Guest    string
	Paid     bool
	Show     int64 `tango:"fk=histShow"`
	Previous int64 `tango:"fk=histSeat"`
}

type histDrink struct {
	ID   int64 `tango:"pk"`
	Name string
	Seat int64 `tango:"fk=histSeat"`
}

// Two levels that go to the trash, the second with a text key.
type histAlbum struct {
	ID        int64 `tango:"pk"`
	Name      string
	DeletedAt time.Time `tango:"deleted"`
}

type histTrack struct {
	Code      string `tango:"pk"`
	Name      string
	Album     int64     `tango:"fk=histAlbum"`
	DeletedAt time.Time `tango:"deleted"`
}

// histLoan has no trash, so a histAlbum it points at cannot be deleted.
type histLoan struct {
	ID    int64 `tango:"pk"`
	Album int64 `tango:"fk=histAlbum"`
}

func histSpecs() []bulkSpec {
	return []bulkSpec{
		{histShow{}, admin.Options{ListDisplay: []string{"Name"}, Label: "Name"}},
		{histSeat{}, admin.Options{ListDisplay: []string{"Guest"}, HistoryValues: []string{"Paid", "Show"}, BulkDelete: true}},
		{histDrink{}, admin.Options{ListDisplay: []string{"Name"}}},
		{histAlbum{}, admin.Options{ListDisplay: []string{"Name"}, BulkDelete: true}},
		{histTrack{}, admin.Options{ListDisplay: []string{"Name"}}},
		{histLoan{}, admin.Options{}},
	}
}

func newHistoryAdmin(t *testing.T, specs []bulkSpec, opts ...admin.Option) historyFixture {
	t.Helper()
	registry := tango.NewRegistry()
	for _, spec := range specs {
		if err := registry.Models().Register(spec.value); err != nil {
			t.Fatalf("register %T: %v", spec.value, err)
		}
		if err := registry.Admin().Register(spec.value, spec.options); err != nil {
			t.Fatalf("register admin %T: %v", spec.value, err)
		}
	}
	sqlDB, store := migratedAdminDB(t, registry)
	seedAdminAccountAndSession(t, sqlDB, store)
	store.UseModels(registry.Models())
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
	return historyFixture{handler: handler, sqlDB: sqlDB, store: store, models: registry.Models()}
}

// seed creates row, a pointer to a model, straight through the store.
func (f historyFixture) seed(t *testing.T, rows ...any) {
	t.Helper()
	for _, row := range rows {
		name := reflect.TypeOf(row).Elem().Name()
		if err := f.store.Create(context.Background(), f.meta(t, name), row); err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
	}
}

func (f historyFixture) post(t *testing.T, path string, form url.Values, want int) string {
	t.Helper()
	if form == nil {
		form = url.Values{}
	}
	response := doRequest(t, f.handler, http.MethodPost, path, form)
	if response.Code != want {
		t.Fatalf("POST %s: status = %d, want %d; body: %s", path, response.Code, want, response.Body.String())
	}
	return response.Header().Get("Location")
}

func (f historyFixture) page(t *testing.T, path string) string {
	t.Helper()
	response := doRequest(t, f.handler, http.MethodGet, path, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("GET %s: status = %d; body: %s", path, response.Code, response.Body.String())
	}
	return response.Body.String()
}

// summaries is each record as "action model key label", with "< origin key
// label" when another row took it along, oldest first.
func (f historyFixture) summaries(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, r := range f.records(t) {
		line := fmt.Sprintf("%s %s %s %s", r.Action, r.Model, r.RowKey, r.Label)
		if r.OriginModel != "" {
			line += fmt.Sprintf(" < %s %s %s", r.OriginModel, r.OriginKey, r.OriginLabel)
		}
		out = append(out, line)
	}
	return out
}

func expectRecords(t *testing.T, f historyFixture, want ...string) {
	t.Helper()
	got := f.summaries(t)
	if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Fatalf("records:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestHistoryRecordsACreate(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histShow{Name: "Before"})
	f.post(t, "/admin/hist_show/new/", url.Values{"Name": {"Opening"}}, http.StatusFound)
	// The button beside a foreign key opens the same page with a way back.
	back := f.post(t, "/admin/hist_show/new/?_tango_admin_preselect_field=Show&next=%2Fadmin%2Fhist_seat%2Fnew%2F", url.Values{"Name": {"Quick"}}, http.StatusFound)

	expectRecords(t, f, "created histShow 2 Opening", "created histShow 3 Quick")
	if !strings.Contains(back, "/admin/hist_seat/new/") || !strings.Contains(back, "=3") {
		t.Errorf("Location = %q, want the seat form with the new show chosen", back)
	}
}

func TestHistoryDoesNotRefuseARowWithoutAKey(t *testing.T) {
	testdb.SQLiteOnly(t, "only SQLite stores a row whose text primary key is NULL")
	f := newHistoryAdmin(t, histSpecs())
	f.post(t, "/admin/hist_track/new/", url.Values{"Name": {"One"}}, http.StatusFound)
	if got := f.records(t); len(got) != 1 || got[0].Label != "One" {
		t.Errorf("records = %+v, want one for the row", got)
	}
}

func TestHistoryCreateAndItsRecordAreStoredTogether(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	if _, err := f.sqlDB.Exec(`DROP TABLE admin_change_record`); err != nil {
		t.Fatal(err)
	}
	f.seed(t, &histShow{Name: "Kept"})
	f.post(t, "/admin/hist_show/new/", url.Values{"Name": {"Opening"}}, http.StatusInternalServerError)
	f.post(t, "/admin/hist_show/1/delete/", nil, http.StatusInternalServerError)
	if n := countRows(t, f.sqlDB, "hist_show"); n != 1 {
		t.Errorf("%d shows, want only the one there was", n)
	}
}

func TestHistoryRefusedCreateLeavesNoRecord(t *testing.T) {
	f := newHistoryFixture(t, titleFirst)
	form := f.form(t)
	response := doRequest(t, f.handler, http.MethodPost, notePath+"new/", form)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), ">Ana</option>") {
		t.Fatalf("status = %d, want 422 with the whole form", response.Code)
	}
	if strings.Contains(response.Body.String(), `href="history/"`) {
		t.Error("the page of a new row links to a history")
	}
	expectRecords(t, f)
}

func TestHistoryRecordsADeleteAndItsCascade(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histShow{Name: "Gala"}, &histShow{Name: "Other"},
		&histSeat{Guest: "Ana", Paid: true, Show: 1}, &histSeat{Guest: "Beto", Show: 1}, &histSeat{Guest: "Caro", Show: 2},
		&histDrink{Name: "Malbec", Seat: 1})

	f.post(t, "/admin/hist_show/1/delete/", nil, http.StatusFound)

	expectRecords(t, f,
		"deleted histShow 1 Gala",
		"deleted histSeat 1 Ana < histShow 1 Gala",
		"deleted histDrink 1 Malbec < histShow 1 Gala",
		"deleted histSeat 2 Beto < histShow 1 Gala")
	if got := f.records(t)[1].Changes; !strings.Contains(got, `"true"`) || !strings.Contains(got, `"Gala (1)"`) {
		t.Errorf("the seat's last values = %s", got)
	}
	if n := countRows(t, f.sqlDB, "hist_seat"); n != 1 {
		t.Errorf("%d seats left, want 1", n)
	}

	// The page of a row that is gone still answers.
	body := f.page(t, "/admin/hist_seat/1/history/")
	for _, want := range []string{"This hist seat is deleted: Ana", "Deleted", "Together with hist show: Gala", "Paid: Yes", "Show: Gala (1)"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q: %s", want, body)
		}
	}
	if strings.Contains(body, `href="/admin/hist_seat/1/"`) {
		t.Error("the page links to the edit page of a row that is gone")
	}
	if code := doRequest(t, f.handler, http.MethodGet, "/admin/hist_seat/99/history/", nil).Code; code != http.StatusNotFound {
		t.Errorf("neither row nor records: status = %d, want 404", code)
	}
}

func TestHistoryOfACircularCascade(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histShow{Name: "Gala"}, &histSeat{Guest: "Ana", Show: 1}, &histSeat{Guest: "Beto", Show: 1, Previous: 1})
	if _, err := f.sqlDB.Exec(`UPDATE hist_seat SET previous = 2 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	f.post(t, "/admin/hist_show/1/delete/", nil, http.StatusFound)
	// Each seat once, in the order the database finds them.
	got := f.summaries(t)
	slices.Sort(got)
	if want := []string{"deleted histSeat 1 Ana < histShow 1 Gala", "deleted histSeat 2 Beto < histShow 1 Gala", "deleted histShow 1 Gala"}; !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
}

func TestHistoryRecordsTheTrash(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histAlbum{Name: "Blue"}, &histTrack{Code: "a 1", Name: "One", Album: 1}, &histTrack{Code: "b", Name: "Two", Album: 1})
	f.post(t, "/admin/hist_track/b/delete/", nil, http.StatusFound)
	f.post(t, "/admin/hist_album/1/delete/", nil, http.StatusFound)

	want := []string{"deleted histTrack b Two", "deleted histAlbum 1 Blue", "deleted histTrack a 1 One < histAlbum 1 Blue"}
	expectRecords(t, f, want...)
	if body := f.page(t, "/admin/hist_album/1/history/"); !strings.Contains(body, "This hist album is deleted: Blue") {
		t.Errorf("the page does not say the album is deleted: %s", body)
	}

	// A track cannot come back before its album, and a live row not at all.
	f.post(t, "/admin/hist_track/b/restore/", nil, http.StatusConflict)
	f.post(t, "/admin/hist_album/7/restore/", nil, http.StatusNotFound)
	f.post(t, "/admin/hist_album/1/delete/", nil, http.StatusNotFound)
	expectRecords(t, f, want...)

	f.post(t, "/admin/hist_album/1/restore/", nil, http.StatusFound)
	want = append(want, "restored histAlbum 1 Blue", "restored histTrack a 1 One < histAlbum 1 Blue")
	expectRecords(t, f, want...)
	f.post(t, "/admin/hist_album/1/restore/", nil, http.StatusNotFound)
	expectRecords(t, f, want...)

	if body := f.page(t, "/admin/hist_track/a%201/history/"); strings.Count(body, "Together with hist album: Blue") != 2 || !strings.Contains(body, "Restored") {
		t.Errorf("the track's page: %s", body)
	}
}

func TestHistoryRefusedDeleteLeavesNoRecord(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histAlbum{Name: "Blue"}, &histTrack{Code: "a", Name: "One", Album: 1}, &histLoan{Album: 1})
	f.post(t, "/admin/hist_album/1/delete/", nil, http.StatusConflict)
	f.post(t, "/admin/hist_album/delete-selected/", bulkForm(1, 1), http.StatusBadRequest)
	expectRecords(t, f)
	// A row in the trash without records still has a page.
	if _, err := f.sqlDB.Exec(`UPDATE hist_track SET deleted_at = $1`, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if body := f.page(t, "/admin/hist_track/a/history/"); !strings.Contains(body, "This hist track is deleted: One") || !strings.Contains(body, "No changes yet.") {
		t.Errorf("the page of a trashed row without records: %s", body)
	}
}

func TestHistoryRecordsEachSelectedRowOnce(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histShow{Name: "Gala"}, &histSeat{Guest: "Ana", Show: 1}, &histSeat{Guest: "Beto", Show: 1, Previous: 1},
		&histSeat{Guest: "Caro", Show: 1, Previous: 1}, &histDrink{Name: "Malbec", Seat: 2})

	f.post(t, "/admin/hist_seat/delete-selected/", bulkForm(2, 1, 99), http.StatusBadRequest)
	expectRecords(t, f)

	// Deleting seat 1 takes seats 2 and 3 along; seat 2 is selected too.
	f.post(t, "/admin/hist_seat/delete-selected/", bulkForm(2, 1, 2), http.StatusFound)
	expectRecords(t, f,
		"deleted histSeat 1 Ana", "deleted histSeat 2 Beto",
		"deleted histDrink 1 Malbec < histSeat 1 Ana", "deleted histSeat 3 Caro < histSeat 1 Ana")
}

func TestHistoryLeavesOutAModelWithNoHistory(t *testing.T) {
	specs := histSpecs()
	specs[0].options.NoHistory = true
	specs[2].options.NoHistory = true
	counter := querycount.Attach(t)
	f := newHistoryAdmin(t, specs)
	f.seed(t, &histShow{Name: "Secret gala"}, &histSeat{Guest: "Ana", Show: 1}, &histDrink{Name: "Malbec", Seat: 1})

	f.post(t, "/admin/hist_show/new/", url.Values{"Name": {"Other"}}, http.StatusFound)
	f.post(t, "/admin/hist_show/2/", url.Values{"Name": {"Renamed"}}, http.StatusFound)
	expectRecords(t, f)
	if strings.Contains(f.page(t, "/admin/hist_show/1/"), `href="history/"`) {
		t.Error("the edit page links to a history that is not kept")
	}
	if code := doRequest(t, f.handler, http.MethodGet, "/admin/hist_show/1/history/", nil).Code; code != http.StatusNotFound {
		t.Errorf("history page: status = %d, want 404", code)
	}

	counter.Reset()
	f.post(t, "/admin/hist_show/1/delete/", nil, http.StatusFound)
	// The seat has a history, and names the row it went with by its key alone.
	expectRecords(t, f, "deleted histSeat 1 Ana < histShow 1 ")
	for _, statement := range counter.Statements() {
		if strings.HasPrefix(statement, "SELECT") && strings.Contains(statement, "FROM") && strings.Contains(statement, "hist_drink") && strings.Contains(statement, "name") {
			t.Errorf("a row without a history was read: %s", statement)
		}
	}
}

func TestHistoryValues(t *testing.T) {
	options := titleFirst
	options.HistoryValues = []string{"Body", "Pinned", "Price", "StartsAt", "Settings", "HistoryOwner", "Cost"}
	f := newHistoryFixture(t, options)
	long := strings.Repeat("ñ", 600)

	f.edit(t, url.Values{
		"Title": {"Not declared"}, "Body": {long}, "Pinned": {"on"}, "Price": {"10"}, "StartsAt": {""},
		"Settings": {`{"c": 3}`}, "HistoryOwner": {""}, "Cost": {"13"},
	})
	f.edit(t, url.Values{"Body": {long + "x"}})

	records := f.records(t)
	if len(records) != 2 {
		t.Fatalf("%d records, want 2: a change past the cut is a change", len(records))
	}
	type change struct {
		Field         string
		Before, After *string
		BeforeCut     bool `json:"before_cut"`
		AfterCut      bool `json:"after_cut"`
	}
	var changes []change
	if err := json.Unmarshal([]byte(records[0].Changes), &changes); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]string{}
	for _, c := range changes {
		if c.Before == nil || c.After == nil {
			got[c.Field] = [2]string{"by name", "by name"}
			continue
		}
		got[c.Field] = [2]string{*c.Before, *c.After}
		if c.AfterCut != (c.Field == "Body") || c.BeforeCut {
			t.Errorf("%s: cut = %v, %v", c.Field, c.BeforeCut, c.AfterCut)
		}
	}
	settings := got["Settings"]
	delete(got, "Settings")
	want := map[string][2]string{
		"Title": {"by name", "by name"}, "Body": {"two\r\nlines", long[:500*len("ñ")]}, "Pinned": {"false", "true"},
		"Price": {"9.99", "10"}, "StartsAt": {"2026-05-04 10:30:00 UTC", ""}, "HistoryOwner": {"Ana (1)", ""}, "Cost": {"12.50", "13.00"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("values = %q\nwant %q", got, want)
	}
	// Each database spells a JSON document in its own way.
	if !strings.Contains(settings[0], `"a"`) || !strings.Contains(settings[1], `"c"`) {
		t.Errorf("Settings = %q", settings)
	}
	if strings.Contains(records[0].Changes, "Not declared") || strings.Contains(records[0].Changes, "First") {
		t.Error("the value of a field that is not declared was stored")
	}

	body := f.page(t, f.path()+"history/")
	for _, part := range []string{"Pinned: No → Yes", "Cost: 12.50 → 13.00", "History Owner: Ana (1) → —", "ñ… (cut)", "<div>Title</div>"} {
		if !strings.Contains(body, part) {
			t.Errorf("the page lacks %q", part)
		}
	}
}

func TestHistoryValuesOfACreateAndADelete(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histShow{Name: "Gala"})
	f.post(t, "/admin/hist_seat/new/", url.Values{"Guest": {"Ana"}, "Paid": {"on"}, "Show": {"1"}}, http.StatusFound)
	f.post(t, "/admin/hist_seat/1/delete/", nil, http.StatusFound)
	records := f.records(t)
	if len(records) != 2 {
		t.Fatalf("%d records, want 2", len(records))
	}
	for i, side := range []string{"after", "before"} {
		var changes []map[string]any
		if err := json.Unmarshal([]byte(records[i].Changes), &changes); err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{{"field": "Paid", side: "true"}, {"field": "Show", side: "Gala (1)"}}
		if !reflect.DeepEqual(changes, want) {
			t.Errorf("%s = %v, want %v", records[i].Action, changes, want)
		}
	}
}

// A Display function belongs to the host and may read the database. It runs
// before the transaction, never inside, where it could wait for ever for the
// one connection an in-memory SQLite has.
func TestHistoryNeverRunsADisplayFunctionInsideTheTransaction(t *testing.T) {
	specs := histSpecs()
	var f historyFixture
	badge := func(ctx context.Context, row any) admin.Display {
		seat := row.(*histSeat)
		var show histShow
		if err := f.store.Get(ctx, f.meta(t, "histShow"), seat.Show, &show); err != nil {
			return admin.Display{Text: "?"}
		}
		return admin.Display{Text: seat.Guest + " at " + show.Name}
	}
	specs[1].options = admin.Options{
		ListDisplay: []string{"Badge"}, Labels: map[string]string{"Badge": "Badge"},
		Display: map[string]admin.DisplayFunc{"Badge": badge}, Label: "Guest",
	}
	f = newHistoryAdmin(t, specs)
	f.seed(t, &histShow{Name: "Gala"})
	seat := url.Values{"Guest": {"Ana"}, "Show": {"1"}}
	f.post(t, "/admin/hist_seat/new/", seat, http.StatusFound)
	seat.Set("Guest", "Beto")
	f.post(t, "/admin/hist_seat/1/", seat, http.StatusFound)
	f.post(t, "/admin/hist_seat/1/delete/", nil, http.StatusFound)
	f.seed(t, &histSeat{Guest: "Caro", Show: 1})
	f.post(t, "/admin/hist_show/1/delete/", nil, http.StatusFound)
	expectRecords(t, f, "created histSeat 1 Ana", "edited histSeat 1 Beto at Gala", "deleted histSeat 1 Beto at Gala",
		"deleted histShow 1 Gala", "deleted histSeat 2 Caro < histShow 1 Gala")
}

func TestHistoryGeneralPage(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	if err := admin.CreateAccount(context.Background(), f.store, "beta", "secret"); err != nil {
		t.Fatal(err)
	}
	f.seed(t, &histShow{Name: "Gala"})
	f.post(t, "/admin/hist_show/1/delete/", nil, http.StatusFound)
	add := func(n int, record admin.AdminChangeRecord) {
		for i := range n {
			copied := record
			copied.Label = fmt.Sprintf("%s-%02d", record.Label, i)
			copied.Changes = `[]`
			f.seed(t, &copied)
		}
	}
	add(30, admin.AdminChangeRecord{AccountID: 2, Username: "beta", Model: "histSeat", RowKey: "5", Label: "seat", Action: "edited"})
	add(2, admin.AdminChangeRecord{AccountID: 1, Username: "admin", Model: "histSeat", RowKey: "6", Label: "mine", Action: "edited"})
	add(1, admin.AdminChangeRecord{AccountID: 9, Username: "left", Model: "OldName", RowKey: "7", Label: "renamed", Action: "imported"})

	const path = "/admin/_history/"
	first := f.page(t, path)
	for _, want := range []string{`<a href="/admin/hist_seat/6/history/" class="underline">mine-01</a>`, "renamed-00", "OldName", "imported", "Key: 6", "Change history", `aria-current="page"`, "?page=2"} {
		if !strings.Contains(first, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(first, "/7/history/") {
		t.Error("a model that is not registered is linked")
	}
	if strings.Index(first, "renamed-00") > strings.Index(first, "mine-01") {
		t.Error("the newest change is not first")
	}
	if last := f.page(t, path+"?page=2"); !strings.Contains(last, `<a href="/admin/hist_show/1/history/" class="underline">Gala</a>`) {
		t.Error("a deleted row is not reachable from the page")
	}

	seats := f.page(t, path+"?model=histSeat")
	if strings.Contains(seats, "renamed-00") || !strings.Contains(seats, "mine-01") || !strings.Contains(seats, "?model=histSeat&amp;page=2") {
		t.Error("the model filter does not hold, or its page links lose it")
	}
	if beta := f.page(t, path+"?account=2"); strings.Contains(beta, "mine-01") || !strings.Contains(beta, "seat-29") || !strings.Contains(beta, `<option value="2" selected>beta</option>`) {
		t.Error("the account filter does not hold")
	}
	if both := f.page(t, path+"?model=histSeat&account=1"); !strings.Contains(both, "mine-01") || strings.Contains(both, "seat-29") || strings.Contains(both, "Gala</a>") {
		t.Error("the two filters do not hold together")
	}
	if none := f.page(t, path+"?model=histDrink"); !strings.Contains(none, "No changes match the selected filters.") {
		t.Error("an empty selection is not explained")
	}
	for _, bad := range []string{"?model=nope", "?account=abc", "?account=99", "?page=x"} {
		if body := f.page(t, path+bad); !strings.Contains(body, "renamed-00") {
			t.Errorf("%s was not ignored", bad)
		}
	}
	if nav := f.page(t, "/admin/hist_show/"); !strings.Contains(nav, `href="/admin/_history/"`) {
		t.Error("the navigation does not list the page")
	}

	if code := doRequest(t, f.handler, http.MethodPost, path, url.Values{}).Code; code != http.StatusMethodNotAllowed {
		t.Errorf("post: status = %d, want 405", code)
	}
	if code := performAdminRequest(f.handler, http.MethodGet, path, nil).Code; code != http.StatusFound {
		t.Errorf("signed out: status = %d, want a redirect", code)
	}
	if _, err := f.sqlDB.Exec(`UPDATE admin_user SET is_staff = FALSE`); err != nil {
		t.Fatal(err)
	}
	if code := doRequest(t, f.handler, http.MethodGet, path, nil).Code; code != http.StatusForbidden {
		t.Errorf("without staff access: status = %d, want 403", code)
	}
}

func TestNoHistoryNoGeneralPage(t *testing.T) {
	handler, _ := buildProductAdmin(t)
	if code := doRequest(t, handler, http.MethodGet, "/admin/_history/", nil).Code; code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", code)
	}
	if strings.Contains(doRequest(t, handler, http.MethodGet, crudBasePath, nil).Body.String(), "_history") {
		t.Error("the navigation lists a history that is not kept")
	}
}

// The reads of both pages are answered by an index, not by a full scan, once
// the table is large enough for the planner to care.
func TestHistoryReadsUseAnIndex(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	rows := make([]admin.AdminChangeRecord, 5000)
	for i := range rows {
		rows[i] = admin.AdminChangeRecord{
			AccountID: int64(i % 50), Username: "u", Model: fmt.Sprintf("m%d", i%50), RowKey: fmt.Sprint(i), Action: "edited", Changes: `[]`,
		}
	}
	if err := f.store.CreateMany(context.Background(), f.meta(t, "AdminChangeRecord"), &rows); err != nil {
		t.Fatal(err)
	}
	analyze := map[db.Dialect]string{db.SQLite: "ANALYZE", db.Postgres: "ANALYZE", db.MySQL: "ANALYZE TABLE admin_change_record"}
	if _, err := f.sqlDB.Exec(analyze[testdb.Dialect()]); err != nil {
		t.Fatal(err)
	}
	explain := map[db.Dialect]string{db.SQLite: "EXPLAIN QUERY PLAN ", db.Postgres: "EXPLAIN ", db.MySQL: "EXPLAIN FORMAT=TREE "}[testdb.Dialect()]
	for name, where := range map[string]string{
		"every change": "", "one model": "WHERE model = 'm7'", "one account": "WHERE account_id = 7",
		"one row": "WHERE model = 'm7' AND row_key = '7'",
	} {
		result, err := f.sqlDB.Query(explain + "SELECT id, changes FROM admin_change_record " + where + " ORDER BY id DESC LIMIT 25")
		if err != nil {
			t.Fatal(err)
		}
		columns, _ := result.Columns()
		plan := ""
		for result.Next() {
			cells := make([]any, len(columns))
			for i := range cells {
				cells[i] = new(any)
			}
			if err := result.Scan(cells...); err != nil {
				t.Fatal(err)
			}
			for _, cell := range cells {
				if raw, ok := (*cell.(*any)).([]byte); ok {
					plan += string(raw) + " "
				} else {
					plan += fmt.Sprint(*cell.(*any)) + " "
				}
			}
			plan += "\n"
		}
		_ = result.Close()
		full := strings.Contains(plan, "Seq Scan") || strings.Contains(plan, "Table scan") ||
			where != "" && strings.Contains(plan, "SCAN admin_change_record")
		if full {
			t.Errorf("%s reads the whole table:\n%s", name, plan)
		}
	}
}

func TestPurgeHistory(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	ctx := context.Background()
	cutoff := time.Date(2026, 3, 1, 0, 0, 0, 0, time.FixedZone("", -3*3600))
	fill := func() {
		for i, at := range []time.Time{cutoff.Add(-time.Hour), cutoff.Add(-time.Microsecond), cutoff, cutoff.Add(time.Hour)} {
			f.store.UseClock(func() time.Time { return at })
			f.seed(t, &admin.AdminChangeRecord{Label: fmt.Sprint(i), Model: "histShow", RowKey: "1", Action: "edited", Changes: `[]`})
		}
	}
	fill()
	if n, err := admin.PurgeHistory(ctx, f.store, cutoff); err != nil || n != 2 {
		t.Fatalf("PurgeHistory = %d, %v; want 2", n, err)
	}
	left := []string{}
	for _, r := range f.records(t) {
		left = append(left, r.Label)
	}
	if !reflect.DeepEqual(left, []string{"2", "3"}) {
		t.Fatalf("left = %v, want the ones at and after the instant", left)
	}

	// Inside a transaction it is undone with it.
	err := f.store.InTx(ctx, func(tx *db.Store) error {
		if n, err := admin.PurgeHistory(ctx, tx, cutoff.Add(24*time.Hour)); err != nil || n != 2 {
			t.Errorf("in a transaction: %d, %v; want 2", n, err)
		}
		return context.Canceled
	})
	if err != context.Canceled || len(f.records(t)) != 2 {
		t.Errorf("after the rollback: %v, %d records; want 2", err, len(f.records(t)))
	}

	if _, err := f.sqlDB.Exec(`DROP TABLE admin_change_record`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.PurgeHistory(ctx, f.store, cutoff); err == nil {
		t.Error("without the table: want an error")
	}
	if _, err := admin.PurgeHistory(ctx, nil, cutoff); err == nil {
		t.Error("nil store: want an error")
	}
}

func TestStoreCascadesTheSameForHostCode(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histShow{Name: "Gala"}, &histSeat{Guest: "Ana", Show: 1}, &histAlbum{Name: "Blue"}, &histTrack{Code: "a", Name: "One", Album: 1})
	ctx := context.Background()
	for _, err := range []error{
		f.store.Delete(ctx, f.meta(t, "histShow"), int64(1)),
		f.store.Delete(ctx, f.meta(t, "histAlbum"), int64(1)),
		f.store.Restore(ctx, f.meta(t, "histAlbum"), int64(1)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	expectRecords(t, f)
	if n := countRows(t, f.sqlDB, "hist_seat"); n != 0 {
		t.Errorf("%d seats left, want 0", n)
	}
}

// A transaction that reads before it writes is refused by SQLite when another
// connection wrote in between, so a create must not start with its read.
func TestHistoryCreatesAtTheSameTime(t *testing.T) {
	f := newHistoryAdmin(t, histSpecs())
	f.seed(t, &histShow{Name: "Gala"})
	const creates = 24
	codes := make(chan int, creates)
	for i := range creates {
		go func() {
			codes <- doRequest(t, f.handler, http.MethodPost, "/admin/hist_seat/new/", url.Values{"Guest": {fmt.Sprint(i)}, "Show": {"1"}}).Code
		}()
	}
	for range creates {
		if code := <-codes; code != http.StatusFound {
			t.Errorf("status = %d, want a redirect", code)
		}
	}
	if n := len(f.records(t)); n != creates {
		t.Errorf("%d records, want %d", n, creates)
	}
}
