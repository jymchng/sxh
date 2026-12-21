package plugincli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestPluginValidateMarketplaceHooks (D349-29): `plugin validate` of a
// marketplace warns about entries whose hooks is a file path or an
// array (they never load), errs on a hooks object of the wrong shape,
// and lists the inline hooks under "Runs:" (Claude Code 2.1.351, capture
// cc-2.1.351/r2-gaps-b/plugin-validate-market-hooks*.txt).
func TestPluginValidateMarketplaceHooks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mk2")
	mf := filepath.Join(dir, ".claude-plugin", "marketplace.json")
	writeTestFile(t, mf, `{"name":"mk2","owner":{"name":"x"},"plugins":[
 {"name":"p1","source":"./plugins/p1","description":"d","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"true"}]}]}},
 {"name":"p5","source":{"source":"github","repo":"a/b"},"description":"d","hooks":"./x.json"}]}`, 0o644)
	writeTestFile(t, filepath.Join(dir, "plugins", "p1", ".claude-plugin", "plugin.json"), `{"name":"p1","version":"1.0.0","description":"d"}`, 0o644)
	writeTestFile(t, filepath.Join(dir, "plugins", "p1", "commands", "a.md"), "---\ndescription: a\n---\nbody\n", 0o644)
	var out, errb bytes.Buffer
	if code := Run([]string{"validate", dir}, &out, &errb); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errb.String())
	}
	got := out.String()
	for _, want := range []string{
		"Validating marketplace manifest: " + mf + "\n\n⚠ Found 3 warnings:\n\n",
		"  ❯ plugins[0] plugin.json → author: No author information provided. Consider adding author details for plugin attribution\n",
		"  ❯ description: " + marketplaceNoDescription + "\n",
		"  ❯ plugins[1].hooks: " + marketplaceHooksWarning + "\n",
		"Runs:\n\n  ❯ entries: p1 hooks PreToolUse Bash command true\n  ❯ entries: p5 pathsNotRead ./x.json\n",
		"✔ Validation passed with warnings\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	out.Reset()
	if code := Run([]string{"validate", "--strict", mf}, &out, &errb); code != 1 || !strings.HasSuffix(out.String(), "✘ Validation failed (--strict treats warnings as errors)\n") {
		t.Fatalf("--strict with warnings: exit %d\n%s", code, out.String())
	}
	out.Reset()
	Run([]string{"validate", "--json", mf}, &out, &errb)
	var r marketReport
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Manifest.Type != "marketplace" || len(r.Manifest.Warnings) != 3 ||
		r.Manifest.Warnings[2].Path != "plugins[1].hooks" || r.Runs.Entries[1].PathsNotRead[0] != "./x.json" {
		t.Fatalf("json: %v %s", err, out.String())
	}

	// An array is warned about too; a hooks object of the wrong shape
	// is an error, and the description line is left out.
	writeTestFile(t, mf, `{"name":"mk","owner":{"name":"x"},"plugins":[
 {"name":"p2","source":"./plugins/p1","description":"d","hooks":["./a.json"]},
 {"name":"p4","source":"./plugins/p1","description":"d","hooks":{"PreToolUse":{"matcher":"x"}}}]}`, 0o644)
	out.Reset()
	if code := Run([]string{"validate", dir}, &out, &errb); code != 1 {
		t.Fatalf("bad hooks: exit %d\n%s", code, out.String())
	}
	got = out.String()
	for _, want := range []string{"✘ Found 1 error:\n\n  ❯ plugins.1.hooks: Invalid input\n", "  ❯ plugins[0].hooks: " + marketplaceHooksWarning, "✘ Validation failed"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "description:") || strings.Contains(got, "Runs:") {
		t.Errorf("unexpected lines:\n%s", got)
	}
}
