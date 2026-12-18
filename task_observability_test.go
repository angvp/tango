package tango_test

import (
	"log/slog"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/observability"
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
