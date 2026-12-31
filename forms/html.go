package forms

import (
	"encoding"
	"fmt"
	"html/template"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/angvp/tango/model"
)

// Choice is one option of a <select>: the value it sends and the text it
// shows.
type Choice struct {
	Value any
	Label string
}

var (
	dateType    = reflect.TypeFor[model.Date]()
	decimalType = reflect.TypeFor[model.Decimal]()

	attributeName = regexp.MustCompile(`^[A-Za-z_:@][-A-Za-z0-9_:.@]*$`)

	// inputTypes are what a template may ask for instead of the type the field
	// gives. A checkbox and a file come only from the field.
	inputTypes = []string{"text", "email", "number", "date", "hidden", "password", "search", "tel", "url",
		"color", "range", "month", "week", "time", "datetime-local"}
)

// SetOptions gives a field the options its <select> shows, for labels a rule
// does not have or rows of the database. It only draws them: a value that is
// not among them is for the field's rules, or a foreign key, to refuse. It
// panics when the form has no such field.
func (f *Form[T]) SetOptions(field string, options []Choice) {
	f.def.mustField(field)
	f.options[field] = options
}

// Text returns a field's value as text: what was typed in a form that was
// read, even if it was refused, and the field of Values otherwise. It is for a
// control the template writes by hand.
func (f *Form[T]) Text(field string) string {
	return strings.Join(f.texts(f.def.mustField(field)), ", ")
}

func (f *Form[T]) texts(field *field) []string {
	if f.typed != nil || field.file {
		return f.typed[field.name]
	}
	return texts(reflect.ValueOf(&f.Values).Elem().FieldByIndex(field.index))
}

// Input returns a field's control: its name, id, type, value, limits and error
// state. The field gives the type: a checkbox for a bool, a date, a number, an
// email address, a file, a <select> for a field with choices, and a text for
// the rest.
//
// attributes are pairs of a name and a value to add: "class" "field". A value
// true writes the name alone, and false leaves it out. "type" replaces the
// input's type, with "hidden" or "password" for instance; the value of a
// password is never written. "id" replaces the default, "f-" and the field's
// name. While the field has an error, aria-describedby names the id and
// "-err", for the element that shows it. Values are escaped as text, so a
// visitor's own text does not belong in an attribute that runs as code, such
// as those of htmx or Alpine.
//
// Input panics when the form has no such field or an attribute is not
// possible, which a template reports as its error.
func (f *Form[T]) Input(field string, attributes ...any) template.HTML {
	fd := f.def.mustField(field)
	attrs := readAttributes(attributes)
	choices, chosen := f.choices(fd)
	kind, asked := attrs.take("type")
	if !asked && chosen {
		return f.choose(fd, choices, attrs)
	}
	own := fd.inputType()
	if !asked {
		kind = own
	} else if fd.typ.Kind() == reflect.Slice || (kind != own && (own == "file" || !slices.Contains(inputTypes, kind))) {
		panic(fmt.Sprintf("forms: %s.%s cannot be an input of type %q", f.def.name, field, kind))
	}

	tag := f.open("input", fd, attrs)
	tag.set("type", kind)
	switch kind {
	case "file":
	case "password":
		tag.limits(fd, false)
	case "checkbox":
		tag.set("value", "true")
		if f.ticked(fd) {
			tag.set("checked", true)
		}
	default:
		tag.set("value", first(f.texts(fd)))
		if kind != "hidden" {
			tag.limits(fd, kind == "number" || kind == "range")
		}
	}
	if fd.rules.Required && kind != "hidden" {
		tag.set("required", true)
	}
	return tag.html("")
}

// Textarea is Input for a long text.
func (f *Form[T]) Textarea(field string, attributes ...any) template.HTML {
	fd := f.def.mustField(field)
	if fd.file || fd.typ.Kind() == reflect.Bool || fd.typ.Kind() == reflect.Slice {
		panic(fmt.Sprintf("forms: %s.%s cannot be a textarea", f.def.name, field))
	}
	tag := f.open("textarea", fd, readAttributes(attributes))
	tag.limits(fd, false)
	if fd.rules.Required {
		tag.set("required", true)
	}
	// HTML drops one line break after the opening tag, so one is given to drop.
	return tag.html("\n" + template.HTMLEscapeString(first(f.texts(fd))) + "</textarea>")
}

// choices returns the options of a field, and whether it is a <select>.
func (f *Form[T]) choices(field *field) ([]Choice, bool) {
	if options, ok := f.options[field.name]; ok {
		return options, true
	}
	choices := make([]Choice, len(field.rules.OneOf))
	for i, value := range field.rules.OneOf {
		choices[i] = Choice{Value: value, Label: value}
	}
	return choices, len(choices) > 0 || (field.typ.Kind() == reflect.Slice && !field.file)
}

func (f *Form[T]) choose(field *field, choices []Choice, attrs *attributes) template.HTML {
	tag := f.open("select", field, attrs)
	many := field.typ.Kind() == reflect.Slice
	if many {
		tag.set("multiple", true)
	}
	if field.rules.Required {
		tag.set("required", true)
	}
	current := f.texts(field)
	if !many {
		current = []string{first(current)}
	}
	var options strings.Builder
	found, hasBlank := false, false
	for _, choice := range choices {
		value := fmt.Sprint(choice.Value)
		hasBlank = hasBlank || value == ""
		selected := ""
		if slices.Contains(current, value) && (many || !found) {
			selected, found = " selected", true
		}
		fmt.Fprintf(&options, `<option value="%s"%s>%s</option>`,
			template.HTMLEscapeString(value), selected, template.HTMLEscapeString(choice.Label))
	}
	// Without an empty option a browser sends the first one for a visitor who
	// chose nothing, and an optional field could not be left empty.
	blank := ""
	if !many && !hasBlank && (!found || !field.rules.Required) {
		blank = `<option value=""></option>`
	}
	return tag.html(blank + options.String() + "</select>")
}

func (f *Form[T]) ticked(field *field) bool {
	value := reflect.ValueOf(&f.Values).Elem().FieldByIndex(field.index)
	if value.Kind() == reflect.Pointer {
		return !value.IsNil() && value.Elem().Bool()
	}
	return value.Bool()
}

func (f *field) inputType() string {
	switch {
	case f.file:
		return "file"
	case f.typ.Kind() == reflect.Bool:
		return "checkbox"
	case f.typ == dateType:
		return "date"
	case f.typ == decimalType:
		return "number"
	case f.rules.Email:
		return "email"
	case reflect.PointerTo(f.typ).Implements(reflect.TypeFor[encoding.TextUnmarshaler]()):
		return "text"
	}
	switch f.typ.Kind() {
	case reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "number"
	}
	return "text"
}

// control is an opening tag as it is written.
type control struct {
	element string
	attrs   *attributes
	text    strings.Builder
}

func (f *Form[T]) open(element string, field *field, attrs *attributes) *control {
	c := &control{element: element, attrs: attrs}
	c.text.WriteString("<" + element)
	id, given := attrs.take("id")
	if !given {
		id = "f-" + field.name
	}
	c.set("id", id)
	c.set("name", field.name)
	if f.errors[field.name] != "" {
		described, _ := attrs.take("aria-describedby")
		attrs.drop("aria-invalid")
		c.set("aria-invalid", "true")
		c.set("aria-describedby", strings.TrimSpace(described+" "+id+"-err"))
	}
	return c
}

// limits writes the bounds a browser checks before it sends the form.
func (c *control) limits(field *field, number bool) {
	low, high := "minlength", "maxlength"
	if number {
		low, high = "min", "max"
		if field.typ == decimalType || field.typ.Kind() == reflect.Float32 || field.typ.Kind() == reflect.Float64 {
			c.set("step", "any") // the default refuses decimals
		}
	} else if field.typ.Kind() != reflect.String {
		return
	}
	if field.rules.Min != "" {
		c.set(low, field.rules.Min)
	}
	if field.rules.Max != "" {
		c.set(high, field.rules.Max)
	}
}

// set writes an attribute unless the template gave its own.
func (c *control) set(name string, value any) {
	if !c.attrs.has(name) {
		c.write(name, value)
	}
}

func (c *control) write(name string, value any) {
	switch value {
	case false:
	case true:
		c.text.WriteString(" " + name)
	default:
		fmt.Fprintf(&c.text, ` %s="%s"`, name, template.HTMLEscapeString(fmt.Sprint(value)))
	}
}

func (c *control) html(content string) template.HTML {
	for _, attr := range c.attrs.list {
		c.write(attr.name, attr.value)
	}
	return template.HTML(c.text.String() + ">" + content) // every part above is escaped or checked
}

type attribute struct {
	name  string
	value any
}

type attributes struct{ list []attribute }

func readAttributes(pairs []any) *attributes {
	if len(pairs)%2 != 0 {
		panic("forms: attributes come in pairs of a name and a value")
	}
	attrs := &attributes{}
	for i := 0; i < len(pairs); i += 2 {
		name, _ := pairs[i].(string)
		name = strings.ToLower(name)
		switch {
		case !attributeName.MatchString(name), attrs.has(name):
			panic(fmt.Sprintf("forms: %v is not an attribute name, or is given twice", pairs[i]))
		case name == "name", name == "value", name == "checked", name == "multiple":
			panic("forms: the form writes the attribute " + name)
		case strings.HasPrefix(name, "on"), name == "style":
			panic("forms: " + name + " would run or style inline, which a strict Content-Security-Policy refuses")
		}
		attrs.list = append(attrs.list, attribute{name, pairs[i+1]})
	}
	return attrs
}

func (a *attributes) has(name string) bool {
	return slices.ContainsFunc(a.list, func(attr attribute) bool { return attr.name == name })
}

// take removes an attribute and returns its value as text.
func (a *attributes) take(name string) (string, bool) {
	for _, attr := range a.list {
		if attr.name == name {
			a.drop(name)
			return fmt.Sprint(attr.value), true
		}
	}
	return "", false
}

func (a *attributes) drop(name string) {
	a.list = slices.DeleteFunc(a.list, func(attr attribute) bool { return attr.name == name })
}

func first(texts []string) string {
	if len(texts) == 0 {
		return ""
	}
	return texts[0]
}

// texts writes a value as a form sends it.
func texts(value reflect.Value) []string {
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		value = value.Elem()
	}
	if zero, ok := value.Interface().(time.Time); ok && zero.IsZero() {
		return nil
	}
	if writer, ok := value.Interface().(encoding.TextMarshaler); ok {
		text, err := writer.MarshalText()
		if err != nil {
			return nil
		}
		return []string{string(text)}
	}
	switch value.Kind() {
	case reflect.Slice:
		var list []string
		for i := range value.Len() {
			list = append(list, texts(value.Index(i))...)
		}
		return list
	case reflect.Float32, reflect.Float64:
		return []string{strconv.FormatFloat(value.Float(), 'f', -1, value.Type().Bits())}
	}
	return []string{fmt.Sprint(value.Interface())}
}
