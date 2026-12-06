package migration

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

func TestDefaultSQLRendersNowPerDialect(t *testing.T) {
	testdb.SQLiteOnly(t, "pure rendering test")
	cases := []struct {
		dialect db.Dialect
		kind    string
		want    string
	}{
		{db.Postgres, "now", "now()"},
		{db.Postgres, "now_naive", "(now() AT TIME ZONE 'utc')"},
		{db.MySQL, "now", "(UTC_TIMESTAMP(6))"},
		{db.MySQL, "now_naive", "(UTC_TIMESTAMP(6))"},
		{db.SQLite, "now", "(strftime('%Y-%m-%d %H:%M:%f','now'))"},
		{db.SQLite, "now_naive", "(strftime('%Y-%m-%d %H:%M:%f','now'))"},
	}
	for _, tc := range cases {
		if got := defaultSQL(tc.dialect, "", tc.kind, ""); got != tc.want {
			t.Errorf("defaultSQL(%v, %s) = %q, want %q", tc.dialect, tc.kind, got, tc.want)
		}
	}
}

func TestNowDefaultFitsOnlyTimestampColumns(t *testing.T) {
	testdb.SQLiteOnly(t, "pure validation test")
	ok := []Column{
		{Name: "at", Type: "timestamp", DefaultKind: "now"},
		{Name: "at", Type: "timestamp", Naive: true, DefaultKind: "now_naive"},
	}
	for _, c := range ok {
		if err := validateExact("t", c); err != nil {
			t.Errorf("validateExact(%+v) = %v, want nil", c, err)
		}
	}
	bad := []Column{
		{Name: "n", Type: "integer", DefaultKind: "now"},
		{Name: "at", Type: "timestamp", DefaultKind: "now_naive"},
		{Name: "at", Type: "timestamp", Naive: true, DefaultKind: "now"},
		{Name: "at", Type: "timestamp", DefaultKind: "now", DefaultValue: "x"},
		{Name: "at", Type: "timestamp", DefaultKind: "string", DefaultValue: "x"},
	}
	for _, c := range bad {
		if err := validateExact("t", c); err == nil {
			t.Errorf("validateExact(%+v) = nil, want a refusal", c)
		}
	}
	if err := validateTypedDefault("t", "c", "now", "x"); err == nil {
		t.Error("validateTypedDefault accepted a value on a now default")
	}
	if err := validateTypedDefault("t", "c", "now_naive", ""); err != nil {
		t.Errorf("validateTypedDefault(now_naive) = %v", err)
	}
}

type Stamped struct {
	ID        int `tango:"pk"`
	Title     string
	CreatedAt time.Time `tango:"created"`
	UpdatedAt time.Time `tango:"updated"`
}

type StampedPlain struct {
	ID        int `tango:"pk"`
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func lifecycleMeta(t *testing.T, value any, name string) model.ModelMeta {
	t.Helper()
	r := model.NewRegistry()
	if err := r.Register(value); err != nil {
		t.Fatalf("Register: %v", err)
	}
	meta, _ := r.Get(reflect.TypeOf(value).Name())
	meta.Name = name
	meta.App = "blog"
	return meta
}

func TestAddingTheTagsGeneratesOneAlterColumnDefaultEach(t *testing.T) {
	testdb.SQLiteOnly(t, "pure diff test")
	plain := lifecycleMeta(t, StampedPlain{}, "Event")
	first, err := Diff([]model.ModelMeta{plain}, SchemaState{Tables: map[string]TableState{}})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	state, err := Replay(first)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}

	tagged := lifecycleMeta(t, Stamped{}, "Event")
	got, err := Diff([]model.ModelMeta{tagged}, state)
	if err != nil || len(got) != 1 {
		t.Fatalf("Diff = %+v, %v", got, err)
	}
	wantUp := []Step{
		AlterColumnDefault{Table: "event", Column: "created_at", DefaultKind: "now"},
		AlterColumnDefault{Table: "event", Column: "updated_at", DefaultKind: "now"},
	}
	wantDown := []Step{
		AlterColumnDefault{Table: "event", Column: "updated_at"},
		AlterColumnDefault{Table: "event", Column: "created_at"},
	}
	if !got[0].Reversible || !reflect.DeepEqual(got[0].Up, wantUp) || !reflect.DeepEqual(got[0].Down, wantDown) {
		t.Fatalf("migration =\n%#v\nwant up %#v down %#v", got[0], wantUp, wantDown)
	}

	replayed, err := Replay(append(first, got...))
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	again, err := Diff([]model.ModelMeta{tagged}, replayed)
	if err != nil || len(again) != 0 {
		t.Fatalf("second Diff = %+v, %v; want nothing", again, err)
	}
}

func TestNewTaggedTableCreatesWithTheDefault(t *testing.T) {
	testdb.SQLiteOnly(t, "pure diff test")
	got, err := Diff([]model.ModelMeta{lifecycleMeta(t, Stamped{}, "Event")}, SchemaState{Tables: map[string]TableState{}})
	if err != nil || len(got) != 1 {
		t.Fatalf("Diff = %+v, %v", got, err)
	}
	create := got[0].Up[0].(CreateTable)
	kinds := map[string]string{}
	for _, c := range create.Columns {
		kinds[c.Name] = c.DefaultKind
	}
	if kinds["created_at"] != "now" || kinds["updated_at"] != "now" || kinds["title"] != "" {
		t.Errorf("default kinds = %v", kinds)
	}
}

func readTime(t *testing.T, sqlDB *sql.DB, query string) time.Time {
	t.Helper()
	var at time.Time
	if err := sqlDB.QueryRowContext(context.Background(), query).Scan(&at); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return at
}

func assertRecentUTC(t *testing.T, at time.Time, label string) {
	t.Helper()
	now := time.Now().UTC()
	if at.Before(now.Add(-time.Minute)) || at.After(now.Add(time.Minute)) {
		t.Errorf("%s = %v, want within a minute of %v (UTC)", label, at, now)
	}
}

func nowTable(naive bool) CreateTable {
	kind := "now"
	if naive {
		kind = "now_naive"
	}
	return CreateTable{Table: "events", Columns: []Column{
		{Name: "id", Type: "integer", PrimaryKey: true, Width: 32},
		{Name: "label", Type: "varchar", Length: 20},
		{Name: "at", Type: "timestamp", Naive: naive, DefaultKind: kind},
	}}
}

func TestRawInsertGetsAUTCNow(t *testing.T) {
	for _, naive := range []bool{false, true} {
		name := "timestamptz"
		if naive {
			name = "naive"
		}
		t.Run(name, func(t *testing.T) {
			sqlDB, dialect := testdb.Open(t)
			applyExactSteps(t, sqlDB, dialect, nowTable(naive))
			execExact(t, sqlDB, "INSERT INTO events (label) VALUES ('x')")
			assertRecentUTC(t, readTime(t, sqlDB, "SELECT at FROM events"), "at")
		})
	}
}

func TestAlterColumnDefaultSetsAndDropsNow(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	plain := nowTable(false)
	plain.Columns[2].DefaultKind = ""
	applyExactSteps(t, sqlDB, dialect, plain)

	execExact(t, sqlDB, "INSERT INTO events (label) VALUES ('before')")
	applyExactSteps(t, sqlDB, dialect, AlterColumnDefault{Table: "events", Column: "at", DefaultKind: "now"})
	execExact(t, sqlDB, "INSERT INTO events (label) VALUES ('after')")

	var nulls int
	if err := sqlDB.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM events WHERE at IS NULL").Scan(&nulls); err != nil || nulls != 1 {
		t.Fatalf("rows with a NULL at = %d, %v; want exactly the earlier one (no backfill)", nulls, err)
	}
	assertRecentUTC(t, readTime(t, sqlDB, "SELECT at FROM events WHERE label = 'after'"), "at")

	applyExactSteps(t, sqlDB, dialect, AlterColumnDefault{Table: "events", Column: "at"})
	execExact(t, sqlDB, "INSERT INTO events (label) VALUES ('dropped')")
	if err := sqlDB.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM events WHERE at IS NULL").Scan(&nulls); err != nil || nulls != 2 {
		t.Fatalf("rows with a NULL at = %d, %v; want 2 after dropping the default", nulls, err)
	}
}

func TestNowDefaultMessageForOldMySQL(t *testing.T) {
	testdb.SQLiteOnly(t, "pure version test")
	for version, ok := range map[string]bool{
		"8.0.12": false, "8.0.13": true, "8.4.0": true, "5.7.44": false,
		"9.1.0": true, "8.0.36-log": true, "10.11.2-MariaDB": true,
	} {
		if got := mysqlAllowsExpressionDefault(version); got != ok {
			t.Errorf("mysqlAllowsExpressionDefault(%q) = %v, want %v", version, got, ok)
		}
	}
	if !strings.Contains(errMySQLTooOldForNow("5.7.44").Error(), "8.0.13") {
		t.Error("the old-MySQL error does not name 8.0.13")
	}
}
