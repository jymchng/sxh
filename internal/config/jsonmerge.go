package config

import (
	"bytes"
	"encoding/json"
)

// Merging of settings documents, with the rules Claude Code applies to
// its settings sources: objects merge key by key (recursively), arrays
// are concatenated without repeating an element, and any other value of
// the higher source replaces the lower one.

// MergeJSON merges the JSON value high over low. Both must be valid JSON
// (an empty value counts as absent).
func MergeJSON(low, high json.RawMessage) json.RawMessage {
	low, high = bytes.TrimSpace(low), bytes.TrimSpace(high)
	if len(high) == 0 {
		return low
	}
	if len(low) == 0 {
		return high
	}
	switch {
	case low[0] == '{' && high[0] == '{':
		lk, lv, lerr := orderedObject(low)
		hk, hv, herr := orderedObject(high)
		if lerr != nil || herr != nil {
			return high
		}
		keys := append([]string(nil), lk...)
		for _, k := range hk {
			if cur, ok := lv[k]; ok {
				lv[k] = MergeJSON(cur, hv[k])
				continue
			}
			keys = append(keys, k)
			lv[k] = hv[k]
		}
		return encodeObject(keys, lv)
	case low[0] == '[' && high[0] == '[':
		var la, ha []json.RawMessage
		if json.Unmarshal(low, &la) != nil || json.Unmarshal(high, &ha) != nil {
			return high
		}
		seen := map[string]bool{}
		out := make([]json.RawMessage, 0, len(la)+len(ha))
		for _, it := range append(la, ha...) {
			key := compactJSON(it)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, it)
		}
		b, err := json.Marshal(out)
		if err != nil {
			return high
		}
		return b
	}
	return high
}

func compactJSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return string(raw)
	}
	return buf.String()
}

// orderedObject decodes a JSON object keeping the order of its keys.
func orderedObject(data []byte) ([]string, map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, errNotObject
	}
	var keys []string
	values := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, _ := tok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, nil, err
		}
		if _, dup := values[key]; !dup {
			keys = append(keys, key)
		}
		values[key] = raw
	}
	if _, err := dec.Token(); err != nil {
		return nil, nil, err
	}
	return keys, values, nil
}

// encodeObject writes a JSON object with its keys in the given order.
func encodeObject(keys []string, values map[string]json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	buf.WriteByte('{')
	n := 0
	for _, k := range keys {
		v, ok := values[k]
		if !ok || len(bytes.TrimSpace(v)) == 0 {
			continue
		}
		if n > 0 {
			buf.WriteByte(',')
		}
		n++
		kb, _ := json.Marshal(k)
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(bytes.TrimSpace(v))
	}
	buf.WriteByte('}')
	return buf.Bytes()
}

// IndentJSON renders a JSON value with two-space indentation and a final
// newline, the form sxh writes its settings files in.
func IndentJSON(raw json.RawMessage) []byte {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return append(append([]byte(nil), raw...), '\n')
	}
	buf.WriteByte('\n')
	return buf.Bytes()
}
