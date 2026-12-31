package forms

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/angvp/tango"
	"github.com/angvp/tango/internal/input"
	"github.com/angvp/tango/storage"
)

// discardTimeout bounds the clean-up of the files of a refused form, which
// goes on when the visitor has left.
const discardTimeout = 10 * time.Second

// Form is one form, empty or as a visitor sent it. It belongs to one request.
type Form[T any] struct {
	// Values are the form's values. In a form that is not Valid, a refused
	// field may hold its zero value.
	Values T

	def     *definition
	typed   url.Values // what was sent; nil in a form made by New
	errors  map[string]string
	options map[string][]Choice
}

// New returns a form that holds values and has no errors, to show it for the
// first time.
func (d *Definition[T]) New(values T) *Form[T] {
	return &Form[T]{Values: values, def: d.def, errors: map[string]string{}, options: map[string][]Choice{}}
}

// Read reads the form a request sends and checks every field. Ask the form's
// Valid before using its Values.
//
// The error is for a request that is not this form at all: a *tango.Error with
// status 403 for a wrong token, 413 for a body that is too large, 415 for
// another kind of body and 400 for one that is malformed, or the failure of
// the store that keeps the files. A View returns it.
//
// When a field is refused, Read deletes the files it stored: a browser cannot
// send them again by itself, so the visitor chooses them again.
func (d *Definition[T]) Read(ctx *tango.Context) (*Form[T], error) {
	form := d.New(*new(T))
	files, refused, err := form.def.receive(ctx.Request(), &form.typed)
	if err != nil {
		return nil, err
	}
	values := reflect.ValueOf(&form.Values).Elem()
	for _, f := range form.def.fields {
		target := values.FieldByIndex(f.index)
		var rule, limit string
		if f.file {
			rule, limit = readFile(target, f, files, refused)
		} else {
			rule, limit = f.read(target, form.typed)
		}
		if rule != "" {
			form.errors[f.name] = form.def.message(ctx.Context(), f.name, rule, limit)
		}
	}
	if !form.Valid() {
		form.Discard(ctx)
	}
	return form, nil
}

// receive reads the request's body into typed, and stores its files.
func (d *definition) receive(r *http.Request, typed *url.Values) (map[string]storage.UploadedFile, map[string]error, error) {
	if len(d.files) > 0 {
		sent, err := storage.ReadForm(d.store, r, storage.FormOptions{Files: d.files, TokenField: d.tokenField, CheckToken: d.checkToken(r)})
		if err != nil && !errors.Is(err, storage.ErrFileRefused) {
			return nil, nil, refusal(err)
		}
		*typed = sent.Values
		return sent.Files, sent.Refused, nil
	}
	// Any other kind of body would read as a form with every field empty.
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/x-www-form-urlencoded" {
		return nil, nil, refusal(errNotURLEncoded)
	}
	if err := r.ParseForm(); err != nil {
		return nil, nil, refusal(err)
	}
	if d.checkToken != nil && !d.checkToken(r)(r.PostForm.Get(d.tokenField)) {
		return nil, nil, refusal(storage.ErrFormToken)
	}
	*typed = maps.Clone(r.PostForm)
	if *typed == nil {
		*typed = url.Values{}
	}
	return nil, nil, nil
}

var errNotURLEncoded = errors.New("forms: the body is not application/x-www-form-urlencoded")

// refusal gives a body that could not be read its status. What is not the
// client's doing, such as a store that failed, stays a server error.
func refusal(err error) error {
	var tooLarge *http.MaxBytesError
	var escape url.EscapeError
	status, message, code := http.StatusBadRequest, "invalid form", "invalid_form"
	switch {
	case errors.Is(err, storage.ErrFormToken):
		status, message, code = http.StatusForbidden, "invalid CSRF token", "invalid_csrf_token"
	case errors.Is(err, storage.ErrTooLarge), errors.Is(err, storage.ErrFieldTooLarge), errors.As(err, &tooLarge),
		strings.Contains(err.Error(), "http: POST too large"):
		status, message, code = http.StatusRequestEntityTooLarge, "request body too large", "body_too_large"
	case errors.Is(err, storage.ErrNotMultipart), errors.Is(err, errNotURLEncoded):
		status, message, code = http.StatusUnsupportedMediaType, "unsupported form encoding", "unsupported_form_encoding"
	case errors.Is(err, storage.ErrUnexpectedFile), errors.Is(err, storage.ErrMultipleFiles), errors.Is(err, storage.ErrTooManyParts),
		errors.Is(err, io.ErrUnexpectedEOF), strings.HasPrefix(err.Error(), "multipart: "),
		errors.As(err, &escape), strings.Contains(err.Error(), "invalid semicolon separator"):
	default:
		return fmt.Errorf("forms: read the form: %w", err)
	}
	return &tango.Error{Status: status, Message: message, Code: code, Err: err}
}

func readFile(target reflect.Value, f *field, files map[string]storage.UploadedFile, refused map[string]error) (rule, limit string) {
	if err := refused[f.name]; err != nil {
		var tooLarge *storage.TooLargeError
		if errors.As(err, &tooLarge) {
			return ruleFileTooLarge, size(tooLarge.Max)
		}
		return ruleFileType, ""
	}
	if file, ok := files[f.name]; ok {
		target.Set(reflect.ValueOf(&file))
	} else if f.rules.Required && len(refused) == 0 {
		// When another file was refused, this one may have been sent and
		// thrown away with it, so nothing is said of it.
		return input.RuleRequired, ""
	}
	return "", ""
}

// read sets target from what was typed and returns the rule it fails, if any.
func (f *field) read(target reflect.Value, typed url.Values) (rule, limit string) {
	texts := make([]string, 0, len(typed[f.name]))
	for _, text := range typed[f.name] {
		if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return input.RuleInvalid, "" // no database stores it as text
		}
		if !f.raw {
			// A browser sends each line break as two characters, and counts
			// it as one against maxlength.
			text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
		}
		if text != "" {
			texts = append(texts, text)
		}
	}
	if f.typ.Kind() == reflect.Bool && len(texts) > 0 && texts[0] == "on" {
		texts[0] = "true" // a checkbox with no value of its own
	}
	if len(texts) > 0 {
		if err := input.SetTexts(target, texts); err != nil {
			target.SetZero()
			return input.RuleInvalid, ""
		}
	}
	// A required checkbox has to be ticked, not just answered.
	if f.rules.Required && f.typ.Kind() == reflect.Bool && !target.IsNil() && !target.Elem().Bool() {
		return input.RuleRequired, ""
	}
	problem := f.rules.Check(target)
	return problem.Rule, problem.Limit
}

// Valid reports whether the form has no errors, neither from its rules nor
// from AddError.
func (f *Form[T]) Valid() bool { return len(f.errors) == 0 }

// AddError refuses a field for a reason of the application's own. A field that
// already has an error keeps it. The name "" is the form as a whole. It panics
// when the form has no such field.
func (f *Form[T]) AddError(field, message string) {
	if field != "" {
		f.def.mustField(field)
	}
	if _, has := f.errors[field]; !has {
		f.errors[field] = message
	}
}

// Error returns a field's error, or "" without one. The name "" is the form as
// a whole. It panics when the form has no such field.
func (f *Form[T]) Error(field string) string {
	if field != "" {
		f.def.mustField(field)
	}
	return f.errors[field]
}

// Errors returns every error by field name.
func (f *Form[T]) Errors() map[string]string { return maps.Clone(f.errors) }

// Discard deletes the files the form stored and clears their fields. Read does
// it for a form it refuses; a View calls it when it refuses the form later, or
// when what it does with the files fails. A file that cannot be deleted is
// logged.
func (f *Form[T]) Discard(ctx *tango.Context) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx.Context()), discardTimeout)
	defer cancel()
	values := reflect.ValueOf(&f.Values).Elem()
	for _, field := range f.def.fields {
		target := values.FieldByIndex(field.index)
		if !field.file || target.IsNil() {
			continue
		}
		key := target.Interface().(*storage.UploadedFile).Key
		if err := f.def.store.Delete(cleanup, key); err != nil {
			ctx.Logger().Warn("forms: a file of a refused form was not deleted", "field", field.name, "err", err)
		}
		target.SetZero()
	}
}
