# Structured logging and observability

tanGO uses the standard library's `log/slog` for structured logs and a small backend-neutral `observability.Recorder` interface for metrics. It does not require Prometheus, OpenTelemetry, or a particular logging backend.

## Server configuration

Pass the framework logger and metric recorder to `ServeContext`:

```go
err := tango.ServeContext(ctx, config, sqlDB, dialect,
    tango.WithLogger(logger),
    tango.WithRecorder(recorder),
)
```

An omitted logger uses `slog.Default()`. `WithLogger(nil)` is a configuration error. Metrics are disabled unless a non-no-op recorder is configured. Recorder implementations must be safe for concurrent use.

`WithRecorder` covers matched HTTP routes and scheduler jobs. Realtime is an independent package and receives its recorder through `realtime.Options{Recorder: recorder}`. Both host/bot `Dispatch` and transport-facing `DispatchPeer` calls contribute to the bounded `dispatch` outcome metric.

## Logging in production

`slog.Default()` writes plain text to standard error. Some hosting platforms read the stream to decide severity, so every line of it, tanGO's `tango.http.access` lines included, is shown as an error and a real error cannot be told apart. [Railway](https://docs.railway.com/guides/structured-logging-production) is one: it gives a plain line from stderr the level `error`, and reads the level of a line that is one JSON object with a `level` key and a `message` key.

`tango.NewLogger` makes that logger. It is opt-in: tanGO never replaces the process-wide default on its own, so an application that wants it says so once, before it serves:

```go
slog.SetDefault(tango.NewLogger())
```

Everything that falls back to `slog.Default()` (`ServeContext`, `RequestID`, `Recoverer`, `AccessLogger`, the scheduler, `ctx.Logger()`) then writes one JSON object per line to standard output, with a `time`, a lowercase `level` (`debug`, `info`, `warn`, `error`), a `message` and the call's own attributes. Attributes inside a group keep their names.

The environment sets the defaults, and an option passed to `NewLogger` wins over it:

| Variable | Values | Default | Option |
|---|---|---|---|
| `TANGO_LOG_FORMAT` | `json`, `text` | `json` | `tango.WithLogFormat(tango.LogFormatText)` |
| `TANGO_LOG_STREAM` | `stdout`, `stderr` | `stdout` | `tango.WithLogWriter(w)` |
| `TANGO_LOG_LEVEL` | `debug`, `info`, `warn`, `error` | `info` | `tango.WithLogLevel(slog.LevelDebug)` |

Values are not case sensitive. `NewLogger` never fails: a value it does not recognise falls back to its default, and the logger writes one `warn` line, `tango.logger.invalid_setting`, with a `problems` attribute that names each one. That line is written whatever the level, so a mistyped variable is never hidden. The `text` format is slog's own `key=value` text, unchanged.

Two things it does not do:

- **Another severity key.** A platform that reads `severity` rather than `level` (Google Cloud Logging does) needs a different key, which this version does not offer. Use `slog.NewJSONHandler` with a `ReplaceAttr` of your own and pass the result to `slog.SetDefault`.
- **Exit with a level.** After `slog.SetDefault`, the standard library's `log.Fatal` and `log.Fatalf` write at `info` and then exit. To stop a program on a startup error and have the line reported as an error, log it and exit yourself:

  ```go
  slog.Error("cannot open the database", "error", err)
  os.Exit(1)
  ```

## Request middleware

The recommended order is:

```go
Middleware: []tango.Middleware{
    tango.RequestID(),
    tango.Recoverer(),
    tango.AccessLogger(),
}
```

`RequestID` generates a cryptographically random ID, exposes it through `RequestIDFromContext`, and writes `X-Request-ID`. It never trusts an inbound header by default. If a trusted proxy supplies IDs, opt in explicitly:

```go
tango.RequestID(tango.WithTrustedHeader("X-Gateway-Request-ID"))
```

The header name is validated when middleware is constructed. Invalid inbound values are ignored and replaced with a generated ID.

`Recoverer` converts a panic into tanGO's generic JSON 500 response and emits `tango.EventPanic`. `AccessLogger` emits one `tango.EventAccessLog` after the downstream matched route completes. Each middleware can receive its own logger through `WithRequestIDLogger`, `WithRecoveryLogger`, or `WithAccessLogger`; otherwise it uses `slog.Default()`. `AccessLogger` does no work for a request when its logger discards Info events (for example a handler set to Warn), so you can keep it in the middleware list and raise the level to turn the access log off.

Inside a View, `ctx.Logger()` returns the configured logger enriched with the route pattern, HTTP method, and request ID when present.

The `route` value is the pattern the route was registered with, trailing slash included (`/items/{id}/`). It's the same in `ctx.Logger()`, View-error, access, panic and request-ID logs and in HTTP metrics, for every request.

## Stable events and metrics

`EventViewError` (`tango.http.view_error`) carries the returned `error` and the `status` answered: a [status error](context-and-binding.md#answering-with-a-status) below 500 logs at info, every other View error at error level.

The stable log event names are `EventViewError`, `EventPanic`, `EventAccessLog`, `EventJobFailed`, and `EventRequestIDGenerationFailed`, plus `accounts`' `accounts.EventMailFailed` (`tango.accounts.mail_failed`, with `purpose` and a redacted `error`) and `accounts.EventMailDropped` (`tango.accounts.mail_dropped`, with `purpose`); `purpose` is `password_reset` or `email_verification`. `admin` adds `admin.EventBulkDelete` (`tango.admin.bulk_delete`, with `model`, `selected_count` and `username`, never keys or values; `selected_count` is the number of selected rows the action accepted, not the number of database rows deleted, which cascades can raise), logged once for each committed bulk delete. The stable metric names are `MetricHTTPRequestDuration`, `MetricSchedulerJobInvocations`, and `MetricRealtimeRoomEvents` in the `observability` package.

Framework metric labels are intentionally bounded. HTTP metrics use route patterns rather than raw URLs. Realtime metrics never include room IDs, user IDs, or error text. Durations are recorded in seconds.

Host-supplied log handlers and recorders are best-effort dependencies: a panic from one is isolated and cannot replace the application error or operation being reported.

## Known boundary

Under the default [middleware scope](routing-and-reverse-lookup.md#middleware-scope), HTTP instrumentation wraps compiled, matched routes: router-generated 404 and 405 responses do not pass through `AccessLogger` and do not produce automatic HTTP metrics. With `Config.MiddlewareScope: tango.MiddlewareScopeAll`, which `tango newproject` sets, they do, reported with the route `"(unmatched)"`. That value is part of the stable observability names, like the event and metric names above.

For a quick, in-memory view of recent activity inside the admin, see the [admin dashboard guide](admin-dashboard.md).
