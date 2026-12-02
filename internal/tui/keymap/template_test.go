package keymap

import (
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
	for _, want := range []string{"// composer [global]", "composer:externalEditor", "ctrl+x ctrl+e", "// historySearch [composer]", "vim:normal", `"version": 1`} {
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
