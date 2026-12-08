package keymap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStripComments(t *testing.T) {
	in := `// head
{
  "a": "x // not a comment", /* block
  spanning */ "b": "y /* kept */",
  "c": ["1", "2",],
}
`
	got := string(StripComments([]byte(in)))
	for _, want := range []string{`"x // not a comment"`, `"y /* kept */"`, `["1", "2"]`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %q", want, got)
		}
	}
	if strings.Contains(got, "head") || strings.Contains(got, "spanning") || strings.Contains(got, `"2",]`) {
		t.Errorf("comment or trailing comma kept: %q", got)
	}
	if strings.Count(got, "\n") != strings.Count(in, "\n") {
		t.Errorf("line count changed: %q", got)
	}
}

// The /keybindings template applies silently (no overrides) and lists
// every context's defaults (CFG-06).
func TestTemplateIsValidNoop(t *testing.T) {
	tpl := Template()
	k := Default()
	if diags := k.ApplyJSON(tpl); len(diags) != 0 {
		t.Fatalf("template diagnostics: %v", diags)
	}
	if string(k.JSON()) != string(Default().JSON()) {
		t.Error("template changed the table")
	}
	s := string(tpl)
	// Claude Code 2.1.337's template: JSON.stringify({$schema, $docs,
	// bindings}, null, 2).
	if !strings.HasPrefix(s, "{\n  \"$schema\": \"https://www.schemastore.org/claude-code-keybindings.json\",\n  \"$docs\": \"https://code.claude.com/docs/en/keybindings\",\n  \"bindings\": [\n    {\n      \"context\": ") {
		t.Errorf("template head:\n%s", s[:min(len(s), 300)])
	}
	var v map[string]any
	if err := json.Unmarshal(tpl, &v); err != nil || strings.Contains(s, "//") && strings.Contains(s, "\n//") {
		t.Errorf("not plain JSON: %v", err)
	}
	for _, want := range []string{`"composer"`, `"ctrl+x ctrl+e": "composer:externalEditor"`, `"historySearch"`} {
		if !strings.Contains(s, want) {
			t.Errorf("template lacks %q", want)
		}
	}
	// Written to disk, it loads without problems.
	p := filepath.Join(t.TempDir(), "keybindings.json")
	if err := os.WriteFile(p, tpl, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, diags := LoadFile(p); len(diags) != 0 {
		t.Fatalf("LoadFile(template): %v", diags)
	}
}

// A JSONC file with comments and trailing commas applies like plain JSON.
func TestApplyJSONWithComments(t *testing.T) {
	k := Default()
	diags := k.ApplyJSON([]byte(`{
  // move the editor
  "bindings": [
    { "context": "composer", "bindings": { "alt+e": "composer:externalEditor", } }, // trailing
  ]
}`))
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	if a := resolve(t, k, Composer, "alt+e"); a != ComposerExternalEditor {
		t.Errorf("alt+e = %q", a)
	}
}
