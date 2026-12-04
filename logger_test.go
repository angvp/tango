package tango

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// clearLoggerEnv blanks every logger variable so a test starts from the
// documented defaults whatever the machine running it exports.
func clearLoggerEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{EnvLogFormat, EnvLogStream, EnvLogLevel} {
		t.Setenv(name, "")
	}
}

// logLines decodes the one-JSON-object-per-line output of a logger.
func logLines(t *testing.T, out *bytes.Buffer) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if raw == "" {
			continue
		}
		var line map[string]any
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("line is not JSON: %q: %v", raw, err)
		}
		lines = append(lines, line)
	}
	return lines
}

func TestNewLoggerDefaultsToPortableJSON(t *testing.T) {
	clearLoggerEnv(t)
	var out bytes.Buffer
	logger := NewLogger(WithLogWriter(&out))

	logger.Info("hello", "k", "v")

	lines := logLines(t, &out)
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1: %q", len(lines), out.String())
	}
	line := lines[0]
	if line["level"] != "info" {
		t.Errorf("level = %v, want lowercase info", line["level"])
	}
	if line["message"] != "hello" {
		t.Errorf("message = %v, want hello", line["message"])
	}
	if _, ok := line["msg"]; ok {
		t.Error("msg key must be renamed to message")
	}
	if _, ok := line["time"]; !ok {
		t.Error("time key must be kept")
	}
	if line["k"] != "v" {
		t.Errorf("attribute k = %v, want v", line["k"])
	}
}

func TestNewLoggerLowercasesEveryLevel(t *testing.T) {
	clearLoggerEnv(t)
	var out bytes.Buffer
	logger := NewLogger(WithLogWriter(&out), WithLogLevel(slog.LevelDebug))

	logger.Debug("d")
	logger.Info("i")
	logger.Warn("w")
	logger.Error("e")

	var got []string
	for _, line := range logLines(t, &out) {
		got = append(got, line["level"].(string))
	}
	want := []string{"debug", "info", "warn", "error"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("levels = %v, want %v", got, want)
	}
}

func TestNewLoggerDoesNotRenameNestedMsgOrLevelKeys(t *testing.T) {
	clearLoggerEnv(t)
	var out bytes.Buffer
	logger := NewLogger(WithLogWriter(&out))

	logger.Info("top", slog.Group("req", slog.String("msg", "inner"), slog.String("level", "Loud")))

	req := logLines(t, &out)[0]["req"].(map[string]any)
	if req["msg"] != "inner" || req["level"] != "Loud" {
		t.Fatalf("grouped attributes were rewritten: %v", req)
	}
}

func TestNewLoggerEnvironment(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		logLevel slog.Level
		wantJSON bool
		wantLogs bool
	}{
		{name: "level debug", env: map[string]string{EnvLogLevel: "debug"}, logLevel: slog.LevelDebug, wantJSON: true, wantLogs: true},
		{name: "level warn hides info", env: map[string]string{EnvLogLevel: "warn"}, logLevel: slog.LevelInfo, wantJSON: true, wantLogs: false},
		{name: "level error hides warn", env: map[string]string{EnvLogLevel: "error"}, logLevel: slog.LevelWarn, wantJSON: true, wantLogs: false},
		{name: "level is case and space insensitive", env: map[string]string{EnvLogLevel: " DEBUG "}, logLevel: slog.LevelDebug, wantJSON: true, wantLogs: true},
		{name: "format text", env: map[string]string{EnvLogFormat: "text"}, logLevel: slog.LevelInfo, wantJSON: false, wantLogs: true},
		{name: "format json explicit", env: map[string]string{EnvLogFormat: "JSON"}, logLevel: slog.LevelInfo, wantJSON: true, wantLogs: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearLoggerEnv(t)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			var out bytes.Buffer
			logger := NewLogger(WithLogWriter(&out))

			logger.Log(t.Context(), tt.logLevel, "probe")

			if got := out.Len() > 0; got != tt.wantLogs {
				t.Fatalf("logged = %v, want %v (output %q)", got, tt.wantLogs, out.String())
			}
			if tt.wantLogs {
				isJSON := json.Valid(bytes.TrimSpace(out.Bytes()))
				if isJSON != tt.wantJSON {
					t.Fatalf("json = %v, want %v (output %q)", isJSON, tt.wantJSON, out.String())
				}
			}
		})
	}
}

func TestNewLoggerTextFormatKeepsSlogShape(t *testing.T) {
	clearLoggerEnv(t)
	var out bytes.Buffer
	NewLogger(WithLogWriter(&out), WithLogFormat(LogFormatText)).Info("hello")

	if !strings.Contains(out.String(), "level=INFO") || !strings.Contains(out.String(), "msg=hello") {
		t.Fatalf("text output = %q, want slog's key=value shape", out.String())
	}
}

func TestNewLoggerOptionsBeatEnvironment(t *testing.T) {
	clearLoggerEnv(t)
	t.Setenv(EnvLogFormat, "text")
	t.Setenv(EnvLogLevel, "error")
	var out bytes.Buffer

	NewLogger(WithLogWriter(&out), WithLogFormat(LogFormatJSON), WithLogLevel(slog.LevelInfo)).Info("hello")

	lines := logLines(t, &out)
	if len(lines) != 1 || lines[0]["message"] != "hello" {
		t.Fatalf("options did not win over the environment: %q", out.String())
	}
}

func TestNewLoggerStreamSelectsStdoutOrStderr(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "default is stdout", value: "", want: "stdout"},
		{name: "stdout", value: "stdout", want: "stdout"},
		{name: "stderr", value: "stderr", want: "stderr"},
		{name: "case insensitive", value: "STDERR", want: "stderr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearLoggerEnv(t)
			t.Setenv(EnvLogStream, tt.value)
			cfg, problems := loggerConfigFromEnv()
			if len(problems) != 0 {
				t.Fatalf("unexpected problems: %v", problems)
			}
			if cfg.stream != tt.want {
				t.Fatalf("stream = %q, want %q", cfg.stream, tt.want)
			}
		})
	}
}

func TestNewLoggerInvalidEnvironmentFallsBackAndWarnsOnce(t *testing.T) {
	clearLoggerEnv(t)
	t.Setenv(EnvLogFormat, "xml")
	t.Setenv(EnvLogLevel, "loud")
	t.Setenv(EnvLogStream, "file")
	var out bytes.Buffer

	logger := NewLogger(WithLogWriter(&out))
	logger.Info("after")

	lines := logLines(t, &out)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want one warning then the message: %q", len(lines), out.String())
	}
	warning := lines[0]
	if warning["level"] != "warn" || warning["message"] != "tango.logger.invalid_setting" {
		t.Fatalf("first line = %v, want the invalid_setting warning", warning)
	}
	problems, _ := warning["problems"].(string)
	for _, name := range []string{EnvLogFormat, EnvLogLevel, EnvLogStream} {
		if !strings.Contains(problems, name) {
			t.Errorf("problems %q does not name %s", problems, name)
		}
	}
	if lines[1]["level"] != "info" || lines[1]["message"] != "after" {
		t.Fatalf("fallback is not JSON at info: %v", lines[1])
	}
}

func TestNewLoggerWarnsEvenWhenLevelWouldHideIt(t *testing.T) {
	clearLoggerEnv(t)
	t.Setenv(EnvLogFormat, "xml")
	var out bytes.Buffer

	NewLogger(WithLogWriter(&out), WithLogLevel(slog.LevelError))

	if lines := logLines(t, &out); len(lines) != 1 || lines[0]["message"] != "tango.logger.invalid_setting" {
		t.Fatalf("misconfiguration warning was filtered out: %q", out.String())
	}
}

func TestNewLoggerInvalidOptionFallsBackAndWarns(t *testing.T) {
	clearLoggerEnv(t)
	var out bytes.Buffer

	NewLogger(WithLogWriter(&out), WithLogFormat(LogFormat("xml"))).Info("after")

	lines := logLines(t, &out)
	if len(lines) != 2 || lines[0]["message"] != "tango.logger.invalid_setting" || lines[1]["message"] != "after" {
		t.Fatalf("invalid option was not handled like an invalid env value: %q", out.String())
	}
}

func TestNewLoggerValidConfigurationIsSilent(t *testing.T) {
	clearLoggerEnv(t)
	var out bytes.Buffer

	NewLogger(WithLogWriter(&out))

	if out.Len() != 0 {
		t.Fatalf("a valid configuration logged %q", out.String())
	}
}

func TestNewLoggerDoesNotTouchTheGlobalDefault(t *testing.T) {
	clearLoggerEnv(t)
	before := slog.Default()

	NewLogger(WithLogWriter(&bytes.Buffer{}))

	if slog.Default() != before {
		t.Fatal("NewLogger must not call slog.SetDefault")
	}
}

func TestStreamWriterPicksTheProcessStream(t *testing.T) {
	if streamWriter(streamStdout) != os.Stdout {
		t.Error("stdout stream must write to os.Stdout")
	}
	if streamWriter(streamStderr) != os.Stderr {
		t.Error("stderr stream must write to os.Stderr")
	}
}

func TestNewLoggerRejectsSlogLevelOffsets(t *testing.T) {
	clearLoggerEnv(t)
	t.Setenv(EnvLogLevel, "info+2")

	cfg, problems := loggerConfigFromEnv()

	if len(problems) != 1 || cfg.level != slog.LevelInfo {
		t.Fatalf("level = %v, problems = %v; want default info and one problem", cfg.level, problems)
	}
}
