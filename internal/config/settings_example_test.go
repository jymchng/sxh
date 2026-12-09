package config_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/settings"
)

// The settings example users copy (docs/settings.example.jsonc, with a
// comment on every key, and examples/settings.json, the same content as
// plain JSON) must load with sxh's own loaders and use no key sxh does
// not know, so it cannot drift from the code.

var (
	exampleJSONC = filepath.Join("..", "..", "docs", "settings.example.jsonc")
	exampleJSON  = filepath.Join("..", "..", "examples", "settings.json")
)

// stripComments removes // and /* */ comments outside JSON strings.
func stripComments(data []byte) []byte {
	var out bytes.Buffer
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			out.WriteByte(c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out.WriteByte('\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return out.Bytes()
			}
			i += end + 3
		default:
			out.WriteByte(c)
		}
	}
	return out.Bytes()
}

func decodeExample(t *testing.T, name string, data []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("%s: not valid JSON: %v", name, err)
	}
	if dec.More() {
		t.Fatalf("%s: text after the JSON object", name)
	}
	return doc
}

// dropped lists the members of want that got lost in got (the settings
// loader removes the unknown members of the objects it knows).
func dropped(path string, want, got any, out *[]string) {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			*out = append(*out, path+" (changed type)")
			return
		}
		for k, v := range w {
			p := k
			if path != "" {
				p = path + "." + k
			}
			gv, has := g[k]
			if !has {
				*out = append(*out, p)
				continue
			}
			dropped(p, v, gv, out)
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			*out = append(*out, path+" (list changed)")
			return
		}
		for i := range w {
			dropped(path+"[]", w[i], g[i], out)
		}
	}
}

// registered checks the members of obj (at the dotted path) against the
// registered key names: when the registry names members of the object,
// each member must be one of them. A segment "<...>" matches any member.
func registered(path string, obj map[string]any, names [][]string, out *[]string) {
	var segs []string
	if path != "" {
		segs = strings.Split(path, ".")
	}
	match := func(name []string, n int) bool {
		if len(name) <= n {
			return false
		}
		for i := 0; i < n; i++ {
			if name[i] != segs[i] && !strings.HasPrefix(name[i], "<") {
				return false
			}
		}
		return true
	}
	children := map[string]bool{}
	wildcard := false
	for _, name := range names {
		if match(name, len(segs)) {
			child := name[len(segs)]
			children[child] = true
			wildcard = wildcard || strings.HasPrefix(child, "<")
		}
	}
	for k, v := range obj {
		p := k
		if path != "" {
			p = path + "." + k
		}
		if len(children) > 0 && !children[k] && !wildcard {
			*out = append(*out, p)
			continue
		}
		if m, ok := v.(map[string]any); ok && len(children) > 0 {
			registered(p, m, names, out)
		}
	}
}

func TestSettingsExample(t *testing.T) {
	commented, err := os.ReadFile(exampleJSONC)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(exampleJSON)
	if err != nil {
		t.Fatal(err)
	}

	// The two files hold the same settings.
	fromJSONC := decodeExample(t, exampleJSONC, stripComments(commented))
	fromJSON := decodeExample(t, exampleJSON, plain)
	if !reflect.DeepEqual(fromJSONC, fromJSON) {
		var a, b []string
		dropped("", fromJSONC, fromJSON, &a)
		dropped("", fromJSON, fromJSONC, &b)
		t.Fatalf("%s and %s differ: only in the .jsonc: %v; only in the .json: %v", exampleJSONC, exampleJSON, a, b)
	}

	// Every top-level key is one sxh registers.
	known := map[string]bool{}
	for _, k := range settings.TopLevelKeys() {
		known[k] = true
	}
	var unknown []string
	for k := range fromJSON {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		t.Errorf("%s: unknown top-level keys: %s", exampleJSON, strings.Join(unknown, ", "))
	}

	// A member of an object whose members sxh registers (permissions,
	// sandbox.network, statusLine, ...) is one of them: some of those
	// objects keep unknown members silently.
	var names [][]string
	for _, n := range settings.KeyNames() {
		names = append(names, strings.Split(n, "."))
	}
	var stray []string
	registered("", fromJSON, names, &stray)
	sort.Strings(stray)
	if len(stray) > 0 {
		t.Errorf("%s: keys sxh does not register: %s", exampleJSON, strings.Join(stray, ", "))
	}

	// The session settings loader accepts the file as a user file with no
	// warning, note or dropped member.
	f := settings.Parse(settings.ScopeUser, exampleJSON, plain)
	for _, d := range f.Diagnostics {
		t.Errorf("settings: %s", d.String())
	}
	if f.Rejected {
		t.Fatalf("settings: %s is rejected", exampleJSON)
	}
	var lost []string
	dropped("", fromJSON, f.Tree, &lost)
	sort.Strings(lost)
	if len(lost) > 0 {
		t.Errorf("settings: unknown keys dropped by the loader: %s", strings.Join(lost, ", "))
	}

	// The daemon's loader (strict: unknown keys under daemon, providers
	// and sandbox are errors) accepts it too.
	if _, err := config.Load(exampleJSON, nil); err != nil {
		t.Errorf("daemon: %v", err)
	}
}
