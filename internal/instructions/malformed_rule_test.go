package instructions

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A malformed line of a rule file does not make the rule apply
// everywhere: its `paths` hold beside a line YAML cannot read, with a
// list item written without its space, and in a frontmatter that is
// never closed. (Claude Code reads a frontmatter that is not YAML as
// none; docs/differences-from-cc.md.)
func TestMalformedRuleKeepsItsPaths(t *testing.T) {
	dir := t.TempDir()
	want := []string{"src", "docs/*.md"}
	for name, doc := range map[string]string{
		"ok.md":       "---\npaths:\n  - src/**\n  - docs/*.md\n---\nR\n",
		"badline.md":  "---\ndescription: [unclosed\n  bad: : :\nno colon here\npaths: src/**, docs/*.md\n---\nR\n",
		"badafter.md": "---\npaths: [src/**, docs/*.md]\ndescription: [unclosed\n  bad: : :\n---\nR\n",
		"nospace.md":  "---\npaths:\n-src/**\n  -docs/*.md\n---\nR\n",
		"open.md":     "---\npaths:\n  - src/**\n  - docs/*.md\n\nR\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		f := ruleFile(p, ScopeProject)
		if !reflect.DeepEqual(f.Globs, want) || !f.OnDemand {
			t.Errorf("%s: globs %q, on demand %v; want %q", name, f.Globs, f.OnDemand, want)
		}
	}
	// A rule without paths applies everywhere, as before.
	p := filepath.Join(dir, "all.md")
	if err := os.WriteFile(p, []byte("---\ndescription: d\n---\nR\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if f := ruleFile(p, ScopeProject); f.OnDemand {
		t.Errorf("globs %q", f.Globs)
	}
}
