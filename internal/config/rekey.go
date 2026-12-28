package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// Key spelling of the daemon's settings.
//
// The Go configuration types carry the snake_case names of the
// config.json of sxh up to 0.1.27 ("base_url", "lease_ttl"). Settings
// files are written as Claude Code writes its own: camelCase ("baseUrl",
// "leaseTtl"). The functions here translate between the two by walking a
// JSON document beside the Go type it will be decoded into, so the names
// of map entries (provider names, server names, header names, tokens)
// are never touched. Reading accepts both spellings; writing produces
// camelCase.

var errNotObject = errors.New("not a JSON object")

// CamelKey is the settings-file spelling of a configuration key:
// "base_url" gives "baseUrl". A key without underscores is unchanged.
func CamelKey(tag string) string {
	if !strings.Contains(tag, "_") {
		return tag
	}
	var b strings.Builder
	up := false
	for i, r := range tag {
		switch {
		case r == '_' && i > 0:
			up = true
		case up:
			b.WriteString(strings.ToUpper(string(r)))
			up = false
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

type fieldInfo struct {
	tag string
	typ reflect.Type
}

// structFields lists the JSON fields of a struct type, embedded structs
// flattened as encoding/json does.
func structFields(t reflect.Type) []fieldInfo {
	var out []fieldInfo
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				out = append(out, structFields(ft)...)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out = append(out, fieldInfo{tag: name, typ: f.Type})
	}
	return out
}

var unmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

// opaque reports whether a type reads its JSON itself, so its keys are
// not ours to rename (durations, hook lists).
func opaque(t reflect.Type) bool {
	return t.Implements(unmarshalerType) || reflect.PointerTo(t).Implements(unmarshalerType)
}

// rekeyMode selects what rekey writes.
type rekeyMode int

const (
	// toTags writes the Go JSON tags (for decoding) and refuses keys the
	// type does not have.
	toTags rekeyMode = iota
	// toCamel writes the settings-file spelling and keeps unknown keys.
	toCamel
)

// rekey rewrites the object keys of raw, a JSON value that decodes into
// t. path names the value in error messages ("daemon.http").
func rekey(raw json.RawMessage, t reflect.Type, path string, mode rekeyMode) (json.RawMessage, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || opaque(t) {
		return raw, nil
	}
	switch t.Kind() {
	case reflect.Struct:
		if trimmed[0] != '{' {
			if mode == toTags && !bytes.Equal(trimmed, []byte("null")) {
				return nil, fmt.Errorf("%s: must be an object", path)
			}
			return raw, nil
		}
		keys, values, err := orderedObject(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		fields := structFields(t)
		find := func(k string) *fieldInfo {
			for i := range fields {
				if fields[i].tag == k || CamelKey(fields[i].tag) == k {
					return &fields[i]
				}
			}
			return nil
		}
		outKeys := make([]string, 0, len(keys))
		outVals := map[string]json.RawMessage{}
		for _, k := range keys {
			f := find(k)
			child := joinPath(path, k)
			if f == nil {
				if mode == toTags {
					return nil, fmt.Errorf("%s: unknown key%s", child, suggestion(k, fields))
				}
				outKeys = append(outKeys, k)
				outVals[k] = values[k]
				continue
			}
			v, err := rekey(values[k], f.typ, child, mode)
			if err != nil {
				return nil, err
			}
			name := f.tag
			if mode == toCamel {
				name = CamelKey(f.tag)
			}
			if _, dup := outVals[name]; dup {
				if mode == toTags {
					return nil, fmt.Errorf("%s: set twice (as %q and under its other spelling)", child, k)
				}
				continue
			}
			outKeys = append(outKeys, name)
			outVals[name] = v
		}
		return encodeObject(outKeys, outVals), nil
	case reflect.Map:
		if trimmed[0] != '{' {
			return raw, nil
		}
		keys, values, err := orderedObject(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, k := range keys {
			v, err := rekey(values[k], t.Elem(), joinPath(path, k), mode)
			if err != nil {
				return nil, err
			}
			values[k] = v
		}
		return encodeObject(keys, values), nil
	case reflect.Slice, reflect.Array:
		if trimmed[0] != '[' {
			return raw, nil
		}
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for i := range items {
			v, err := rekey(items[i], t.Elem(), fmt.Sprintf("%s[%d]", path, i), mode)
			if err != nil {
				return nil, err
			}
			items[i] = v
		}
		b, err := json.Marshal(items)
		if err != nil {
			return nil, err
		}
		return b, nil
	}
	return raw, nil
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// suggestion is " (did you mean "listen"?)" for a key one edit away from
// a known one, else the list of known keys when it is short.
func suggestion(key string, fields []fieldInfo) string {
	names := make([]string, 0, len(fields))
	for _, f := range fields {
		names = append(names, CamelKey(f.tag))
	}
	sort.Strings(names)
	low := strings.ToLower(key)
	for _, n := range names {
		if strings.ToLower(n) == low || editDistance(strings.ToLower(n), low) <= 2 && len(key) > 3 {
			return fmt.Sprintf(" (did you mean %q?)", n)
		}
	}
	if len(names) > 0 && len(names) <= 12 {
		return " (known keys: " + strings.Join(names, ", ") + ")"
	}
	return ""
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// decodeInto decodes raw over dst (a pointer), accepting camelCase and
// snake_case keys and refusing unknown ones. Values already in dst stay
// when raw leaves their key out.
func decodeInto(raw json.RawMessage, dst any, path string) error {
	tagged, err := rekey(raw, reflect.TypeOf(dst), path, toTags)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(tagged))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) && te.Field != "" {
			// "sandbox.enabled: must be true or false, not a string"
			// instead of the decoder's words about Go types.
			return fmt.Errorf("%s.%s: must be %s, not %s", path, te.Field, kindWords(te.Type), jsonWords(te.Value))
		}
		return fmt.Errorf("%s: %s", path, strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

// kindWords names what a setting of Go type t takes, for a person.
func kindWords(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Bool:
		return "true or false"
	case reflect.String:
		return "a string"
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.Map, reflect.Struct:
		return "an object"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "a number"
	}
	return "a " + t.String()
}

// jsonWords names the kind of JSON value the decoder met.
func jsonWords(v string) string {
	switch v {
	case "array":
		return "a list"
	case "object":
		return "an object"
	case "bool":
		return "true or false"
	case "string", "number":
		return "a " + v
	}
	return v
}
