package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const mempermScript = "testdata/scripts/memperm.json"

func writeWS(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// MEM-04 (OWN-014 P7): reading a file that a path-scoped rule matches
// shows Claude Code's "⎿  Loaded .claude/rules/python.md" row under the
// call, once.
func TestRuleLoadedLine(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(mempermScript)})
	writeWS(t, f.workspace, map[string]string{
		".claude/rules/python.md": "---\npaths: \"*.py\"\n---\nPython rule.\n",
		"calc.py":                 "x = 1\n",
	})
	term := f.start(normal)
	submit(term, "e2e rule")
	term.WaitFlat("Rule-read-done.")
	s := term.WaitFor("⎿  Loaded .claude/rules/python.md")
	term.Checkpoint("rule-loaded")
	if s.Count("Loaded .claude/rules/python.md") != 1 {
		t.Fatalf("Loaded line count:\n%s", s.Framed())
	}
}
