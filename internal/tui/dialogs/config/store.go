package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FileName is the TUI settings file inside the sxh config directory.
const FileName = "tui.json"

// File is tui.json as read from disk: the top-level keys in file order
// with their raw values. Unknown keys are kept, so a write never loses
// what another version (or the user) put there.
type File struct {
	Path   string
	Exists bool
	// Err is why the file could not be used (unreadable or not a JSON
	// object). Values is empty then, and Set refuses to overwrite it.
	Err    error
	keys   []string
	values map[string]json.RawMessage
}

// Load reads path. A missing file is an empty File without an error.
func Load(path string) File {
	f := File{Path: path, values: map[string]json.RawMessage{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f
	}
	if err != nil {
		f.Err = err
		return f
	}
	f.Exists = true
	if len(bytes.TrimSpace(data)) == 0 {
		return f
	}
	keys, values, err := decodeObject(data)
	if err != nil {
		f.Err = fmt.Errorf("%s: %w", path, err)
		return f
	}
	f.keys, f.values = keys, values
	return f
}

// decodeObject reads a JSON object keeping the key order.
func decodeObject(data []byte) ([]string, map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, errors.New("not a JSON object")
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
	if dec.More() {
		return nil, nil, errors.New("unexpected data after the JSON object")
	}
	return keys, values, nil
}

// Keys lists the top-level keys in file order.
func (f File) Keys() []string { return append([]string(nil), f.keys...) }

// Raw returns a key's raw value (nil when absent).
func (f File) Raw(key string) json.RawMessage { return f.values[key] }

// String returns a string value ("" when absent or not a string).
func (f File) String(key string) string {
	var s string
	if raw, ok := f.values[key]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

// Bool returns a boolean value, or def when absent or not a boolean.
func (f File) Bool(key string, def bool) bool {
	raw, ok := f.values[key]
	if !ok {
		return def
	}
	var b bool
	if json.Unmarshal(raw, &b) != nil {
		return def
	}
	return b
}

// Set writes key=value into the file at path, keeping every other key and
// the key order. A nil value removes the key. The write is atomic: a
// temporary file in the same directory, then rename. A file that exists
// but does not parse is left alone and reported.
func Set(path, key string, value any) error {
	f := Load(path)
	if f.Err != nil {
		return fmt.Errorf("not writing %s: %w", FileName, f.Err)
	}
	if value == nil {
		if _, ok := f.values[key]; !ok {
			return nil
		}
		delete(f.values, key)
		for i, k := range f.keys {
			if k == key {
				f.keys = append(f.keys[:i], f.keys[i+1:]...)
				break
			}
		}
	} else {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if _, ok := f.values[key]; !ok {
			f.keys = append(f.keys, key)
		}
		f.values[key] = raw
	}
	return writeAtomic(path, f.encode())
}

// encode renders the object with two-space indentation in key order.
func (f File) encode() []byte {
	var b bytes.Buffer
	b.WriteString("{")
	for i, k := range f.keys {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n  ")
		name, _ := json.Marshal(k)
		b.Write(name)
		b.WriteString(": ")
		var v bytes.Buffer
		if json.Indent(&v, f.values[k], "  ", "  ") != nil {
			v.Reset()
			v.Write(f.values[k])
		}
		b.Write(v.Bytes())
	}
	if len(f.keys) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	return b.Bytes()
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func(err error) error {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return cleanup(err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return cleanup(err)
	}
	if err := tmp.Sync(); err != nil {
		return cleanup(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// Problem is one invalid entry of tui.json, with its location.
type Problem struct {
	Key     string // top-level key ("statusLine.command" for nested ones)
	Message string
}

// String renders `tui.json: key "motion": …`.
func (p Problem) String() string {
	return fmt.Sprintf("%s: key %q: %s", FileName, p.Key, p.Message)
}

// keySpec describes one known key.
type keySpec struct {
	kind   string   // "string" | "bool" | "enum" | "object"
	values []string // enum values
}

var knownKeys = map[string]keySpec{
	"theme":            {kind: "string"},
	"motion":           {kind: "enum", values: []string{"full", "reduced", "off"}},
	"clock":            {kind: "enum", values: []string{"12h", "24h"}},
	"spinnerVerbs":     {kind: "enum", values: []string{"whimsical", "plain"}},
	"showTurnDuration": {kind: "bool"},
	"screenReader":     {kind: "bool"},
	"autostart":        {kind: "bool"},
	"mouse":            {kind: "bool"},
	"title":            {kind: "bool"},
	"verbose":          {kind: "bool"},
	"footerStatus":     {kind: "bool"},
	"socket":           {kind: "string"},
	"statusLine":       {kind: "object"},
	// Claude Code's setting of the same name (TOOL-81).
	"askUserQuestionTimeout": {kind: "enum", values: []string{"never", "60s", "5m", "10m"}},
}

// KnownKeys lists the keys sxh reads, sorted.
func KnownKeys() []string {
	out := make([]string, 0, len(knownKeys))
	for k := range knownKeys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Validate reports unknown keys and values of the wrong type, in file
// order (requirement CFG-01: invalid keys are reported with their
// location). The statusLine object is checked by its own parser.
func Validate(f File) []Problem {
	var out []Problem
	for _, k := range f.keys {
		spec, ok := knownKeys[k]
		if !ok {
			out = append(out, Problem{Key: k, Message: "unknown key (ignored)"})
			continue
		}
		raw := bytes.TrimSpace(f.values[k])
		if string(raw) == "null" {
			continue
		}
		switch spec.kind {
		case "bool":
			var b bool
			if json.Unmarshal(raw, &b) != nil {
				out = append(out, Problem{Key: k, Message: "must be true or false"})
			}
		case "string", "enum":
			var s string
			if json.Unmarshal(raw, &s) != nil {
				out = append(out, Problem{Key: k, Message: "must be a string"})
				continue
			}
			if spec.kind == "enum" && !contains(spec.values, s) {
				out = append(out, Problem{Key: k, Message: fmt.Sprintf("%q is not one of %s", s, strings.Join(spec.values, ", "))})
			}
		case "object":
			if len(raw) == 0 || raw[0] != '{' {
				out = append(out, Problem{Key: k, Message: "must be an object"})
			}
		}
	}
	return out
}

func contains(vs []string, s string) bool {
	for _, v := range vs {
		if v == s {
			return true
		}
	}
	return false
}
