package extmodule

import (
	"bytes"
	"encoding/json"
	"regexp"
)

// Claude Code 2.1.358 gives an MCP tool the value its schema names when
// the model wrote it as a string (live, capture
// cc-2.1.358/extensions-runtime, cases mc2 to mc4, a loaded tool and a
// not-loaded one alike). Only the properties of the input itself are
// looked at, never what is inside an object or a list:
//
//	number   "1.5", "-3"       -> 1.5, -3   (not "1e3", " 4 ", "")
//	integer  "7"               -> 7         (not "7.5")
//	boolean  "true", "false"   -> true, false (not "False")
//	array    "[1,2]"           -> [1,2]
//	object   "{\"k\":1}"       -> {"k":1}
//	no type  "9"               -> 9
//
// A property whose type is a list of types, a string for a string, and a
// value that is not a string stay as they are.
var (
	coerceNumber  = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	coerceInteger = regexp.MustCompile(`^-?\d+$`)
)

// coerceMCPInput returns input with those strings replaced; input itself
// when nothing changes or it is not an object.
func coerceMCPInput(schema, input json.RawMessage) json.RawMessage {
	var sch struct {
		Properties map[string]struct {
			Type json.RawMessage `json:"type"`
		} `json:"properties"`
	}
	if json.Unmarshal(schema, &sch) != nil || len(sch.Properties) == 0 {
		return input
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return input
	}
	var out bytes.Buffer
	out.WriteByte('{')
	changed := false
	for n := 0; dec.More(); n++ {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return input
		}
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return input
		}
		if prop, known := sch.Properties[key]; known {
			if v, ok := coerceValue(prop.Type, raw); ok {
				raw, changed = v, true
			}
		}
		if n > 0 {
			out.WriteByte(',')
		}
		k, _ := json.Marshal(key)
		out.Write(k)
		out.WriteByte(':')
		out.Write(raw)
	}
	if !changed {
		return input
	}
	out.WriteByte('}')
	return out.Bytes()
}

func coerceValue(typ, raw json.RawMessage) (json.RawMessage, bool) {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return nil, false
	}
	t := ""
	if len(typ) > 0 && json.Unmarshal(typ, &t) != nil {
		return nil, false // a list of types
	}
	switch t {
	case "number", "":
		if coerceNumber.MatchString(s) && json.Valid([]byte(s)) {
			return json.RawMessage(s), true
		}
	case "integer":
		if coerceInteger.MatchString(s) && json.Valid([]byte(s)) {
			return json.RawMessage(s), true
		}
	case "boolean":
		if s == "true" || s == "false" {
			return json.RawMessage(s), true
		}
	case "array", "object":
		open := map[string]byte{"array": '[', "object": '{'}[t]
		trimmed := bytes.TrimSpace([]byte(s))
		if len(trimmed) > 0 && trimmed[0] == open && json.Valid(trimmed) {
			return json.RawMessage(trimmed), true
		}
	}
	return nil, false
}
