package anthropic

import (
	"bytes"
	"encoding/json"
)

// maxInputDepth is how deep the objects and arrays of one member of a
// tool call's input may nest and still be replayed as they are: Claude
// Code 2.1.353 sends a member with 121 levels unchanged and one with
// 122 as a string (probes of 2026-12-21, capture
// cc-2.1.353/deep-tool-input).
const maxInputDepth = 121

// deepInput is a tool_use input as Claude Code 2.1.353 replays it when
// it nests very deeply (D353-26: "Every later message failed with an
// API error after a tool call with very deeply nested input"): each
// top-level member that nests deeper than maxInputDepth goes out as a
// string holding its JSON text, the other members as they are. 2.1.352
// and sxh sent the input unchanged, and the API refused every request
// that held it.
func deepInput(input json.RawMessage) json.RawMessage {
	if jsonDepth(input) <= maxInputDepth+1 {
		return input
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return input
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	write := func(v any) bool {
		if enc.Encode(v) != nil {
			return false
		}
		out.Truncate(out.Len() - 1) // Encode's new line
		return true
	}
	out.WriteByte('{')
	for n := 0; dec.More(); n++ {
		t, err := dec.Token()
		key, ok := t.(string)
		var val json.RawMessage
		if err != nil || !ok || dec.Decode(&val) != nil {
			return input
		}
		if n > 0 {
			out.WriteByte(',')
		}
		if !write(key) {
			return input
		}
		out.WriteByte(':')
		if jsonDepth(val) <= maxInputDepth {
			out.Write(val)
			continue
		}
		var text bytes.Buffer
		if json.Compact(&text, val) != nil || !write(text.String()) {
			return input
		}
	}
	out.WriteByte('}')
	return out.Bytes()
}

// jsonDepth is the deepest nesting of objects and arrays in a JSON text
// (0 for a scalar).
func jsonDepth(raw []byte) int {
	depth, deepest := 0, 0
	inString, escaped := false, false
	for _, c := range raw {
		switch {
		case escaped:
			escaped = false
		case inString:
			switch c {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			if depth++; depth > deepest {
				deepest = depth
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return deepest
}
