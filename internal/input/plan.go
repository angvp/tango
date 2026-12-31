// Package input reads the path, query and check tags of a route's input
// struct: it fills the tagged fields from a request and checks every value.
package input

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// maxProblems bounds how many failing fields one answer lists.
const maxProblems = 100

var (
	jsonUnmarshaler = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// Param is one field filled from the path or the query.
type Param struct {
	Name     string
	InPath   bool
	Required bool
	Field    reflect.StructField
	Rules    *Rules

	index []int
}

// Plan is what a struct type's tags ask for.
type Plan struct {
	Params []Param
	// HasBody is whether any field is left for the JSON body.
	HasBody bool

	root *node
}

// PathError reports a path value that names nothing: it does not parse.
type PathError struct{ Name string }

func (e *PathError) Error() string { return "path value " + e.Name + " is not valid" }

// QueryError reports query parameters that are missing or do not parse.
type QueryError struct{ Fields map[string]string }

func (e *QueryError) Error() string { return "invalid query parameters: " + names(e.Fields) }

// CheckError reports the fields whose checks failed.
type CheckError struct{ Fields map[string]string }

func (e *CheckError) Error() string { return "failed checks: " + names(e.Fields) }

func names(fields map[string]string) string {
	list := make([]string, 0, len(fields))
	for name := range fields {
		list = append(list, name)
	}
	slices.Sort(list)
	return strings.Join(list, ", ")
}

var plans sync.Map // reflect.Type to *Plan

// For returns the plan of a type. A type that is not a struct has no
// parameters and is all body. It is an error for a tag to sit where it would
// do nothing, because a body could then set what the tag seems to protect.
func For(t reflect.Type) (*Plan, error) {
	if known, ok := plans.Load(t); ok {
		return known.(*Plan), nil
	}
	plan := &Plan{HasBody: true}
	builder := &builder{nodes: map[reflect.Type]*node{}}
	root := &node{}
	var err error
	switch {
	case t.Kind() == reflect.Struct:
		plan.HasBody = false
		if err := plan.collect(t, nil); err != nil {
			return nil, err
		}
		if err := plan.refuseSameNames(t); err != nil {
			return nil, err
		}
		// Without tags, or with a decoder of its own, the struct has a body
		// whatever its fields are.
		plan.HasBody = plan.HasBody || decodesItself(t) || (len(plan.Params) == 0 && t.NumField() > 0)
		err = builder.fields(root, t, true, nil)
	case reaches(t, isTagged):
		return nil, fmt.Errorf("%s: only a struct's own fields can have path and query tags, so the input must be that struct", t)
	case t.Kind() == reflect.Pointer && reaches(t, isChecked):
		return nil, fmt.Errorf("%s: use the struct itself, not a pointer, to check its fields: a null body would skip them", t)
	default:
		root, err = builder.of(t)
	}
	if err != nil {
		return nil, err
	}
	if builder.found {
		plan.root = root
	}
	plans.Store(t, plan)
	return plan, nil
}

// refuseSameNames refuses a body field that JSON would write into a parameter
// field, which is cleared afterwards, so the value would be lost.
func (p *Plan) refuseSameNames(t reflect.Type) error {
	taken := map[string]bool{}
	for _, param := range p.Params {
		if param.Field.Tag.Get("json") != "-" {
			taken[param.Field.Name] = true
		}
	}
	var visit func(reflect.Type, map[reflect.Type]bool) error
	visit = func(t reflect.Type, seen map[reflect.Type]bool) error {
		t = indirect(t)
		if seen[t] {
			return nil
		}
		seen[t] = true
		for i := range t.NumField() {
			field := t.Field(i)
			if isTagged(field) || !fromBody(field) {
				continue
			}
			name, flat := wireName(field)
			if flat {
				if err := visit(field.Type, seen); err != nil {
					return err
				}
			} else if taken[name] {
				return fmt.Errorf("%s.%s: the body's %q has the Go name of a path or query field; add json:\"-\" to that one", t, field.Name, name)
			}
		}
		return nil
	}
	return visit(t, map[reflect.Type]bool{})
}

// AnySet reports whether any path or query field of src holds a value.
func (p *Plan) AnySet(src reflect.Value) bool {
	return slices.ContainsFunc(p.Params, func(param Param) bool { return !src.FieldByIndex(param.index).IsZero() })
}

// ParamTag reads a field's path or query tag. ok is false when it has neither.
func ParamTag(field reflect.StructField) (name string, inPath, required, ok bool) {
	if tag, tagged := field.Tag.Lookup("path"); tagged && tag != "-" {
		return tag, true, true, true
	}
	tag, tagged := field.Tag.Lookup("query")
	if !tagged || tag == "-" {
		return "", false, false, false
	}
	name, options, _ := strings.Cut(tag, ",")
	if name == "" {
		name = strings.ToLower(field.Name)
	}
	return name, false, slices.Contains(strings.Split(options, ","), "required"), true
}

func (p *Plan) collect(t reflect.Type, index []int) error {
	for i := range t.NumField() {
		field := t.Field(i)
		at := append(slices.Clone(index), i)
		name, inPath, required, tagged := ParamTag(field)
		if !tagged {
			if !fromBody(field) {
				if (field.Anonymous || decodesItself(t)) && reaches(field.Type, isTagged) {
					return fmt.Errorf("%s.%s: a path or query tag inside it would do nothing; remove its json:\"-\", or move the field to the input struct", t, field.Name)
				}
				continue
			}
			if _, flat := wireName(field); flat && field.Type.Kind() == reflect.Struct {
				if err := p.collect(field.Type, at); err != nil {
					return err
				}
				continue
			}
			if reaches(field.Type, isTagged) {
				return fmt.Errorf("%s.%s: a path or query tag inside it would do nothing; only fields of the input struct, and of structs it embeds by value, can have one", t, field.Name)
			}
			p.HasBody = p.HasBody || field.IsExported()
			continue
		}
		where := t.String() + "." + field.Name
		_, alsoQuery := field.Tag.Lookup("query")
		switch {
		case !field.IsExported():
			return fmt.Errorf("%s: a path or query field must be exported", where)
		case inPath && (name == "" || alsoQuery):
			return fmt.Errorf("%s: a path tag needs a name, and no query tag beside it", where)
		case hasJSONName(field):
			return fmt.Errorf("%s: a field is read from the path, the query or the body, so it cannot have a json name beside its path or query tag", where)
		case !Parses(field.Type, !inPath):
			return fmt.Errorf("%s: %s cannot be read from the path or the query", where, field.Type)
		}
		for _, other := range p.Params {
			if other.Name == name && other.InPath == inPath {
				return fmt.Errorf("%s: %q is already the name of %s", where, name, other.Field.Name)
			}
		}
		rules, err := FieldRules(field)
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		required = required || (rules != nil && rules.Required)
		p.Params = append(p.Params, Param{Name: name, InPath: inPath, Required: required, Field: field, Rules: rules, index: at})
	}
	return nil
}

func hasJSONName(field reflect.StructField) bool {
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	return name != "" && name != "-"
}

// Parses reports whether text can be read into t: a scalar, a pointer to one
// or, for a query parameter or a form field, a list of them.
func Parses(t reflect.Type, list bool) bool {
	if t.Kind() == reflect.Pointer {
		return t.Elem().Kind() != reflect.Pointer && Parses(t.Elem(), false)
	}
	if reflect.PointerTo(t).Implements(textUnmarshaler) {
		return true
	}
	switch t.Kind() {
	case reflect.String, reflect.Bool, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	case reflect.Slice:
		return list && t.Elem().Kind() != reflect.Uint8 && t.Elem().Kind() != reflect.Pointer && Parses(t.Elem(), false)
	}
	return false
}

// Apply sets every path and query field of dst, a value of the plan's type,
// from a request, and then runs every check. It clears those fields first, so
// nothing a body put there survives. An empty query value counts as one that
// was not sent, and one that was not sent is not checked.
func (p *Plan) Apply(dst reflect.Value, path map[string]string, query url.Values) error {
	for _, param := range p.Params {
		dst.FieldByIndex(param.index).SetZero()
	}
	unread, failed := map[string]string{}, map[string]string{}
	check := func(param Param, field reflect.Value) {
		if param.Rules == nil {
			return
		}
		if problem := param.Rules.Check(field); problem.Text != "" {
			failed[param.Name] = problem.Text
		}
	}
	for _, param := range p.Params {
		field := dst.FieldByIndex(param.index)
		if param.InPath {
			text, declared := path[param.Name]
			if !declared {
				return fmt.Errorf("the route's pattern has no {%s}, which %s reads", param.Name, param.Field.Name)
			}
			if text == "" || setText(field, text) != nil {
				return &PathError{Name: param.Name}
			}
			check(param, field)
			continue
		}
		values := slices.DeleteFunc(slices.Clone(query[param.Name]), func(text string) bool { return text == "" })
		if len(values) == 0 {
			if param.Required {
				unread[param.Name] = "is required"
			}
			continue
		}
		if err := SetTexts(field, values); err != nil {
			unread[param.Name] = "must be " + describe(field.Type())
			continue
		}
		check(param, field)
	}
	if len(unread) > 0 {
		return &QueryError{Fields: unread}
	}
	if p.root != nil {
		p.root.check(dst, nil, &problems{fields: failed, count: len(failed)})
	}
	if len(failed) > 0 {
		return &CheckError{Fields: failed}
	}
	return nil
}

// SetTexts reads values into field, whose type Parses accepts. Only a list takes
// more than the first.
func SetTexts(field reflect.Value, values []string) error {
	if field.Kind() != reflect.Slice || field.Addr().Type().Implements(textUnmarshaler) {
		return setText(field, values[0])
	}
	list := reflect.MakeSlice(field.Type(), len(values), len(values))
	for i, text := range values {
		if err := setText(list.Index(i), text); err != nil {
			return err
		}
	}
	field.Set(list)
	return nil
}

func setText(field reflect.Value, text string) error {
	if field.Kind() == reflect.Pointer {
		value := reflect.New(field.Type().Elem())
		if err := setText(value.Elem(), text); err != nil {
			return err
		}
		field.Set(value)
		return nil
	}
	if reader, ok := field.Addr().Interface().(encoding.TextUnmarshaler); ok {
		return reader.UnmarshalText([]byte(text))
	}
	bits := 0
	switch field.Kind() {
	case reflect.String, reflect.Bool:
	default:
		bits = field.Type().Bits()
	}
	switch field.Kind() {
	case reflect.String:
		field.SetString(text)
	case reflect.Bool:
		value, err := strconv.ParseBool(text)
		field.SetBool(value)
		return err
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value, err := strconv.ParseInt(text, 10, bits)
		field.SetInt(value)
		return err
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value, err := strconv.ParseUint(text, 10, bits)
		field.SetUint(value)
		return err
	case reflect.Float32, reflect.Float64:
		value, err := strconv.ParseFloat(text, bits)
		if err == nil && (math.IsNaN(value) || math.IsInf(value, 0)) {
			return errors.New("not a finite number") // NaN would pass every bound
		}
		field.SetFloat(value)
		return err
	}
	return nil
}

// describe names what a value of type t looks like, for the client.
func describe(t reflect.Type) string {
	for t.Kind() == reflect.Pointer || (t.Kind() == reflect.Slice && !reflect.PointerTo(t).Implements(textUnmarshaler)) {
		t = t.Elem()
	}
	switch t {
	case timeType:
		return "a date and time such as 2026-01-31T15:04:05Z"
	case dateType:
		return "a date such as 2026-01-31"
	case decimalType:
		return "a decimal number"
	}
	if reflect.PointerTo(t).Implements(textUnmarshaler) {
		return "a valid value"
	}
	switch t.Kind() {
	case reflect.Bool:
		return "true or false"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number, 0 or more, in range"
	}
	return "a whole number in range"
}
