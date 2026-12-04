package tango

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"
)

// The environment variables NewLogger reads. An option passed to NewLogger
// wins over the variable of the same setting.
const (
	// EnvLogFormat selects the output format: "json" (the default) or "text".
	EnvLogFormat = "TANGO_LOG_FORMAT"
	// EnvLogStream selects where logs go: "stdout" (the default) or "stderr".
	EnvLogStream = "TANGO_LOG_STREAM"
	// EnvLogLevel selects the lowest level logged: "debug", "info" (the
	// default), "warn" or "error".
	EnvLogLevel = "TANGO_LOG_LEVEL"
)

// EventLoggerInvalidSetting is the message of the one warning NewLogger
// emits when a setting is not valid and the default was used instead.
const EventLoggerInvalidSetting = "tango.logger.invalid_setting"

const (
	streamStdout = "stdout"
	streamStderr = "stderr"
)

// LogFormat is the output format of a logger made by NewLogger.
type LogFormat string

const (
	// LogFormatJSON writes one JSON object per line with a lowercase
	// "level" and a "message" key.
	LogFormatJSON LogFormat = "json"
	// LogFormatText writes slog's key=value text lines.
	LogFormatText LogFormat = "text"
)

// LoggerOption configures NewLogger. An option wins over the environment.
type LoggerOption func(*loggerConfig)

type loggerConfig struct {
	format LogFormat
	stream string
	level  slog.Level
	writer io.Writer
}

// WithLogFormat sets the output format. A value other than LogFormatJSON or
// LogFormatText falls back to JSON and is reported by the logger's one
// warning.
func WithLogFormat(format LogFormat) LoggerOption {
	return func(c *loggerConfig) { c.format = format }
}

// WithLogLevel sets the lowest level the logger writes.
func WithLogLevel(level slog.Level) LoggerOption {
	return func(c *loggerConfig) { c.level = level }
}

// WithLogWriter sends the logs to w instead of the stream the environment
// selects. Tests use it to capture output.
func WithLogWriter(w io.Writer) LoggerOption {
	return func(c *loggerConfig) { c.writer = w }
}

// NewLogger returns a logger whose output is correct on platforms that read
// a JSON "level" key from stdout: by default one JSON object per line on
// standard output, with a lowercase "level", a "message" and a "time".
//
// It is opt-in. tango never replaces the process-wide default on its own;
// an application that wants it calls
//
//	slog.SetDefault(tango.NewLogger())
//
// The environment variables TANGO_LOG_FORMAT, TANGO_LOG_STREAM and
// TANGO_LOG_LEVEL set the defaults and options override them. NewLogger
// never fails: an invalid value falls back to its default and the logger
// writes one warning, "tango.logger.invalid_setting", naming every problem,
// whatever level is configured.
func NewLogger(opts ...LoggerOption) *slog.Logger {
	cfg, problems := loggerConfigFromEnv()
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.format != LogFormatJSON && cfg.format != LogFormatText {
		problems = append(problems, fmt.Sprintf("log format %q is not json or text", cfg.format))
		cfg.format = LogFormatJSON
	}

	writer := cfg.writer
	if writer == nil {
		writer = streamWriter(cfg.stream)
	}
	handler := newLoggerHandler(cfg, writer)
	if len(problems) > 0 {
		warnInvalidSettings(handler, problems)
	}
	return slog.New(handler)
}

// loggerConfigFromEnv reads the three variables. A blank variable keeps the
// default; an unknown value keeps it too and is returned as a problem.
func loggerConfigFromEnv() (loggerConfig, []string) {
	cfg := loggerConfig{format: LogFormatJSON, stream: streamStdout, level: slog.LevelInfo}
	var problems []string

	if raw, ok := envSetting(EnvLogFormat); ok {
		switch format := LogFormat(raw); format {
		case LogFormatJSON, LogFormatText:
			cfg.format = format
		default:
			problems = append(problems, invalidEnv(EnvLogFormat, raw, "json or text"))
		}
	}
	if raw, ok := envSetting(EnvLogStream); ok {
		switch raw {
		case streamStdout, streamStderr:
			cfg.stream = raw
		default:
			problems = append(problems, invalidEnv(EnvLogStream, raw, "stdout or stderr"))
		}
	}
	if raw, ok := envSetting(EnvLogLevel); ok {
		var level slog.Level
		if err := level.UnmarshalText([]byte(raw)); err != nil || !isPlainLevel(raw) {
			problems = append(problems, invalidEnv(EnvLogLevel, raw, "debug, info, warn or error"))
		} else {
			cfg.level = level
		}
	}
	return cfg, problems
}

// envSetting returns a variable trimmed and lowercased, and whether it holds
// anything.
func envSetting(name string) (string, bool) {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return value, value != ""
}

func invalidEnv(name, value, want string) string {
	return fmt.Sprintf("%s=%q is not %s", name, value, want)
}

// isPlainLevel accepts only the four names the documentation lists, not
// slog's "info+2" offsets.
func isPlainLevel(raw string) bool {
	switch raw {
	case "debug", "info", "warn", "error":
		return true
	}
	return false
}

func streamWriter(stream string) io.Writer {
	if stream == streamStderr {
		return os.Stderr
	}
	return os.Stdout
}

func newLoggerHandler(cfg loggerConfig, w io.Writer) slog.Handler {
	if cfg.format == LogFormatText {
		return slog.NewTextHandler(w, &slog.HandlerOptions{Level: cfg.level})
	}
	return slog.NewJSONHandler(w, &slog.HandlerOptions{Level: cfg.level, ReplaceAttr: portableAttr})
}

// portableAttr gives the top-level attributes the shape most aggregators
// read: a lowercase "level" and "message" in place of "msg". Attributes
// inside a group are the application's own and are left alone.
func portableAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return a
	}
	switch a.Key {
	case slog.LevelKey:
		if level, ok := a.Value.Any().(slog.Level); ok {
			return slog.String(slog.LevelKey, strings.ToLower(level.String()))
		}
	case slog.MessageKey:
		a.Key = "message"
	}
	return a
}

// warnInvalidSettings writes the single misconfiguration warning straight to
// the handler so a high configured level cannot hide it.
func warnInvalidSettings(handler slog.Handler, problems []string) {
	record := slog.NewRecord(time.Now(), slog.LevelWarn, EventLoggerInvalidSetting, 0)
	record.AddAttrs(slog.String("problems", strings.Join(problems, "; ")))
	_ = handler.Handle(context.Background(), record)
}
