package tango

import (
	"errors"
	"net/http"

	"github.com/angvp/tango/db"
)

// StoreError turns an error from a db.Store write or read that tanGO
// recognises into a status error, with err as its cause, and returns any
// other error unchanged (nil for nil):
//
//	db.ErrNotFound                  404 not_found
//	*db.ValueTooLongError           422 value_too_long, the field
//	*db.InvalidJSONError            422 invalid_json, the field
//	*db.DecimalRangeError           422 decimal_out_of_range, the field
//	db.ErrInvalidForeignKey         422 invalid_foreign_key
//	a unique-constraint violation   409 unique
//	db.ErrHasDependents             409 has_dependents
//
// A field is named by its Go name. A unique violation names no field: the
// databases do not report the columns the same way. Deadlocks, lock
// timeouts, lost connections and every other error are returned as they are,
// so they answer the generic 500.
func StoreError(err error) error {
	if err == nil {
		return nil
	}
	if mapped := storeErrorFor(err); mapped != nil {
		return mapped
	}
	return err
}

func storeErrorFor(err error) *Error {
	var tooLong *db.ValueTooLongError
	var badJSON *db.InvalidJSONError
	var badDecimal *db.DecimalRangeError
	switch {
	case errors.Is(err, db.ErrNotFound):
		return &Error{Status: http.StatusNotFound, Code: "not_found", Err: err}
	case errors.As(err, &tooLong):
		return fieldError("value_too_long", tooLong.Field, "is too long", err)
	case errors.As(err, &badJSON):
		return fieldError("invalid_json", badJSON.Field, "is not valid JSON", err)
	case errors.As(err, &badDecimal):
		return fieldError("decimal_out_of_range", badDecimal.Field, "is out of range", err)
	case errors.Is(err, db.ErrInvalidForeignKey):
		return &Error{Status: http.StatusUnprocessableEntity, Message: "a referenced row does not exist", Code: "invalid_foreign_key", Err: err}
	case db.IsUniqueConstraintViolation(err):
		return &Error{Status: http.StatusConflict, Message: "a row with the same value already exists", Code: "unique", Err: err}
	case errors.Is(err, db.ErrHasDependents):
		return &Error{Status: http.StatusConflict, Message: "the row has dependent rows", Code: "has_dependents", Err: err}
	}
	return nil
}

func fieldError(code, field, problem string, err error) *Error {
	return &Error{
		Status:  http.StatusUnprocessableEntity,
		Message: field + " " + problem,
		Code:    code,
		Fields:  map[string]string{field: problem},
		Err:     err,
	}
}
