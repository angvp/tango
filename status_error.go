package tango

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
)

// Error is a status error: a View returns it to choose the response's status
// and the public message the client reads. Code and Fields are optional and
// appear in the Error body when set. Err is the cause: it is logged and never
// sent.
//
// A status error found anywhere in a View's error chain is honoured; the
// outermost one wins. A Status outside 400-599 answers 500. An empty Message
// answers the status text.
type Error struct {
	Status  int
	Message string
	Code    string
	Fields  map[string]string
	Err     error
}

// Error reports the status, the message and the cause, for logs.
func (e *Error) Error() string {
	text := strconv.Itoa(e.status()) + " " + e.message()
	if e.Err != nil {
		text += ": " + e.Err.Error()
	}
	return text
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

func (e *Error) status() int {
	if e.Status < 400 || e.Status > 599 {
		return http.StatusInternalServerError
	}
	return e.Status
}

func (e *Error) message() string {
	if e.Message != "" {
		return e.Message
	}
	return http.StatusText(e.status())
}

// The covered messages of the generic 500 and the request-body errors.
const (
	internalErrorMessage = "internal error"
	invalidBodyMessage   = "invalid request body"
	bodyTooLargeMessage  = "request body too large"
)

// errorBody is the Error body: every JSON error tanGO sends is this object
// with only the members it needs.
type errorBody struct {
	Error  string            `json:"error"`
	Code   string            `json:"code,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

// writeErrorBody writes body as JSON with status.
func writeErrorBody(w http.ResponseWriter, status int, body errorBody) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// asStatusError returns the outermost status error in err's chain.
func asStatusError(err error) (*Error, bool) {
	var statusErr *Error
	if errors.As(err, &statusErr) && statusErr != nil {
		return statusErr, true
	}
	return nil, false
}
