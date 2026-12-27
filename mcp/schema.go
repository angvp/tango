package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

const (
	componentRef = "#/components/schemas/"
	defsRef      = "#/$defs/"
)

// inputSchema is one flat object of the route's path, query and body fields,
// and records on t which argument goes where.
func (t *tool) inputSchema(op *operation) (map[string]any, error) {
	properties := map[string]any{}
	required := []string{}
	add := func(name string, schema any, needed bool) error {
		if _, taken := properties[name]; taken {
			return fmt.Errorf("argument %q is in more than one of the path, the query and the body", name)
		}
		properties[name] = schema
		if needed {
			required = append(required, name)
		}
		return nil
	}
	for _, p := range op.Parameters {
		if p.Description != "" {
			p.Schema["description"] = p.Description
		}
		if err := add(p.Name, p.Schema, p.Required); err != nil {
			return nil, err
		}
		if p.In == "path" {
			t.path = append(t.path, p.Name)
		} else {
			t.query = append(t.query, p.Name)
		}
	}
	if op.RequestBody != nil {
		t.hasBody = true
		body := op.RequestBody.schema()
		fields, flat := op.inline(body)["properties"].(map[string]any)
		if !flat {
			t.bodyWhole = true
			if err := add(wholeBody, body, true); err != nil {
				return nil, err
			}
		}
		needed, _ := op.inline(body)["required"].([]any)
		for name, schema := range fields {
			if err := add(name, schema, slices.Contains(needed, any(name))); err != nil {
				return nil, err
			}
			t.body = append(t.body, name)
		}
	}
	slices.Sort(required) // map order must not reach the schema
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return op.standalone(schema), nil
}

// outputSchema is the schema of the route's one successful response, or nil
// when it has none, several, or one that is not an object.
func (op *operation) outputSchema() map[string]any {
	var success []content
	for status, response := range op.Responses {
		if strings.HasPrefix(status, "2") {
			success = append(success, response)
		}
	}
	if len(success) != 1 {
		return nil
	}
	schema := op.inline(success[0].schema())
	if schema["type"] != "object" {
		return nil
	}
	output := op.standalone(schema)
	for _, member := range []string{"properties", "$defs"} {
		allowNull(output[member])
	}
	allowNull(output["additionalProperties"])
	return output
}

// inline returns the component a schema refers to, or the schema itself.
func (op *operation) inline(schema map[string]any) map[string]any {
	if ref, ok := schema["$ref"].(string); ok {
		return op.components[strings.TrimPrefix(ref, componentRef)]
	}
	return schema
}

// standalone returns a copy of schema that carries, under $defs, every
// component it reaches, because a tool's schema has no document around it.
func (op *operation) standalone(schema map[string]any) map[string]any {
	defs := map[string]any{}
	var copyOf func(value any) any
	copyOf = func(value any) any {
		switch value := value.(type) {
		case map[string]any:
			out := make(map[string]any, len(value))
			for key, member := range value {
				ref, isRef := member.(string)
				if name, ok := strings.CutPrefix(ref, componentRef); key == "$ref" && isRef && ok {
					out[key] = defsRef + name
					if _, seen := defs[name]; !seen {
						defs[name] = nil // reserve it: a type may contain itself
						defs[name] = copyOf(op.components[name])
					}
					continue
				}
				out[key] = copyOf(member)
			}
			return out
		case []any:
			out := make([]any, len(value))
			for i, member := range value {
				out[i] = copyOf(member)
			}
			return out
		}
		return value
	}
	out := copyOf(schema).(map[string]any)
	if len(defs) > 0 {
		out["$defs"] = defs
	}
	return out
}

// allowNull lets every slice, map and []byte in a response schema be null,
// which is how encoding/json writes a nil one. Clients check a tool's result
// against its schema, and refuse the whole result otherwise.
func allowNull(value any) {
	switch value := value.(type) {
	case map[string]any:
		for _, member := range value {
			allowNull(member)
		}
		kind, _ := value["type"].(string)
		_, isMap := value["additionalProperties"].(map[string]any)
		if kind == "array" || (kind == "object" && isMap) || (kind == "string" && value["format"] == "byte") {
			value["type"] = []any{kind, "null"}
		}
	case []any:
		for _, member := range value {
			allowNull(member)
		}
	}
}

// resolve prepares schema to validate arguments.
func resolve(schema map[string]any) (*jsonschema.Resolved, error) {
	encoded, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	var parsed jsonschema.Schema
	if err := json.Unmarshal(encoded, &parsed); err != nil {
		return nil, fmt.Errorf("input schema: %w", err)
	}
	resolved, err := parsed.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("input schema: %w", err)
	}
	return resolved, nil
}
