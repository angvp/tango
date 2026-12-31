// Package forms reads an HTML form into a struct, checks it, and writes its
// controls. It is experimental: any minor release may change it.
//
// A struct says what the form holds, with the check rules typed JSON routes
// use:
//
//	type Contact struct {
//		Name  string `form:"name" check:"required,max=200"`
//		Email string `form:"email" check:"required,email"`
//	}
//
//	var contact = forms.Define[Contact]()
//
// A View shows it empty with New, and reads what was sent with Read. A refused
// field is not an error of Read: the View asks Valid, and shows the page again
// with the same form, which holds what was typed.
//
//	form, err := contact.Read(ctx)
//	if err != nil {
//		return err
//	}
//	if !form.Valid() {
//		return ctx.HTML(http.StatusUnprocessableEntity, tmpl, "contact", page{Form: form})
//	}
//	save(form.Values)
//
// The template writes the label, the error and the layout; the form writes
// the control:
//
//	{{.Form.Input "email" "class" "field"}}
//	{{with .Form.Error "email"}}<p id="f-email-err">{{.}}</p>{{end}}
package forms

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/angvp/tango/csrf"
	"github.com/angvp/tango/internal/input"
	"github.com/angvp/tango/storage"
)

var (
	fileType  = reflect.TypeFor[*storage.UploadedFile]()
	fieldName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)
)

// Definition is a form an application declares once and uses for every
// request. It is safe for concurrent use.
type Definition[T any] struct{ def *definition }

type definition struct {
	name     string // of the struct, for panics
	fields   []*field
	messages Messages
	store    storage.Store
	files    map[string]storage.PutOptions

	tokenField string
	checkToken func(r *http.Request) func(token string) bool
}

type field struct {
	name  string
	raw   bool // keeps the spaces around a text
	file  bool
	typ   reflect.Type // without the pointer
	rules *input.Rules // never nil
	index []int
}

// Option configures Define.
type Option func(*definition)

// WithMessages changes the text of errors.
func WithMessages(messages Messages) Option {
	return func(d *definition) {
		if d.messages == nil {
			d.messages = Messages{}
		}
		maps.Copy(d.messages, messages)
	}
}

// WithFiles gives the store and the rules of the form's file fields, by field
// name. Each file field needs an entry, and the form needs WithCSRF or
// WithToken.
func WithFiles(store storage.Store, files map[string]storage.PutOptions) Option {
	return func(d *definition) { d.store, d.files = store, maps.Clone(files) }
}

// WithCSRF makes Read check the csrf package's token itself. A form with files
// needs it, because csrf.Protect does not read an upload: exempt the route
// there, pass here the same options, and write the token as the form's first
// field.
func WithCSRF(opts ...csrf.Option) Option {
	return func(d *definition) {
		d.tokenField = csrf.FieldName
		d.checkToken = func(r *http.Request) func(string) bool { return csrf.Checker(r, opts...) }
	}
}

// WithToken is WithCSRF for an application with a token of its own: field is
// the name it is sent in, and check reports whether it is the request's.
func WithToken(field string, check func(r *http.Request, token string) bool) Option {
	return func(d *definition) {
		d.tokenField = field
		d.checkToken = nil
		if check != nil {
			d.checkToken = func(r *http.Request) func(string) bool {
				return func(token string) bool { return check(r, token) }
			}
		}
	}
}

// Define declares the form T describes. A field with a tag form:"name" is part
// of it, and may be a text, a number, a bool, a model.Date, a model.Decimal,
// any type that reads itself from text, a pointer to one of these, a slice of
// them, or a *storage.UploadedFile. form:"name,raw" keeps the spaces around a
// text, which are otherwise removed.
//
// Define panics on a tag, a rule or a message that cannot work, so the
// mistake stops the program when it starts.
func Define[T any](opts ...Option) *Definition[T] {
	t := reflect.TypeFor[T]()
	def := &definition{name: t.String()}
	for _, opt := range opts {
		opt(def)
	}
	if err := def.build(t); err != nil {
		panic(fmt.Sprintf("forms: %s: %v", def.name, err))
	}
	return &Definition[T]{def: def}
}

func (d *definition) build(t reflect.Type) error {
	if t.Kind() != reflect.Struct {
		return errors.New("a form is a struct")
	}
	if err := d.collect(t, nil); err != nil {
		return err
	}
	if len(d.fields) == 0 {
		return errors.New(`no field has a form tag, such as form:"name"`)
	}
	if err := d.checkFiles(); err != nil {
		return err
	}
	if d.tokenField != "" && d.field(d.tokenField) != nil {
		return fmt.Errorf("%q is the token's field; take it out of the struct", d.tokenField)
	}
	return d.checkMessages()
}

func (d *definition) collect(t reflect.Type, index []int) error {
	for i := range t.NumField() {
		sf, at := t.Field(i), append(slices.Clone(index), i)
		tag, tagged := sf.Tag.Lookup("form")
		if !tagged || tag == "-" {
			if !tagged && sf.Anonymous && sf.Type.Kind() == reflect.Struct {
				if err := d.collect(sf.Type, at); err != nil {
					return err
				}
				continue
			}
			if _, checked := sf.Tag.Lookup("check"); checked {
				return fmt.Errorf("%s has a check and no form tag, so nothing would run it", sf.Name)
			}
			if holdsFormTag(sf.Type, map[reflect.Type]bool{}) {
				return fmt.Errorf("%s: a form tag inside it would do nothing; only the form's own fields, and those of a struct embedded by value, can have one", sf.Name)
			}
			continue
		}
		f, err := newField(sf, tag, at)
		if err != nil {
			return fmt.Errorf("%s: %w", sf.Name, err)
		}
		if d.field(f.name) != nil {
			return fmt.Errorf("%s: another field is already named %q", sf.Name, f.name)
		}
		d.fields = append(d.fields, f)
	}
	return nil
}

func newField(sf reflect.StructField, tag string, index []int) (*field, error) {
	name, option, _ := strings.Cut(tag, ",")
	f := &field{name: name, raw: option == "raw", file: sf.Type == fileType, typ: sf.Type, index: index}
	if f.typ.Kind() == reflect.Pointer {
		f.typ = f.typ.Elem()
	}
	_, inPath := sf.Tag.Lookup("path")
	_, inQuery := sf.Tag.Lookup("query")
	switch {
	case !sf.IsExported():
		return nil, errors.New("a form field must be exported")
	case !fieldName.MatchString(name):
		return nil, fmt.Errorf("%q is not a field name: use letters, digits, _ and -", name)
	case option != "" && option != "raw":
		return nil, fmt.Errorf("unknown option %q; the only one is raw", option)
	case f.raw && f.typ.Kind() != reflect.String:
		return nil, errors.New("raw fits only a text")
	case inPath || inQuery:
		return nil, errors.New("a field is read from the form, the path or the query, not from two of them")
	case !f.file && !input.Parses(sf.Type, true):
		return nil, fmt.Errorf("%s cannot be read from a form", sf.Type)
	}
	rules, err := input.FieldRules(sf)
	if err != nil {
		return nil, err
	}
	if f.rules = rules; rules == nil {
		f.rules = &input.Rules{}
	}
	return f, nil
}

// checkFiles refuses file fields that could not be stored, or that would be
// read before the request is known to be the visitor's own.
func (d *definition) checkFiles() error {
	files := 0
	for _, f := range d.fields {
		if !f.file {
			continue
		}
		files++
		if _, ok := d.files[f.name]; !ok || d.store == nil {
			return fmt.Errorf("the file field %q needs a store and its rules: use WithFiles", f.name)
		}
	}
	if files != len(d.files) {
		return errors.New("WithFiles names a field that is not a *storage.UploadedFile of the form")
	}
	if files > 0 && d.tokenField == "" {
		return errors.New("a form with files needs WithCSRF or WithToken: csrf.Protect does not read an upload")
	}
	if (d.tokenField == "") != (d.checkToken == nil) {
		return errors.New("WithToken needs a field name and a check")
	}
	return nil
}

func (d *definition) field(name string) *field {
	for _, f := range d.fields {
		if f.name == name {
			return f
		}
	}
	return nil
}

// mustField is field for a name an application wrote in its code.
func (d *definition) mustField(name string) *field {
	f := d.field(name)
	if f == nil {
		panic(fmt.Sprintf("forms: %s has no field %q", d.name, name))
	}
	return f
}

func holdsFormTag(t reflect.Type, seen map[reflect.Type]bool) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return holdsFormTag(t.Elem(), seen)
	case reflect.Struct:
		if seen[t] {
			return false
		}
		seen[t] = true
		for i := range t.NumField() {
			sf := t.Field(i)
			if tag, ok := sf.Tag.Lookup("form"); (ok && tag != "-") || holdsFormTag(sf.Type, seen) {
				return true
			}
		}
	}
	return false
}
