package tools

import (
	"bytes"
	"encoding/json"
)

// A tool may change the input the conversation keeps of its calls, as
// Claude Code records a call's input after the tool normalized it
// (2.1.358, live, parity scenario oddedit2 steps 20-27: Edit and Write
// drop the blanks that end the lines of new_string and content, and
// the call is kept that way).

var inputRecorders = map[string]func(json.RawMessage) json.RawMessage{}

// RegisterRecordedInput sets the function that gives the input kept of
// a call of the tool name (init time only).
func RegisterRecordedInput(name string, fn func(json.RawMessage) json.RawMessage) {
	inputRecorders[name] = fn
}

// RecordedInput is input as the conversation keeps it for the tool.
func RecordedInput(name string, input json.RawMessage) json.RawMessage {
	if fn := inputRecorders[name]; fn != nil {
		if out := fn(input); out != nil {
			return out
		}
	}
	return input
}

// RewriteStringField returns the JSON object input with the string
// member field replaced by change's result, the other members and
// their order as they were; input itself when it is no object, has no
// such string or change leaves it alone.
func RewriteStringField(input json.RawMessage, field string, change func(string) string) json.RawMessage {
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
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return input
		}
		if key == field {
			var s string
			if json.Unmarshal(val, &s) == nil {
				if t := change(s); t != s {
					var b bytes.Buffer
					enc := json.NewEncoder(&b)
					enc.SetEscapeHTML(false)
					if enc.Encode(t) != nil {
						return input
					}
					val, changed = bytes.TrimRight(b.Bytes(), "\n"), true
				}
			}
		}
		if n > 0 {
			out.WriteByte(',')
		}
		kb, _ := json.Marshal(key)
		out.Write(kb)
		out.WriteByte(':')
		out.Write(val)
	}
	if !changed {
		return input
	}
	out.WriteByte('}')
	return out.Bytes()
}
