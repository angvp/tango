package tasks_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/migrationtest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/observability"
	"github.com/angvp/tango/tasks"
	"github.com/angvp/tango/testdb"
)

// outcomes is a Recorder that keeps each Task run's "kind/outcome".
type outcomes struct {
	mu   sync.Mutex
	seen []string
}

func (o *outcomes) AddCounter(name string, _ int64, attrs ...slog.Attr) {
	if name != observability.MetricTaskRuns {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seen = append(o.seen, attrs[0].Value.String()+"/"+attrs[1].Value.String())
}

func (o *outcomes) ObserveHistogram(string, float64, ...slog.Attr) {}

func (o *outcomes) all() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Sorted(slices.Values(o.seen))
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestServeContextRunsTasksWithTheAppsLoggerAndRecorder(t *testing.T) {
	sqlDB, dialect := testdb.Open(t)
	migrationtest.Apply(t, sqlDB, dialect, []model.ModelMeta{taskMeta(t)})
	store := db.NewStore(sqlDB, dialect)

	ok := tasks.Define("ok", noop)
	bad := tasks.Define("bad", func(context.Context, welcome) error { return errors.New("no") },
		tasks.MaxAttempts(2), tasks.Backoff(func(int) time.Duration { return 0 }))
	for _, kind := range []*tasks.Kind[welcome]{ok, bad} {
		if err := kind.Enqueue(context.Background(), store, welcome{Name: "secret-name"}); err != nil {
			t.Fatalf("Enqueue: %v", err)
		}
	}

	logs, recorded := &syncBuffer{}, &outcomes{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- tango.ServeContext(ctx, tango.Config{
			Addr:          "127.0.0.1:0",
			InstalledApps: []tango.App{tasks.New(store, tasks.PollInterval(poll)), kinds(ok, bad)},
		}, sqlDB, dialect, tango.WithLogger(slog.New(slog.NewTextHandler(logs, nil))), tango.WithRecorder(recorded))
	}()

	want := []string{"bad/dead", "bad/retry", "ok/success"}
	eventually(t, "the three runs", func() bool { return slices.Equal(recorded.all(), want) })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ServeContext: %v", err)
	}

	got := logs.String()
	if !strings.Contains(got, tasks.EventFailed) || !strings.Contains(got, tasks.EventDead) || strings.Contains(got, "secret-name") {
		t.Fatalf("logs = %s; want both events and never the payload", got)
	}
}
