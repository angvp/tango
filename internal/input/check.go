package input

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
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
	t = indirect(t)
	if known, ok := b.nodes[t]; ok {
		return known, nil
	}
	switch t.Kind() {
	case reflect.Struct:
		n := &node{}
		b.nodes[t] = n
		return n, b.fields(n, t, false, nil)
	case reflect.Slice, reflect.Array, reflect.Map:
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

// fields adds to n the fields of t. At the root it leaves out path and query
// fields, which Apply checks as it fills them. shadowed holds the wire names
// of the structs around an embedded one, which JSON fills instead of its own.
func (b *builder) fields(n *node, t reflect.Type, root bool, shadowed map[string]bool) error {
	own := maps.Clone(shadowed)
	if own == nil {
		own = map[string]bool{}
	}
	for i := range t.NumField() {
		field := t.Field(i)
		if name, flat := wireName(field); !flat && field.IsExported() && fromBody(field) {
			own[name] = true
		}
	}
	for i := range t.NumField() {
		field := t.Field(i)
		where := t.String() + "." + field.Name
		if _, _, _, isParam := ParamTag(field); isParam && root {
			continue
		}
		_, checked := field.Tag.Lookup("check")
		if !fromBody(field) {
			if checked {
				return fmt.Errorf("%s: a check on a field no request can fill", where)
			}
			if decodesItself(t) && reaches(field.Type, isChecked) {
				return fmt.Errorf("%s: %s decodes itself and could fill this field, whose checks would not run", where, t)
			}
			continue
		}
		rules, err := FieldRules(field)
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		name, flat := wireName(field)
		if flat && rules != nil {
			return fmt.Errorf("%s: a check on an embedded struct; put it on a field", where)
		}
		if !flat && shadowed[name] {
			continue
		}
		b.found = b.found || rules != nil
		var child *node
		switch {
		case flat && field.Type.Kind() == reflect.Pointer:
			if reaches(field.Type, isChecked) {
				return fmt.Errorf("%s: embed the struct itself, not a pointer, to check its fields: a nil one would skip them", where)
			}
		case flat:
			child = &node{}
			err = b.fields(child, field.Type, root, own)
		default:
			child, err = b.of(field.Type)
		}
		if err != nil {
			return err
		}
		if rules != nil || child != nil {
			n.fields = append(n.fields, nodeField{index: i, name: name, rules: rules, child: child})
		}
	}
	return nil
}

// fromBody reports whether JSON can fill a field.
func fromBody(field reflect.StructField) bool {
	return (field.IsExported() || field.Anonymous) && field.Tag.Get("json") != "-"
}

// wireName is a field's name in JSON. flat reports an embedded struct whose
// fields JSON treats as its parent's; it has no name.
func wireName(field reflect.StructField) (name string, flat bool) {
	name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
	embedded := field.Anonymous || slices.Contains(strings.Split(options, ","), "embed")
	if name == "" && embedded && indirect(field.Type).Kind() == reflect.Struct {
		return "", true
	}
	if name == "" {
		name = field.Name
	}
	return name, false
}

// decodesItself reports whether t has its own way to read JSON.
func decodesItself(t reflect.Type) bool {
	pointer := reflect.PointerTo(t)
	_, streams := pointer.MethodByName("UnmarshalJSONFrom")
	return streams || pointer.Implements(jsonUnmarshaler) || pointer.Implements(textUnmarshaler)
}

func indirect(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func isChecked(field reflect.StructField) bool {
	_, ok := field.Tag.Lookup("check")
	return ok
}

func isTagged(field reflect.StructField) bool {
	_, _, _, ok := ParamTag(field)
	return ok
}

// reaches reports whether a body value of type t can hold a field that wanted
// accepts, at any depth.
func reaches(t reflect.Type, wanted func(reflect.StructField) bool) bool {
	seen := map[reflect.Type]bool{}
	var visit func(reflect.Type) bool
	visit = func(t reflect.Type) bool {
		if seen[t] {
			return false
		}
		seen[t] = true
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			return visit(t.Elem())
		case reflect.Struct:
			own := decodesItself(t) // so it may fill any field
			for i := range t.NumField() {
				if field := t.Field(i); (fromBody(field) || own) && (wanted(field) || visit(field.Type)) {
					return true
				}
			}
		}
		return false
	}
	return visit(t)
}

// place is where a value sits in the body. Its text is made only when there
// is a problem to report: a body may hold far more values than problems.
type place struct {
	parent *place
	name   string // of a field
	index  int    // of a list item, or -1 for a map's
}

// maxPlace bounds the text of one place; a recursive type can nest deeply.
const maxPlace = 200

// String is a path such as lines[1].quantity. A map's key is the client's own
// text, so it is written as [*].
func (p *place) String() string {
	var steps []*place
	for ; p != nil; p = p.parent {
		steps = append(steps, p)
	}
	var text strings.Builder
	for _, step := range slices.Backward(steps) {
		switch {
		case step.name != "":
			if text.Len() > 0 {
				text.WriteByte('.')
			}
			text.WriteString(step.name)
		case step.index < 0:
			text.WriteString("[*]")
		default:
			text.WriteString("[" + strconv.Itoa(step.index) + "]")
		}
		if text.Len() > maxPlace {
			return text.String()[:maxPlace] + "..."
		}
	}
	return text.String()
}

// problems collects what failed. It counts every problem, because many may
// share one name and each name costs work.
type problems struct {
	fields map[string]string
	count  int
}

func (p *problems) full() bool { return p.count >= maxProblems }

func (n *node) check(value reflect.Value, at *place, found *problems) {
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return
		}
		value = value.Elem()
	}
	switch value.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < value.Len() && !found.full(); i++ {
			n.item.check(value.Index(i), &place{parent: at, index: i}, found)
		}
		return
	case reflect.Map:
		for entries := value.MapRange(); entries.Next() && !found.full(); {
			n.item.check(entries.Value(), &place{parent: at, index: -1}, found)
		}
		return
	}
	for _, field := range n.fields {
		if found.full() {
			return
		}
		held, here := value.Field(field.index), at
		if field.name != "" {
			here = &place{parent: at, name: field.name}
		}
		if field.rules != nil {
			if problem := field.rules.Check(held); problem.Text != "" {
				found.fields[here.String()] = problem.Text
				found.count++
				continue
			}
		}
		if field.child != nil {
			field.child.check(held, here, found)
		}
	}
}
