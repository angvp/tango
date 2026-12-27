package openapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/angvp/tango"
	"github.com/angvp/tango/internal/input"
)

func inputType(doc *tango.RouteDoc) reflect.Type {
	t := reflect.TypeOf(doc.Input)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// inputPlan reads the tags of RouteDoc.Input, or returns nil without one.
func inputPlan(doc *tango.RouteDoc) (*input.Plan, error) {
	if doc == nil || doc.Input == nil {
		return nil, nil
	}
	t := inputType(doc)
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("Input: %s must be a struct", t)
	}
	plan, err := input.For(t)
	if err != nil {
		return nil, fmt.Errorf("Input: %w", err)
	}
	return plan, nil
}

// typePathParameter gives a path parameter the type and text of the Input
// field that reads it. Without one it stays a string.
func typePathParameter(param map[string]any, p pathParam, doc *tango.RouteDoc, known *schemas) error {
	plan, err := inputPlan(doc)
	if plan == nil || err != nil {
		return err
	}
	for _, field := range plan.Params {
		if !field.InPath || (field.Name != p.name && !(p.wildcard && field.Name == "*")) {
			continue
		}
		described, err := queryParameter(field.Name, true, field.Field, field.Rules, known)
		if err != nil {
			return fmt.Errorf("Input.%s: %w", field.Field.Name, err)
		}
		param["schema"] = described["schema"]
		if text, ok := described["description"]; ok {
			param["description"] = text
		}
	}
	return nil
}

func queryParameter(name string, required bool, field reflect.StructField, rules *input.Rules, known *schemas) (map[string]any, error) {
	t := field.Type
	for t.Kind() == reflect.Pointer {
		t = t.Elem() // a pointer only tells the View whether a value was sent
	}
	schema, err := known.forQueryType(t)
	if err != nil {
		return nil, err
	}
	if rules != nil {
		applyRules(schema, t, rules)
	}
	param := map[string]any{"name": name, "in": "query", "required": required, "schema": schema}
	describeField(param, field)
	return param, nil
}

// applyRules writes a check tag as schema keywords.
func applyRules(schema map[string]any, t reflect.Type, rules *input.Rules) {
	if _, isRef := schema["$ref"]; isRef {
		return
	}
	nullable := t.Kind() == reflect.Pointer
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	low, high := "minimum", "maximum"
	switch {
	case t == decimalType:
		// A Decimal travels as text, which has no bounds of its own.
		describeBounds(schema, rules)
		low, high = "", ""
	case t.Kind() == reflect.String:
		low, high = "minLength", "maxLength"
	case t.Kind() == reflect.Slice:
		low, high = "minItems", "maxItems"
	case t.Kind() == reflect.Map:
		low, high = "minProperties", "maxProperties"
	}
	if low != "" {
		if rules.Min != "" {
			schema[low] = number(rules.Min)
		}
		if rules.Max != "" {
			schema[high] = number(rules.Max)
		}
		if _, set := schema[low]; rules.Required && !set && low != "minimum" {
			schema[low] = json.Number("1")
		}
	}
	target := schema
	if t.Kind() == reflect.Slice {
		items, ok := schema["items"].(map[string]any)
		if !ok {
			return
		}
		target, nullable = items, false
	}
	if rules.Email {
		target["format"] = "email"
	}
	if len(rules.OneOf) > 0 {
		choices := make([]any, 0, len(rules.OneOf)+1)
		for _, choice := range rules.OneOf {
			if kind := target["type"]; kind == "integer" || isNullable(kind, "integer") {
				choices = append(choices, json.Number(choice))
			} else {
				choices = append(choices, choice)
			}
		}
		if nullable {
			choices = append(choices, nil)
		}
		target["enum"] = choices
	}
}

func isNullable(kind any, want string) bool {
	kinds, ok := kind.([]any)
	return ok && len(kinds) == 2 && kinds[0] == want
}

// number is a bound as JSON writes it: Go also reads "+5", ".5" and hex.
func number(text string) json.Number {
	if json.Valid([]byte(text)) {
		return json.Number(text)
	}
	value, _ := strconv.ParseFloat(text, 64)
	return json.Number(strconv.FormatFloat(value, 'f', -1, 64))
}

func describeBounds(schema map[string]any, rules *input.Rules) {
	text := ""
	if rules.Min != "" {
		text = "At least " + rules.Min + ". "
	}
	if rules.Max != "" {
		text += "At most " + rules.Max + "."
	}
	if text != "" {
		schema["description"] = strings.TrimSpace(text)
	}
}
