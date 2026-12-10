package plugincli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

const fakeEvalSxh = `#!/bin/sh
cat >/dev/null
for a in "$@"; do [ "$a" = "--plugin-dir" ] && plugin=1; done
echo '{"type":"system","subtype":"init"}'
if [ -n "$plugin" ]; then
  echo '{"type":"result","subtype":"success","result":"hello from the plugin","total_cost_usd":0.02,"num_turns":1}'
else
  echo '{"type":"result","subtype":"success","result":"hi","total_cost_usd":0.01,"num_turns":1}'
fi
`

// TestPluginEvalCLI runs `sxh plugin eval` against a stand-in for the
// print-mode child: trust, the table, --json, exit codes, eval init.
func TestPluginEvalCLI(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("SXH_CONFIG_DIR", home)
	t.Setenv("HOME", root)
	t.Setenv(settings.EnvUserFile, filepath.Join(home, "settings.json"))
	t.Setenv("CLAUDE_CODE_PLUGIN_CACHE_DIR", "")
	exe := filepath.Join(root, "fake-sxh")
	writeTestFile(t, exe, fakeEvalSxh, 0o755)
	old := evalExe
	evalExe = func() (string, error) { return exe, nil }
	defer func() { evalExe = old }()
	oldTTY := interactive
	interactive = func() bool { return false }
	defer func() { interactive = oldTTY }()

	plug := filepath.Join(root, "kit")
	writeTestFile(t, filepath.Join(plug, ".claude-plugin", "plugin.json"), `{"name":"kit","version":"1.0.0"}`, 0o644)

	// eval init: a name outside a terminal writes the blank template;
	// without one it needs a terminal.
	out, code := run(t, plug, "eval", "init")
	if code != 1 || !strings.Contains(out, "The interview needs an interactive terminal. Pass a name to write a blank template.") {
		t.Fatalf("init = %d %q", code, out)
	}
	out, code = run(t, plug, "eval", "init", "greets")
	if code != 0 || !strings.Contains(out, "Wrote a blank eval case at "+filepath.Join(plug, "evals", "greets")) {
		t.Fatalf("init greets = %d %q", code, out)
	}
	for _, f := range []string{"prompt.md", filepath.Join("graders", "criteria.md")} {
		if _, err := os.Stat(filepath.Join(plug, "evals", "greets", f)); err != nil {
			t.Fatal(err)
		}
	}
	// Turn the template into a case the stand-in passes.
	writeTestFile(t, filepath.Join(plug, "evals", "greets", "prompt.md"), "---\nruns: 1\n---\nSay hello.\n", 0o644)
	_ = os.Remove(filepath.Join(plug, "evals", "greets", "graders", "criteria.md"))
	writeTestFile(t, filepath.Join(plug, "evals", "greets", "graders", "says.md"), "---\ntype: regex\n---\nhello\n", 0o644)

	// Untrusted, no terminal: refused.
	out, code = run(t, plug, "eval")
	if code != 1 || !strings.Contains(out, "This plugin directory is not trusted for `sxh plugin eval` runs") {
		t.Fatalf("untrusted = %d %q", code, out)
	}
	out, code = run(t, plug, "eval", "--trust-plugin", "--publish-report")
	if code != 1 || !strings.Contains(out, "--publish-report isn't available") {
		t.Fatalf("publish = %d %q", code, out)
	}
	out, code = run(t, plug, "eval", "--trust-plugin")
	if code != 0 || !strings.Contains(out, "CASE   WITH  W/OUT Δ      RUNS COST    NOTES\ngreets 1.00  0.00  +1.00  2    $0.03") ||
		!strings.Contains(out, "1 case(s) · mean Δ +1.00 · ") || !strings.Contains(out, "Report: "+filepath.Join(plug, "evals", "results")) {
		t.Fatalf("eval = %d %q", code, out)
	}
	jsonPath := filepath.Join(root, "results.json")
	out, code = run(t, plug, "eval", ".", "--trust-plugin", "--ablation", "none", "--json", jsonPath, "--threshold", "0.5")
	if code != 0 || !strings.Contains(out, "CASE   SCORE PASS% RUNS COST    NOTES") {
		t.Fatalf("eval --json path = %d %q", code, out)
	}
	var doc struct {
		SchemaVersion int `json:"schemaVersion"`
		Aggregates    struct {
			CasesPassed, CasesTotal int
		} `json:"aggregates"`
		Cases []struct {
			Name string `json:"name"`
		} `json:"cases"`
	}
	b, _ := os.ReadFile(jsonPath)
	if err := json.Unmarshal(b, &doc); err != nil || doc.SchemaVersion != 1 || doc.Aggregates.CasesPassed != 1 || doc.Cases[0].Name != "greets" {
		t.Fatalf("json = %s", b)
	}
	// A failing grader: exit 1.
	writeTestFile(t, filepath.Join(plug, "evals", "greets", "graders", "says.md"), "---\ntype: regex\n---\ngoodbye\n", 0o644)
	if out, code = run(t, plug, "eval", "--trust-plugin", "--json"); code != 1 || !strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("failing = %d %q", code, out)
	}
	// No cases: exit 1.
	if out, code = run(t, plug, "eval", "--trust-plugin", "--case", "nope*"); code != 1 || !strings.Contains(out, "No eval cases found") {
		t.Fatalf("no cases = %d %q", code, out)
	}
}
