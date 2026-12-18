package tasks_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/migrationtest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/tasks"
	"github.com/angvp/tango/testdb"
)

type welcome struct {
	AccountID int64  `json:"account_id"`
	Name      string `json:"name"`
}

func noop(context.Context, welcome) error { return nil }

func taskMeta(t *testing.T) model.ModelMeta {
	t.Helper()
	registry := model.NewRegistry()
	if err := registry.Register(tasks.TaskRecord{}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	meta, _ := registry.Get("TaskRecord")
	return meta
}

func migratedStore(t *testing.T) *db.Store {
	t.Helper()
	sqlDB, dialect := testdb.Open(t)
	migrationtest.Apply(t, sqlDB, dialect, []model.ModelMeta{taskMeta(t)})
	return db.NewStore(sqlDB, dialect)
}

func queued(t *testing.T, store *db.Store) []tasks.TaskRecord {
	t.Helper()
	var rows []tasks.TaskRecord
	if err := store.List(context.Background(), taskMeta(t), db.Query{}, &rows); err != nil {
		t.Fatalf("List: %v", err)
	}
	return rows
}

func TestEnqueueStoresKindAndJSONPayloadDueNow(t *testing.T) {
	store := migratedStore(t)
	kind := tasks.Define("welcome", noop)
	before := time.Now().Add(-time.Second)

	if err := kind.Enqueue(context.Background(), store, welcome{AccountID: 7, Name: "Ana"}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	rows := queued(t, store)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	got := rows[0]
	if got.Kind != "welcome" || got.Payload != `{"account_id":7,"name":"Ana"}` || got.Attempts != 0 {
		t.Fatalf("row = %+v", got)
	}
	if got.RunAt.Before(before) || got.RunAt.After(time.Now().Add(time.Second)) || got.CreatedAt.IsZero() {
		t.Fatalf("RunAt = %v, CreatedAt = %v, want about now", got.RunAt, got.CreatedAt)
	}
}

func TestEnqueueDelayed(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	cases := map[string]struct {
		option   tasks.EnqueueOption
		min, max time.Time
	}{
		"at":    {tasks.At(at), at, at},
		"after": {tasks.After(time.Hour), time.Now().Add(59 * time.Minute), time.Now().Add(61 * time.Minute)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store := migratedStore(t)
			if err := tasks.Define("welcome", noop).Enqueue(context.Background(), store, welcome{}, tc.option); err != nil {
				t.Fatalf("Enqueue: %v", err)
			}
			if got := queued(t, store)[0].RunAt; got.Before(tc.min) || got.After(tc.max) {
				t.Fatalf("RunAt = %v, want within %v..%v", got, tc.min, tc.max)
			}
		})
	}
}

func TestEnqueueFollowsTheHostsTransaction(t *testing.T) {
	store := migratedStore(t)
	kind := tasks.Define("welcome", noop)
	boom := errors.New("boom")

	err := store.InTx(context.Background(), func(tx *db.Store) error {
		if err := kind.Enqueue(context.Background(), tx, welcome{}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("InTx = %v, want boom", err)
	}
	if rows := queued(t, store); len(rows) != 0 {
		t.Fatalf("rows after rollback = %d, want 0", len(rows))
	}
}

func TestEnqueueRefusesBadInput(t *testing.T) {
	store := migratedStore(t)
	ctx := context.Background()

	for name, kind := range map[string]string{"blank": " ", "too long": strings.Repeat("k", 101)} {
		if err := tasks.Define(kind, noop).Enqueue(ctx, store, welcome{}); !errors.Is(err, tasks.ErrInvalidKind) {
			t.Errorf("%s kind: err = %v, want ErrInvalidKind", name, err)
		}
	}
	if err := tasks.Define("welcome", noop).Enqueue(ctx, nil, welcome{}); err == nil {
		t.Error("nil store: want an error")
	}
	unencodable := tasks.Define("bad", func(context.Context, chan int) error { return nil })
	if err := unencodable.Enqueue(ctx, store, make(chan int)); err == nil {
		t.Error("unencodable payload: want an error")
	}
	if rows := queued(t, store); len(rows) != 0 {
		t.Fatalf("rows = %d, want 0", len(rows))
	}
}

func kinds(all ...tango.TaskKind) tango.App {
	return tango.NewApp("host", func(registry *tango.Registry) error {
		for _, kind := range all {
			if err := registry.RegisterTaskKind(kind); err != nil {
				return err
			}
		}
		return nil
	})
}

func build(t *testing.T, apps ...tango.App) (*tango.Registry, error) {
	t.Helper()
	registry, err := tango.BuildRegistry(tango.Config{InstalledApps: apps})
	if err != nil {
		t.Fatalf("BuildRegistry: %v", err)
	}
	return registry, registry.RunRegistration()
}

func TestNewRegistersTheModelAndTheWorker(t *testing.T) {
	registry, err := build(t, tasks.New(testdb.Store(t)), kinds(tasks.Define("welcome", noop)))
	if err != nil {
		t.Fatalf("RunRegistration: %v", err)
	}
	if _, ok := registry.Models().Get("TaskRecord"); !ok {
		t.Fatal("TaskRecord is not registered")
	}
	if len(registry.Lifecycles()) != 1 || len(registry.TaskKinds()) != 1 {
		t.Fatalf("lifecycles = %d, kinds = %d, want 1 and 1", len(registry.Lifecycles()), len(registry.TaskKinds()))
	}
}

func TestRegisterTaskKindRefusesBadKinds(t *testing.T) {
	cases := map[string]struct {
		kinds []tango.TaskKind
		want  error
	}{
		"blank":      {[]tango.TaskKind{tasks.Define("", noop)}, tasks.ErrInvalidKind},
		"too long":   {[]tango.TaskKind{tasks.Define(strings.Repeat("k", 101), noop)}, tasks.ErrInvalidKind},
		"duplicate":  {[]tango.TaskKind{tasks.Define("a", noop), tasks.Define("a", noop)}, tango.ErrDuplicateTaskKind},
		"no handler": {[]tango.TaskKind{tasks.Define[welcome]("a", nil)}, tasks.ErrNoHandler},
		"nil":        {[]tango.TaskKind{nil}, tango.ErrNilTaskKind},
	}
	for name, tc := range cases {
		if _, err := build(t, kinds(tc.kinds...)); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
}

func TestEnqueueTreatsTheZeroTimeAsNow(t *testing.T) {
	store := migratedStore(t)
	if err := tasks.Define("welcome", noop).Enqueue(context.Background(), store, welcome{}, tasks.At(time.Time{})); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if queued(t, store)[0].RunAt.IsZero() {
		t.Fatal("RunAt is zero: the Task would never be due")
	}
}

func TestNilKindIsRefused(t *testing.T) {
	var kind *tasks.Kind[welcome]
	if err := kind.Enqueue(context.Background(), testdb.Store(t), welcome{}); !errors.Is(err, tasks.ErrInvalidKind) {
		t.Errorf("Enqueue = %v, want ErrInvalidKind", err)
	}
	if _, err := build(t, kinds(kind)); !errors.Is(err, tasks.ErrInvalidKind) {
		t.Errorf("RegisterTaskKind = %v, want ErrInvalidKind", err)
	}
}
