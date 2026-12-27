package input

import (
	"fmt"
	"reflect"
	"strings"
)

// node is what to check in values of one type: the rules of a struct's fields
// and the types reached through them.
type node struct {
	fields []nodeField // of a struct
	item   *node       // of a list or a map
}

type nodeField struct {
	index int
	name  string // the name on the wire; "" for an embedded struct
	rules *Rules
	child *node
}

// builder makes nodes, one for each type, so a type may contain itself.
type builder struct {
	nodes map[reflect.Type]*node
	found bool // whether any type reached has a rule
}

// of returns the node of t, or nil when values of t hold nothing to check.
func (b *builder) of(t reflect.Type) (*node, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if known, ok := b.nodes[t]; ok {
		return known, nil
	}
	switch {
	case isPlainStruct(t):
		n := &node{}
		b.nodes[t] = n
		return n, b.fields(n, t, false)
	case t.Kind() == reflect.Slice, t.Kind() == reflect.Array, t.Kind() == reflect.Map:
		n := &node{}
		b.nodes[t] = n
		item, err := b.of(t.Elem())
		n.item = item
		if item == nil {
			b.nodes[t] = nil
			return nil, err
		}
		return n, err
	}
	return nil, nil
}

// root is of for the input struct itself, whose path and query fields Apply
// checks as it fills them. Deeper down those tags mean nothing.
func (b *builder) root(t reflect.Type) (*node, error) {
	if !isPlainStruct(t) {
		return b.of(t)
	}
	n := &node{}
	return n, b.fields(n, t, true)
}

func (b *builder) fields(n *node, t reflect.Type, root bool) error {
	for i := range t.NumField() {
		field := t.Field(i)
		_, checked := field.Tag.Lookup("check")
		if _, _, _, isParam := ParamTag(field); root && isParam {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() && !field.Anonymous || field.Tag.Get("json") == "-" {
			if checked {
				return fmt.Errorf("%s.%s: a check on a field no request can fill", t, field.Name)
			}
			continue
		}
		rules, err := FieldRules(field)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", t, field.Name, err)
		}
		b.found = b.found || rules != nil
		flat := field.Anonymous && name == "" && isPlainStruct(indirect(field.Type))
		var child *node
		if root && flat && field.Type.Kind() == reflect.Struct {
			child, err = b.root(field.Type)
		} else {
			child, err = b.of(field.Type)
		}
		if err != nil {
			return err
		}
		if rules == nil && child == nil {
			continue
		}
		if name == "" && !flat {
			name = field.Name
		}
		n.fields = append(n.fields, nodeField{index: i, name: name, rules: rules, child: child})
	}
	return nil
}

func indirect(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func (n *node) check(value reflect.Value, at string, problems map[string]string) {
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return
		}
		value = value.Elem()
	}
	switch value.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < value.Len() && len(problems) < maxProblems; i++ {
			n.item.check(value.Index(i), fmt.Sprintf("%s[%d]", at, i), problems)
		}
		return
	case reflect.Map:
		for entries := value.MapRange(); entries.Next() && len(problems) < maxProblems; {
			n.item.check(entries.Value(), fmt.Sprintf("%s[%v]", at, entries.Key()), problems)
		}
		return
	}
	for _, field := range n.fields {
		if len(problems) >= maxProblems {
			return
		}
		held := value.Field(field.index)
		name := at
		if field.name != "" {
			name = strings.TrimPrefix(at+"."+field.name, ".")
		}
		if field.rules != nil {
			if problem := field.rules.problem(held); problem != "" {
				problems[name] = problem
				continue
			}
		}
		if field.child != nil {
			field.child.check(held, name, problems)
		}
	}
}
