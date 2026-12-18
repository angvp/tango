package tango_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/observability"
	"github.com/angvp/tango/tasks"
	"github.com/angvp/tango/testdb"
)

func TestRegistryLoggerAndRecorderDefaultOutsideServing(t *testing.T) {
	registry := tango.NewRegistry()
	if registry.Logger() != slog.Default() {
		t.Error("Logger: want slog.Default")
	}
	if _, ok := registry.Recorder().(observability.NopRecorder); !ok {
		t.Errorf("Recorder = %T, want NopRecorder", registry.Recorder())
	}
}

func declareKind(name string) tango.App {
	return tango.NewApp("declares-"+name, func(r *tango.Registry) error {
		return r.RegisterTaskKind(tasks.Define(name, func(context.Context, struct{}) error { return nil }))
	})
}

func TestChecksFailForTaskKindsWithoutTheTasksApp(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	store := db.NewStore(sqlDB, dialect)
	cases := []struct {
		name    string
		apps    []tango.App
		wantErr bool
	}{
		{"kind without tasks.New", []tango.App{declareKind("a.b")}, true},
		{"kind with tasks.New first", []tango.App{tasks.New(store), declareKind("a.b")}, false},
		{"kind with tasks.New last", []tango.App{declareKind("a.b"), tasks.New(store)}, false},
		{"no kind, no tasks.New", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry, err := tango.BuildRegistry(tango.Config{InstalledApps: tc.apps})
			if err != nil {
				t.Fatal(err)
			}
			if err := registry.RunRegistration(); err != nil {
				t.Fatal(err)
			}
			var failed []tango.AppCheck
			for _, check := range registry.Checks() {
				if check.Err != nil {
					failed = append(failed, check)
				}
			}
			if (len(failed) > 0) != tc.wantErr {
				t.Fatalf("failed checks = %+v, want failure %v", failed, tc.wantErr)
			}
		})
	}
}
