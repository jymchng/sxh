package plugincli

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// Claude Code 2.1.353 (measured; captures/cc-2.1.353/plugin-list-fields):
// `plugin list --json` rows of installed plugins hold "projectEnabled"
// (the project's shared settings turn the plugin on; the local file does
// not count) and, for a plugin read in place from a folder,
// "folderVersion": the version the folder's plugin.json gives now,
// while "version" stays the installed one.
func TestPluginListProjectEnabledAndFolderVersion(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("SXH_CONFIG_DIR", home)
	t.Setenv("HOME", root)
	t.Setenv(settings.EnvUserFile, filepath.Join(home, "settings.json"))
	mkt, proj := filepath.Join(root, "mkt"), filepath.Join(root, "proj")
	writeTestFile(t, filepath.Join(proj, ".keep"), "", 0o644)
	writeTestFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"),
		`{"name":"mk","owner":{"name":"me"},"plugins":[{"name":"pa","source":"./pa"},{"name":"pb","source":"./pb"}]}`, 0o644)
	manifest := func(name, version string) {
		writeTestFile(t, filepath.Join(mkt, name, ".claude-plugin", "plugin.json"), `{"name":"`+name+`","version":"`+version+`"}`, 0o644)
	}
	manifest("pa", "1.0.0")
	manifest("pb", "1.0.0")
	for _, args := range [][]string{{"marketplace", "add", mkt}, {"install", "pa@mk"}, {"install", "pb@mk"}} {
		if out, code := run(t, proj, args...); code != 0 {
			t.Fatalf("%v: %s", args, out)
		}
	}
	writeTestFile(t, filepath.Join(proj, ".sxh", "settings.json"), `{"enabledPlugins":{"pa@mk":true}}`, 0o644)
	writeTestFile(t, filepath.Join(proj, ".sxh", "settings.local.json"), `{"enabledPlugins":{"pb@mk":true}}`, 0o644)
	manifest("pa", "1.2.0")
	out, code := run(t, proj, "list", "--json")
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || code != 0 {
		t.Fatalf("list --json: %v\n%s", err, out)
	}
	got := map[string][3]any{}
	for _, r := range rows {
		got[r["id"].(string)] = [3]any{r["version"], r["folderVersion"], r["projectEnabled"]}
	}
	if g := got["pa@mk"]; g != [3]any{"1.0.0", "1.2.0", true} {
		t.Fatalf("pa row %v\n%s", g, out)
	}
	if g := got["pb@mk"]; g != [3]any{"1.0.0", "1.0.0", false} {
		t.Fatalf("pb row %v\n%s", g, out)
	}
}
