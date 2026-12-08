package tango_test

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/angvp/tango"
)

var errStatusCause = errors.New("row 42 missing in shelf table")

func serveStatusError(t *testing.T, err error) (*httptest.ResponseRecorder, *scopeLogs) {
	t.Helper()
	handler, logs, _ := observedSite(t, tango.Config{}, tango.URLs{
		tango.Path(http.MethodGet, "/", func(*tango.Context) error { return err }),
	}, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/items/", nil))
	return response, logs
}

// A View returning a status error answers its status and its Error body; the
// cause is logged, never sent.
func TestStatusErrorAnswersItsStatusAndBody(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
		wantLevel  slog.Level
	}{
		{
			name:       "message only",
			err:        &tango.Error{Status: http.StatusNotFound, Message: "no such book"},
			wantStatus: http.StatusNotFound,
			wantBody:   "{\"error\":\"no such book\"}\n",
			wantLevel:  slog.LevelInfo,
		},
		{
			name:       "code and fields",
			err:        &tango.Error{Status: http.StatusUnprocessableEntity, Message: "invalid title", Code: "value_too_long", Fields: map[string]string{"title": "too long"}},
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   "{\"error\":\"invalid title\",\"code\":\"value_too_long\",\"fields\":{\"title\":\"too long\"}}\n",
			wantLevel:  slog.LevelInfo,
		},
		{
			name:       "empty message uses the status text",
			err:        &tango.Error{Status: http.StatusConflict},
			wantStatus: http.StatusConflict,
			wantBody:   "{\"error\":\"Conflict\"}\n",
			wantLevel:  slog.LevelInfo,
		},
		{
			name:       "wrapped and with a cause",
			err:        fmt.Errorf("load: %w", &tango.Error{Status: http.StatusServiceUnavailable, Message: "try again", Err: errStatusCause}),
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   "{\"error\":\"try again\"}\n",
			wantLevel:  slog.LevelError,
		},
		{
			name:       "status outside 400-599 is a 500",
			err:        &tango.Error{Status: http.StatusOK, Message: "fine"},
			wantStatus: http.StatusInternalServerError,
			wantBody:   "{\"error\":\"fine\"}\n",
			wantLevel:  slog.LevelError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, logs := serveStatusError(t, tt.err)
			if response.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, tt.wantStatus)
			}
			if got := response.Body.String(); got != tt.wantBody {
				t.Fatalf("body = %q, want %q", got, tt.wantBody)
			}
			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Fatalf("Content-Type = %q", got)
			}
			records := logs.byMessage(tango.EventViewError)
			if len(records) != 1 {
				t.Fatalf("View-error logs = %d, want 1", len(records))
			}
			if records[0].level != tt.wantLevel {
				t.Fatalf("log level = %v, want %v", records[0].level, tt.wantLevel)
			}
			if records[0].attrs["status"] != int64(tt.wantStatus) {
				t.Fatalf("logged status = %v, want %d", records[0].attrs["status"], tt.wantStatus)
			}
		})
	}
}

// The cause reaches the log and never the body.
func TestStatusErrorLogsItsCause(t *testing.T) {
	response, logs := serveStatusError(t, &tango.Error{Status: http.StatusBadGateway, Message: "upstream failed", Err: errStatusCause})
	if got := response.Body.String(); got != "{\"error\":\"upstream failed\"}\n" {
		t.Fatalf("body = %q", got)
	}
	logged, _ := logs.byMessage(tango.EventViewError)[0].attrs["error"].(error)
	if !errors.Is(logged, errStatusCause) {
		t.Fatalf("logged error = %v, want it to wrap the cause", logged)
	}
}

// The outermost status error in the chain wins.
func TestOutermostStatusErrorWins(t *testing.T) {
	inner := &tango.Error{Status: http.StatusNotFound, Message: "inner"}
	outer := &tango.Error{Status: http.StatusForbidden, Message: "outer", Err: inner}
	response, _ := serveStatusError(t, outer)
	if response.Code != http.StatusForbidden || response.Body.String() != "{\"error\":\"outer\"}\n" {
		t.Fatalf("got %d %q, want 403 outer", response.Code, response.Body.String())
	}
}

// An error that is not a status error keeps the covered generic 500.
func TestPlainErrorKeepsTheGeneric500(t *testing.T) {
	response, logs := serveStatusError(t, errStatusCause)
	if response.Code != http.StatusInternalServerError || response.Body.String() != "{\"error\":\"internal error\"}\n" {
		t.Fatalf("got %d %q", response.Code, response.Body.String())
	}
	if records := logs.byMessage(tango.EventViewError); len(records) != 1 || records[0].level != slog.LevelError {
		t.Fatalf("logs = %+v", records)
	}
}

func TestErrorMessageAndUnwrap(t *testing.T) {
	err := &tango.Error{Status: http.StatusNotFound, Message: "no such book", Err: errStatusCause}
	if !errors.Is(err, errStatusCause) {
		t.Fatal("errors.Is does not reach the cause")
	}
	if got := err.Error(); got != "404 no such book: row 42 missing in shelf table" {
		t.Fatalf("Error() = %q", got)
	}
	if got := (&tango.Error{Status: http.StatusNotFound}).Error(); got != "404 Not Found" {
		t.Fatalf("Error() = %q", got)
	}
}
