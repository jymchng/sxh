package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// checkJSONSchemaFlag validates a --json-schema value as Claude Code
// does: it must be JSON, and a JSON Schema. The errors are Claude
// Code's, with the reasons in its validator's (ajv) wording:
//
//	Error: --json-schema is not valid JSON: <parse error>
//	Error: --json-schema is not a valid JSON Schema: data/type must be equal to one of the allowed values, …
func checkJSONSchemaFlag(text string) error {
	var v any
	if msg := jsonParseError(text); msg != "" {
		return fmt.Errorf("Error: --json-schema is not valid JSON: %s", msg)
	}
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return fmt.Errorf("Error: --json-schema is not valid JSON: %v", err)
	}
	if _, ok := v.([]any); ok {
		// Claude Code 2.1.358 (live, parity run oddcli/schema-not-object).
		return errors.New("Error: --json-schema must be a JSON object")
	}
	if reasons := schemaProblems(v, "data"); len(reasons) > 0 {
		return fmt.Errorf("Error: --json-schema is not a valid JSON Schema: %s", strings.Join(reasons, ", "))
	}
	if _, ok := v.(map[string]any); !ok {
		// true and false are schemas, but structured output needs an object.
		return fmt.Errorf("Error: --json-schema is not a valid JSON Schema: data must be object")
	}
	return nil
}

var schemaSimpleTypes = map[string]bool{"array": true, "boolean": true, "integer": true, "null": true, "number": true, "object": true, "string": true}

// schemaProblems lists what makes v an invalid JSON Schema (draft 7's
// meta-schema for the keywords structured output uses).
func schemaProblems(v any, path string) []string {
	obj, ok := v.(map[string]any)
	if !ok {
		if _, isBool := v.(bool); isBool {
			return nil
		}
		return []string{path + " must be object,boolean"}
	}
	var out []string
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		val, p := obj[k], path+"/"+k
		switch k {
		case "type":
			switch t := val.(type) {
			case string:
				if !schemaSimpleTypes[t] {
					out = append(out, p+" must be equal to one of the allowed values", p+" must be array", p+" must match a schema in anyOf")
				}
			case []any:
				for i, e := range t {
					if s, ok := e.(string); !ok || !schemaSimpleTypes[s] {
						out = append(out, p+" must be equal to one of the allowed values", fmt.Sprintf("%s/%d must be equal to one of the allowed values", p, i), p+" must match a schema in anyOf")
					}
				}
			default:
				out = append(out, p+" must be equal to one of the allowed values", p+" must be array", p+" must match a schema in anyOf")
			}
		case "properties", "patternProperties", "definitions", "$defs", "dependentSchemas":
			m, ok := val.(map[string]any)
			if !ok {
				out = append(out, p+" must be object")
				continue
			}
			names := make([]string, 0, len(m))
			for n := range m {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				out = append(out, schemaProblems(m[n], p+"/"+n)...)
			}
		case "items":
			if list, ok := val.([]any); ok {
				for i, e := range list {
					out = append(out, schemaProblems(e, fmt.Sprintf("%s/%d", p, i))...)
				}
				continue
			}
			out = append(out, schemaProblems(val, p)...)
		case "additionalProperties", "additionalItems", "contains", "propertyNames", "not", "if", "then", "else":
			out = append(out, schemaProblems(val, p)...)
		case "allOf", "anyOf", "oneOf":
			list, ok := val.([]any)
			if !ok {
				out = append(out, p+" must be array")
				continue
			}
			if len(list) == 0 {
				out = append(out, p+" must NOT have fewer than 1 items")
			}
			for i, e := range list {
				out = append(out, schemaProblems(e, fmt.Sprintf("%s/%d", p, i))...)
			}
		case "required":
			list, ok := val.([]any)
			if !ok {
				out = append(out, p+" must be array")
				continue
			}
			for i, e := range list {
				if _, ok := e.(string); !ok {
					out = append(out, fmt.Sprintf("%s/%d must be string", p, i))
				}
			}
		case "enum":
			if _, ok := val.([]any); !ok {
				out = append(out, p+" must be array")
			}
		case "minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties":
			if n, ok := val.(float64); !ok || n < 0 || n != float64(int64(n)) {
				out = append(out, p+" must be integer")
			}
		case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf":
			if _, ok := val.(float64); !ok {
				out = append(out, p+" must be number")
			}
		case "pattern", "format", "title", "description", "$ref", "$id", "$schema", "$comment":
			if _, ok := val.(string); !ok {
				out = append(out, p+" must be string")
			}
		case "uniqueItems":
			if _, ok := val.(bool); !ok {
				out = append(out, p+" must be boolean")
			}
		}
	}
	return out
}
