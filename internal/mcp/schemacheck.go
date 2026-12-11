package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// APISchemaIssue checks a tool's inputSchema as Claude Code 2.1.341 does
// before giving the tool to the model: against the JSON Schema draft
// 2020-12 meta-schema, as ajv reports its first error ("schema/
// properties/x must be object,boolean", "schema/properties/x/type must
// be equal to one of the allowed values", "schema/properties/x/required
// must be array"; checked live, captures/cc-2.1.341/slash-mz/cc-bad-*).
// A tool whose schema fails is left out; the server's other tools stay.
// "" means the schema passes. The vocabularies are walked in the
// meta-schema's order (core, applicator, unevaluated, validation,
// meta-data, format, content), a schema's keys in the data's order.
func APISchemaIssue(raw json.RawMessage) string {
	v, err := parseOrdered(raw)
	if err != nil {
		return ""
	}
	return checkMeta(v, "schema")
}

// ordered is a JSON object that keeps its keys' order.
type ordered struct {
	keys []string
	vals map[string]any
}

func parseOrdered(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return parseValue(dec)
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := &ordered{vals: map[string]any{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				if _, dup := o.vals[k]; !dup {
					o.keys = append(o.keys, k)
				}
				o.vals[k] = v
			}
			_, err := dec.Token()
			return o, err
		case '[':
			var a []any
			for dec.More() {
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
			if a == nil {
				a = []any{}
			}
			_, err := dec.Token()
			return a, err
		}
	case json.Number:
		f, _ := t.Float64()
		return f, nil
	}
	return tok, nil
}

var simpleTypes = map[string]bool{"array": true, "boolean": true, "integer": true, "null": true, "number": true, "object": true, "string": true}

// checkMeta is the meta-schema ($dynamicRef "#meta") on v at path p.
func checkMeta(v any, p string) string {
	if _, ok := v.(bool); ok {
		return ""
	}
	o, ok := v.(*ordered)
	if !ok {
		return p + " must be object,boolean"
	}
	at := func(k string) string { return p + "/" + k }
	get := func(k string) (any, bool) { x, ok := o.vals[k]; return x, ok }
	type rule struct {
		key   string
		check func(x any, path string) string
	}
	vocabularies := [][]rule{
		{ // core
			{"$id", isString}, {"$schema", isString}, {"$ref", isString}, {"$anchor", isString},
			{"$dynamicRef", isString}, {"$dynamicAnchor", isString}, {"$vocabulary", vocabulary},
			{"$comment", isString}, {"$defs", schemaMap},
		},
		{ // applicator
			{"prefixItems", schemaArray}, {"items", checkMeta}, {"contains", checkMeta},
			{"additionalProperties", checkMeta}, {"properties", schemaMap}, {"patternProperties", schemaMap},
			{"dependentSchemas", schemaMap}, {"propertyNames", checkMeta}, {"if", checkMeta},
			{"then", checkMeta}, {"else", checkMeta}, {"allOf", schemaArray}, {"anyOf", schemaArray},
			{"oneOf", schemaArray}, {"not", checkMeta},
		},
		{ // unevaluated
			{"unevaluatedItems", checkMeta}, {"unevaluatedProperties", checkMeta},
		},
		{ // validation
			{"type", typeValue}, {"enum", isArray}, {"multipleOf", positive},
			{"maximum", isNumber}, {"exclusiveMaximum", isNumber}, {"minimum", isNumber}, {"exclusiveMinimum", isNumber},
			{"maxLength", nonNegInt}, {"minLength", nonNegInt}, {"pattern", isString},
			{"maxItems", nonNegInt}, {"minItems", nonNegInt}, {"uniqueItems", isBool},
			{"maxContains", nonNegInt}, {"minContains", nonNegInt},
			{"maxProperties", nonNegInt}, {"minProperties", nonNegInt},
			{"required", stringArray}, {"dependentRequired", stringArrayMap},
		},
		{ // meta-data
			{"title", isString}, {"description", isString}, {"deprecated", isBool},
			{"readOnly", isBool}, {"writeOnly", isBool}, {"examples", isArray},
		},
		{{"format", isString}},
		{{"contentEncoding", isString}, {"contentMediaType", isString}, {"contentSchema", checkMeta}},
		{ // the meta-schema's own keys (draft 2019-09 compatibility)
			{"definitions", schemaMap}, {"dependencies", dependencies}, {"$recursiveRef", isString},
		},
	}
	for _, vocab := range vocabularies {
		for _, r := range vocab {
			if x, ok := get(r.key); ok {
				if msg := r.check(x, at(r.key)); msg != "" {
					return msg
				}
			}
		}
	}
	return ""
}

func isString(x any, p string) string {
	if _, ok := x.(string); !ok {
		return p + " must be string"
	}
	return ""
}

func isBool(x any, p string) string {
	if _, ok := x.(bool); !ok {
		return p + " must be boolean"
	}
	return ""
}

func isArray(x any, p string) string {
	if _, ok := x.([]any); !ok {
		return p + " must be array"
	}
	return ""
}

func isNumber(x any, p string) string {
	if _, ok := x.(float64); !ok {
		return p + " must be number"
	}
	return ""
}

func positive(x any, p string) string {
	if msg := isNumber(x, p); msg != "" {
		return msg
	}
	if x.(float64) <= 0 {
		return p + " must be > 0"
	}
	return ""
}

func nonNegInt(x any, p string) string {
	f, ok := x.(float64)
	if !ok || f != math.Trunc(f) {
		return p + " must be integer"
	}
	if f < 0 {
		return p + " must be >= 0"
	}
	return ""
}

// typeValue is anyOf [simpleTypes, array of simpleTypes]: ajv's first
// error is the first branch's, whatever the value.
func typeValue(x any, p string) string {
	switch t := x.(type) {
	case string:
		if simpleTypes[t] {
			return ""
		}
	case []any:
		ok := len(t) > 0
		seen := map[string]bool{}
		for _, e := range t {
			s, isStr := e.(string)
			if !isStr || !simpleTypes[s] || seen[s] {
				ok = false
			}
			seen[s] = true
		}
		if ok {
			return ""
		}
	}
	return p + " must be equal to one of the allowed values"
}

func vocabulary(x any, p string) string {
	o, ok := x.(*ordered)
	if !ok {
		return p + " must be object"
	}
	for _, k := range o.keys {
		if msg := isBool(o.vals[k], p+"/"+pointerEscape(k)); msg != "" {
			return msg
		}
	}
	return ""
}

func schemaMap(x any, p string) string {
	o, ok := x.(*ordered)
	if !ok {
		return p + " must be object"
	}
	for _, k := range o.keys {
		if msg := checkMeta(o.vals[k], p+"/"+pointerEscape(k)); msg != "" {
			return msg
		}
	}
	return ""
}

func schemaArray(x any, p string) string {
	a, ok := x.([]any)
	if !ok {
		return p + " must be array"
	}
	if len(a) == 0 {
		return p + " must NOT have fewer than 1 items"
	}
	for i, e := range a {
		if msg := checkMeta(e, p+"/"+strconv.Itoa(i)); msg != "" {
			return msg
		}
	}
	return ""
}

// stringArray is the meta-schema's stringArray: unique strings. ajv
// looks for duplicates from the end ("items ## 1 and 0 are identical").
func stringArray(x any, p string) string {
	a, ok := x.([]any)
	if !ok {
		return p + " must be array"
	}
	for i, e := range a {
		if msg := isString(e, p+"/"+strconv.Itoa(i)); msg != "" {
			return msg
		}
	}
	at := map[string]int{}
	for i := len(a) - 1; i >= 0; i-- {
		s := a[i].(string)
		if j, dup := at[s]; dup {
			return fmt.Sprintf("%s must NOT have duplicate items (items ## %d and %d are identical)", p, j, i)
		}
		at[s] = i
	}
	return ""
}

func stringArrayMap(x any, p string) string {
	o, ok := x.(*ordered)
	if !ok {
		return p + " must be object"
	}
	for _, k := range o.keys {
		if msg := stringArray(o.vals[k], p+"/"+pointerEscape(k)); msg != "" {
			return msg
		}
	}
	return ""
}

// dependencies: each value anyOf [schema, stringArray]; the first
// branch's error is ajv's first.
func dependencies(x any, p string) string {
	o, ok := x.(*ordered)
	if !ok {
		return p + " must be object"
	}
	for _, k := range o.keys {
		kp := p + "/" + pointerEscape(k)
		msg := checkMeta(o.vals[k], kp)
		if msg != "" && stringArray(o.vals[k], kp) != "" {
			return msg
		}
	}
	return ""
}

// pointerEscape is a JSON Pointer token (RFC 6901).
func pointerEscape(k string) string {
	b := make([]byte, 0, len(k))
	for i := 0; i < len(k); i++ {
		switch k[i] {
		case '~':
			b = append(b, '~', '0')
		case '/':
			b = append(b, '~', '1')
		default:
			b = append(b, k[i])
		}
	}
	return string(b)
}
