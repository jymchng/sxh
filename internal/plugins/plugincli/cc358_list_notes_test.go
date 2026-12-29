package plugincli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// Claude Code 2.1.358 (live, capture cc-2.1.358/extensions-cli, pl5):
// `plugin list` says of a plugin whose hooks file is not JSON that it is
// partly loaded, with the error, and notes a malformed author; `--json`
// gives them as errors/errorDetails and notes/noteDetails. `plugin
// validate` of the marketplace warns of an entry whose version is not
// its plugin.json's and has a section for the hooks file.
func TestListIssuesAndMarketplaceWarnings358(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("SXH_CONFIG_DIR", home)
	t.Setenv("HOME", root)
	t.Setenv(settings.EnvUserFile, filepath.Join(home, "settings.json"))
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
	mkt, proj := filepath.Join(root, "mk"), filepath.Join(root, "proj")
	writeTestFile(t, filepath.Join(proj, ".keep"), "", 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"1.3.0","description":"d","author":{"name":"me"}}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "v5", ".claude-plugin", "plugin.json"), `{"name":"v5","description":"d","author":"str"}`, 0o644)
	// (v10 has no plugin.json, as in the capture)
	hooks := filepath.Join(mkt, "plugins", "v10", "hooks", "hooks.json")
	writeTestFile(t, hooks, "{bad\n", 0o644)
	manifest := filepath.Join(mkt, ".claude-plugin", "marketplace.json")
	writeTestFile(t, manifest, `{"name":"localmk","description":"d","owner":{"name":"me"},"plugins":[`+
		`{"name":"alpha","version":"1.2.3","source":"./plugins/alpha"},{"name":"v5","source":"./plugins/v5"},{"name":"v10","source":"./plugins/v10"}]}`, 0o644)
	for _, args := range [][]string{{"marketplace", "add", mkt}, {"install", "alpha@localmk"}, {"install", "v5@localmk"}, {"install", "v10@localmk"}} {
		if out, code := run(t, proj, args...); code != 0 {
			t.Fatalf("%v: exit %d\n%s", args, code, out)
		}
	}
	list, code := run(t, proj, "list")
	for _, want := range []string{
		"  ❯ v10@localmk\n    Version: unknown\n    Scope: user\n    Status: ⚠ partly loaded\n    Error: Hook load failed: JSON Parse error: Expected ’}’\n\n",
		"    Scope: user\n    Status: ✔ enabled\n    Note: \"author\" in plugin.json is malformed and ignored. Earlier versions of sxh refused this plugin\n\n",
		"  ❯ alpha@localmk\n    Version: 1.3.0\n    Read from: " + filepath.Join(mkt, "plugins", "alpha") + "\n    Scope: user\n    Status: ✔ enabled\n\n",
	} {
		if code != 0 || !strings.Contains(list, want) {
			t.Errorf("list (exit %d) lacks %q:\n%s", code, want, list)
		}
	}
	js, _ := run(t, proj, "list", "--json")
	flat := strings.Join(strings.Fields(js), " ")
	for _, want := range []string{
		`"errors": [ "Hook load failed: JSON Parse error: Expected ’}’" ], "errorDetails": [ { "type": "hook-load-failed", "plugin": "v10", "path": "`,
		`"notes": [ "\"author\" in plugin.json is malformed and ignored. Earlier versions of sxh refused this plugin" ], "noteDetails": [ { "type": "manifest-field-ignored", "plugin": "v5" } ]`,
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("list --json lacks %s:\n%s", want, js)
		}
	}
	// A disabled plugin has neither.
	if out, code := run(t, proj, "disable", "v10@localmk"); code != 0 {
		t.Fatal(out)
	}
	if list, _ := run(t, proj, "list"); strings.Contains(list, "partly loaded") || strings.Contains(list, "Hook load failed") {
		t.Errorf("a disabled plugin is told as partly loaded:\n%s", list)
	}
	val, code := run(t, proj, "validate", manifest)
	want := "✘ Found 1 error:\n\n  ❯ plugins[1] plugin.json → author: Invalid input: expected object, received string\n\n⚠ Found 1 warning:\n\n" +
		`  ❯ plugins[0].version: Entry declares version "1.2.3" but plugins/alpha/.claude-plugin/plugin.json says "1.3.0". At install time, plugin.json wins (calculatePluginVersion precedence) — the entry version is silently ignored. Update this entry to "1.3.0" to match.` + "\n\n"
	hooksPart := "Validating hooks: " + hooks + "\n\n✘ Found 1 error:\n\n  ❯ json: Invalid JSON syntax: JSON Parse error: Expected '}'. At runtime this breaks the entire plugin load.\n\n✘ Validation failed\n"
	if code != 1 || !strings.Contains(val, want) || !strings.HasSuffix(val, hooksPart) {
		t.Errorf("validate: exit %d\n%s", code, val)
	}
}
