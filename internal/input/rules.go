package input

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/mail"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/angvp/tango/model"
)

var (
	timeType    = reflect.TypeFor[time.Time]()
	dateType    = reflect.TypeFor[model.Date]()
	decimalType = reflect.TypeFor[model.Decimal]()

	jsonNumberType = reflect.TypeFor[json.Number]()
)

// Rules is what a field's check tag asks of its value. Min and Max are the
// tag's own text, "" when absent; what they bound depends on the type: the
// value of a number, the characters of a text, the items of a list or map.
type Rules struct {
	Required bool
	Min, Max string
	OneOf    []string
	Email    bool

	checks []func(reflect.Value) Problem
}

// Problem is what is wrong with a value; the zero one is nothing. Rule and
// Limit let a form word it its own way: Rule says what a bound measures
// (min_length, not min, for a text), and Limit is the bound as the tag wrote
// it, "" for a rule without one.
type Problem struct{ Rule, Limit, Text string }

// The rules a Problem names. RuleInvalid is a value that is not of its type.
const (
	RuleRequired  = "required"
	RuleMin       = "min"
	RuleMax       = "max"
	RuleMinLength = "min_length"
	RuleMaxLength = "max_length"
	RuleMinItems  = "min_items"
	RuleMaxItems  = "max_items"
	RuleOneOf     = "oneof"
	RuleEmail     = "email"
	RuleInvalid   = "invalid"
)

// FieldRules reads field's check tag. It is nil without one, and an error when
// a rule is unknown or does not fit the field's type.
func FieldRules(field reflect.StructField) (*Rules, error) {
	tag, ok := field.Tag.Lookup("check")
	if !ok {
		return nil, nil
	}
	rules := &Rules{}
	base := field.Type
	for base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	if itemType(base) == jsonNumberType && tag != "required" {
		return nil, fmt.Errorf("a json.Number is text, so only the check rule \"required\" fits it; use a number type")
	}
	seen := map[string]bool{}
	for _, part := range strings.Split(tag, ",") {
		name, value, hasValue := strings.Cut(strings.TrimSpace(part), "=")
		if seen[name] {
			return nil, fmt.Errorf("check rule %q is given twice", name)
		}
		seen[name] = true
		if wantsValue := name == "min" || name == "max" || name == "oneof"; hasValue != wantsValue && slices.Contains(ruleNames, name) {
			return nil, fmt.Errorf("check rule %q: a value goes with min, max and oneof, and with no other rule", name)
		}
		if err := rules.add(name, value, field.Type, base); err != nil {
			return nil, err
		}
	}
	if rules.Min != "" && rules.Max != "" {
		if order, err := compareBounds(base, rules.Min, rules.Max); err != nil || order > 0 {
			return nil, fmt.Errorf("check: min=%s is over max=%s", rules.Min, rules.Max)
		}
	}
	return rules, nil
}

var ruleNames = []string{"required", "min", "max", "oneof", "email"}

func (r *Rules) add(name, value string, declared, base reflect.Type) error {
	switch name {
	case "required":
		r.Required = true
		return checkRequired(declared)
	case "min":
		r.Min = value
		return r.addBound(value, base, false)
	case "max":
		r.Max = value
		return r.addBound(value, base, true)
	case "oneof":
		return r.addOneOf(value, base)
	case "email":
		r.Email = true
		if itemType(base).Kind() != reflect.String {
			return fmt.Errorf("check rule \"email\" does not fit %s", declared)
		}
		r.checks = append(r.checks, eachItem(base, func(v reflect.Value) Problem {
			if !isEmail(v.String()) {
				return Problem{Rule: RuleEmail, Text: "must be an email address"}
			}
			return Problem{}
		}))
		return nil
	}
	return fmt.Errorf("unknown check rule %q; the rules are %s", name, strings.Join(ruleNames, ", "))
}

// checkRequired refuses the rule where the zero value may be a real one.
func checkRequired(declared reflect.Type) error {
	switch {
	case declared.Kind() == reflect.Pointer, declared == timeType, declared == dateType:
		return nil
	case declared.Kind() == reflect.String, declared.Kind() == reflect.Slice, declared.Kind() == reflect.Map:
		return nil
	}
	return fmt.Errorf("check rule \"required\" cannot tell a zero %s from one that was not sent; use a pointer", declared)
}

// compareBounds orders two bounds of a field of type base.
func compareBounds(base reflect.Type, low, high string) (int, error) {
	if base == decimalType {
		a, errA := model.ParseDecimal(low)
		b, errB := model.ParseDecimal(high)
		return a.Cmp(b), errors.Join(errA, errB)
	}
	switch base.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		a, errA := strconv.ParseUint(low, 10, 64)
		b, errB := strconv.ParseUint(high, 10, 64)
		return compare(a, b), errors.Join(errA, errB)
	case reflect.Float32, reflect.Float64:
		a, errA := strconv.ParseFloat(low, 64)
		b, errB := strconv.ParseFloat(high, 64)
		return compare(a, b), errors.Join(errA, errB)
	}
	a, errA := strconv.ParseInt(low, 10, 64)
	b, errB := strconv.ParseInt(high, 10, 64)
	return compare(a, b), errors.Join(errA, errB)
}

func compare[T int64 | uint64 | float64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// addBound adds min (upper false) or max (upper true).
func (r *Rules) addBound(text string, base reflect.Type, upper bool) error {
	outside := func(order int) bool { return order < 0 }
	words, number, length, items := "at least ", RuleMin, RuleMinLength, RuleMinItems
	if upper {
		outside = func(order int) bool { return order > 0 }
		words, number, length, items = "at most ", RuleMax, RuleMaxLength, RuleMaxItems
	}
	misses := Problem{Rule: number, Limit: text, Text: "must be " + words + text}
	misfit := fmt.Errorf("check: %q is not a bound for %s", text, base)

	if base == decimalType {
		bound, err := model.ParseDecimal(text)
		if err != nil {
			return misfit
		}
		r.checks = append(r.checks, func(v reflect.Value) Problem {
			if outside(v.Interface().(model.Decimal).Cmp(bound)) {
				return misses
			}
			return Problem{}
		})
		return nil
	}
	switch base.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		bound, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return misfit
		}
		r.checks = append(r.checks, func(v reflect.Value) Problem {
			if outside(compare(v.Int(), bound)) {
				return misses
			}
			return Problem{}
		})
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		bound, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			return misfit
		}
		r.checks = append(r.checks, func(v reflect.Value) Problem {
			if outside(compare(v.Uint(), bound)) {
				return misses
			}
			return Problem{}
		})
	case reflect.Float32, reflect.Float64:
		bound, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(bound) || math.IsInf(bound, 0) {
			return misfit
		}
		r.checks = append(r.checks, func(v reflect.Value) Problem {
			if outside(compare(v.Float(), bound)) {
				return misses
			}
			return Problem{}
		})
	case reflect.String, reflect.Slice, reflect.Map:
		bound, err := strconv.ParseInt(text, 10, 32)
		if err != nil || bound < 0 {
			return misfit
		}
		isText := base.Kind() == reflect.String
		misses := Problem{Rule: items, Limit: text, Text: "must have " + words + count(bound, "item")}
		if isText {
			misses = Problem{Rule: length, Limit: text, Text: "must have " + words + count(bound, "character")}
		}
		r.checks = append(r.checks, func(v reflect.Value) Problem {
			size := 0
			if isText {
				size = utf8.RuneCountInString(v.String())
			} else {
				size = v.Len()
			}
			if outside(compare(int64(size), bound)) {
				return misses
			}
			return Problem{}
		})
	default:
		return misfit
	}
	return nil
}

func count(n int64, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.FormatInt(n, 10) + " " + noun
}

func (r *Rules) addOneOf(value string, base reflect.Type) error {
	r.OneOf = strings.Fields(value)
	if len(r.OneOf) == 0 {
		return errors.New("check rule \"oneof\" needs values, separated by spaces")
	}
	item := itemType(base)
	var text func(reflect.Value) string
	switch item.Kind() {
	case reflect.String:
		text = reflect.Value.String
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		text = func(v reflect.Value) string { return strconv.FormatInt(v.Int(), 10) }
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		text = func(v reflect.Value) string { return strconv.FormatUint(v.Uint(), 10) }
	default:
		return fmt.Errorf("check rule \"oneof\" does not fit %s: it takes texts and integers", base)
	}
	if item.Kind() != reflect.String {
		for _, choice := range r.OneOf {
			if n, err := strconv.ParseInt(choice, 10, 64); err != nil || strconv.FormatInt(n, 10) != choice {
				return fmt.Errorf("check rule \"oneof\": %q is not an integer", choice)
			}
		}
	}
	choices, misses := r.OneOf, Problem{Rule: RuleOneOf, Text: "must be one of: " + strings.Join(r.OneOf, ", ")}
	r.checks = append(r.checks, eachItem(base, func(v reflect.Value) Problem {
		if !slices.Contains(choices, text(v)) {
			return misses
		}
		return Problem{}
	}))
	return nil
}

// itemType is what oneof and email look at: the items of a list, or the value.
func itemType(base reflect.Type) reflect.Type {
	if base.Kind() == reflect.Slice {
		return base.Elem()
	}
	return base
}

func eachItem(base reflect.Type, check func(reflect.Value) Problem) func(reflect.Value) Problem {
	if base.Kind() != reflect.Slice {
		return check
	}
	return func(list reflect.Value) Problem {
		for i := range list.Len() {
			if problem := check(list.Index(i)); problem != (Problem{}) {
				return problem
			}
		}
		return Problem{}
	}
}

// isEmail accepts one plain address: no display name, quoting or spaces.
func isEmail(text string) bool {
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '"' }) {
		return false
	}
	address, err := mail.ParseAddress(text)
	return err == nil && address.Address == text
}

// Check returns what is wrong with a field's value, or the zero Problem.
func (r *Rules) Check(value reflect.Value) Problem {
	if value.Kind() == reflect.Pointer && value.IsNil() {
		if r.Required {
			return Problem{Rule: RuleRequired, Text: "is required"}
		}
		return Problem{}
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return Problem{}
		}
		value = value.Elem()
	}
	if r.Required && isEmpty(value) {
		return Problem{Rule: RuleRequired, Text: "is required"}
	}
	if value.CanFloat() && math.IsNaN(value.Float()) {
		// NaN is neither under nor over a bound.
		return Problem{Rule: RuleInvalid, Text: "must be a number"}
	}
	for _, check := range r.checks {
		if problem := check(value); problem != (Problem{}) {
			return problem
		}
	}
	return Problem{}
}

func isEmpty(value reflect.Value) bool {
	switch {
	case value.Type() == timeType, value.Type() == dateType, value.Kind() == reflect.String:
		return value.IsZero()
	case value.Kind() == reflect.Slice, value.Kind() == reflect.Map:
		return value.Len() == 0
	}
	return false
}
