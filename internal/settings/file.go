package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Diagnostic severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Diagnostic is one problem found in a settings file.
type Diagnostic struct {
	Scope Scope  `json:"scope"`
	File  string `json:"file"`
	// Line and Column are 1-based; 0 when the problem has no position
	// (an unreadable file).
	Line   int `json:"line,omitempty"`
	Column int `json:"column,omitempty"`
	// Key is the dotted key the problem is about ("permissions.allow[2]"),
	// empty for a syntax error.
	Key      string `json:"key,omitempty"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

func (d Diagnostic) String() string {
	loc := d.File
	if d.Line > 0 {
		loc += ":" + strconv.Itoa(d.Line) + ":" + strconv.Itoa(d.Column)
	}
	if d.Key != "" {
		return fmt.Sprintf("%s: %s: %s", loc, d.Key, d.Message)
	}
	return fmt.Sprintf("%s: %s", loc, d.Message)
}

// File is one settings file as loaded.
type File struct {
	Scope Scope
	Path  string
	// Exists is false for a missing file (which is not a problem).
	Exists bool
	// Values holds the valid keys: string, bool, int64, []string,
	// map[string]string or json.RawMessage (objects) by key name.
	Values map[string]any
	// Invalid lists the keys whose value was rejected; Stale those among
	// them (or every key, after a syntax error) that still carry the
	// value of the last valid version of the file.
	Invalid map[string]bool
	Stale   map[string]bool
	// SyntaxError reports that the file is not a JSON object.
	SyntaxError bool
	Diagnostics []Diagnostic
	// Profile is the profile name of a ScopeProfile file, ProfileScope
	// where it lives (ScopeUser or ScopeProject) and Description its
	// "description" key.
	Profile      string
	ProfileScope Scope
	Description  string

	data []byte
}

// HasErrors reports whether the file has error diagnostics.
func (f *File) HasErrors() bool {
	for _, d := range f.Diagnostics {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// position converts a byte offset into a 1-based line and column.
func position(data []byte, off int64) (line, col int) {
	if off < 0 {
		off = 0
	}
	if off > int64(len(data)) {
		off = int64(len(data))
	}
	line, col = 1, 1
	for _, c := range data[:off] {
		if c == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

// locate records the byte offset of every value of a JSON document by
// dotted path ("permissions.allow", "permissions.allow[2]", "env.FOO").
func locate(data []byte) map[string]int64 {
	out := map[string]int64{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	skip := func() int64 {
		off := dec.InputOffset()
		for off < int64(len(data)) && strings.IndexByte(" \t\r\n,:", data[off]) >= 0 {
			off++
		}
		return off
	}
	var walk func(path string, depth int) error
	walk = func(path string, depth int) error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		d, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch d {
		case '{':
			for dec.More() {
				keyOff := skip()
				kt, err := dec.Token()
				if err != nil {
					return err
				}
				name, _ := kt.(string)
				p := name
				if path != "" {
					p = path + "." + name
				}
				out[p] = keyOff
				if err := walk(p, depth+1); err != nil {
					return err
				}
			}
		case '[':
			for i := 0; dec.More(); i++ {
				p := path + "[" + strconv.Itoa(i) + "]"
				out[p] = skip()
				if err := walk(p, depth+1); err != nil {
					return err
				}
			}
		}
		_, err = dec.Token() // closing delimiter
		return err
	}
	_ = walk("", 0)
	return out
}

// Parse reads the bytes of one settings file. It never fails: problems
// are diagnostics, and a key with an invalid value is left out of Values.
func Parse(scope Scope, path string, data []byte) *File {
	return parseAs(scope, scope, path, data)
}

// parseAs parses a file of the given scope whose values are honoured as
// those of scope "as" (a project profile is restricted like the project
// scope, a user profile like the user scope).
func parseAs(scope, as Scope, path string, data []byte) *File {
	f := &File{Scope: scope, Path: path, Exists: true, Values: map[string]any{}, Invalid: map[string]bool{}, Stale: map[string]bool{}, data: data}
	diag := func(off int64, key, severity, msg string) {
		d := Diagnostic{Scope: scope, File: path, Key: key, Severity: severity, Message: msg}
		if off >= 0 {
			d.Line, d.Column = position(data, off)
		}
		f.Diagnostics = append(f.Diagnostics, d)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return f // an empty file is an empty object
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		f.SyntaxError = true
		off := int64(-1)
		msg := err.Error()
		var se *json.SyntaxError
		var te *json.UnmarshalTypeError
		switch {
		case errors.As(err, &se):
			off, msg = se.Offset-1, "invalid JSON: "+se.Error()
		case errors.As(err, &te):
			off, msg = te.Offset-1, "the file must contain a JSON object"
		case errors.Is(err, io.ErrUnexpectedEOF):
			off, msg = int64(len(data)), "invalid JSON: unexpected end of file"
		}
		if off < 0 {
			off = 0
		}
		diag(off, "", SeverityError, msg)
		return f
	}
	if top == nil {
		f.SyntaxError = true
		diag(0, "", SeverityError, "the file must contain a JSON object")
		return f
	}
	offsets := locate(data)
	at := func(key string) int64 {
		if off, ok := offsets[key]; ok {
			return off
		}
		return 0
	}
	apply := func(name string, raw json.RawMessage) {
		k := keyIndex[name]
		v, bad, err := decodeValue(k, raw)
		if err != nil {
			f.Invalid[name] = true
			diag(at(name), name, SeverityError, err.Error())
			return
		}
		idx := make([]int, 0, len(bad))
		for i := range bad {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		for _, i := range idx {
			item := name + "[" + strconv.Itoa(i) + "]"
			diag(at(item), item, SeverityError, bad[i]+" (this entry is ignored)")
		}
		msg := scopeRestriction(as, name, v)
		if msg == "" && scope != as {
			msg = scopeRestriction(scope, name, v)
		}
		if msg != "" {
			diag(at(name), name, SeverityWarning, msg)
			return
		}
		f.Values[name] = v
	}
	names := make([]string, 0, len(top))
	for name := range top {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return at(names[i]) < at(names[j]) })
	for _, name := range names {
		raw := top[name]
		if name == "permissions" || name == "autoMode" {
			var sub map[string]json.RawMessage
			if err := json.Unmarshal(raw, &sub); err != nil || sub == nil {
				for _, k := range keys {
					if strings.HasPrefix(k.Name, name+".") {
						f.Invalid[k.Name] = true
					}
				}
				diag(at(name), name, SeverityError, "must be an object")
				continue
			}
			subNames := make([]string, 0, len(sub))
			for sn := range sub {
				subNames = append(subNames, sn)
			}
			sort.Slice(subNames, func(i, j int) bool { return at(name+"."+subNames[i]) < at(name+"."+subNames[j]) })
			for _, sn := range subNames {
				full := name + "." + sn
				if _, ok := keyIndex[full]; !ok {
					diag(at(full), full, SeverityWarning, "unknown key (kept in the file, not used by sxh)")
					continue
				}
				apply(full, sub[sn])
			}
			continue
		}
		if name == "$schema" {
			continue
		}
		if name == "description" && scope == ScopeProfile {
			if json.Unmarshal(raw, &f.Description) != nil || len(f.Description) > 512 {
				f.Description = ""
				diag(at(name), name, SeverityError, "must be a string of at most 512 characters")
			}
			continue
		}
		if _, ok := keyIndex[name]; !ok {
			diag(at(name), name, SeverityWarning, "unknown key (kept in the file, not used by sxh)")
			continue
		}
		apply(name, raw)
	}
	return f
}

// scopeRestriction returns why a valid value is not honoured in a scope
// ("" when it is).
func scopeRestriction(scope Scope, key string, v any) string {
	if key == KeyDefaultMode && v == "bypassPermissions" && (scope == ScopeProject || scope == ScopeLocal) {
		return "bypassPermissions as the default mode is only honoured in the user and managed scopes, user profiles and session settings (ignored here)"
	}
	if key == KeyHooks && (scope == ScopeProfile || scope == ScopeFlag) {
		return "hooks of a profile or of session settings are not run yet (ignored here)"
	}
	if key == KeyDefaultProf && scope != ScopeUser && scope != ScopeManaged {
		return "defaultProfile is only honoured in the user and managed scopes (ignored here)"
	}
	return ""
}

// Data returns the file's bytes as read (nil when missing or unreadable).
func (f *File) Data() []byte { return f.data }

// missingFile is the File of a path that does not exist.
func missingFile(scope Scope, path string) *File {
	return &File{Scope: scope, Path: path, Values: map[string]any{}, Invalid: map[string]bool{}, Stale: map[string]bool{}}
}

// unreadableFile is the File of a path that exists but cannot be read.
func unreadableFile(scope Scope, path string, err error) *File {
	f := missingFile(scope, path)
	f.Exists, f.SyntaxError = true, true
	f.Diagnostics = []Diagnostic{{Scope: scope, File: path, Severity: SeverityError, Message: unreadableMessage(err)}}
	return f
}

func unreadableMessage(err error) string { return "cannot read the file: " + err.Error() }
