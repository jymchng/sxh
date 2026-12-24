package plugincli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// `plugin list --json --data-size [plugin]` measures the saved data
// directory of every installed plugin, or of the named one (Claude Code
// 2.1.337, Qvc and CSr: "dataDirSize": {bytes, human}, left out when
// the directory is missing or empty; a name that is not installed is
// refused). The flag was parsed and ignored.
func TestPluginListDataSize(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("SXH_CONFIG_DIR", home)
	t.Setenv("HOME", root)
	t.Setenv(settings.EnvUserFile, filepath.Join(home, "settings.json"))
	mkt, proj := filepath.Join(root, "mkt"), filepath.Join(root, "proj")
	writeTestFile(t, filepath.Join(proj, ".keep"), "", 0o644)
	writeTestFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"),
		`{"name":"mk","owner":{"name":"me"},"plugins":[{"name":"pa","source":"./pa"},{"name":"pb","source":"./pb"}]}`, 0o644)
	for _, name := range []string{"pa", "pb"} {
		writeTestFile(t, filepath.Join(mkt, name, ".claude-plugin", "plugin.json"), `{"name":"`+name+`","version":"1.0.0"}`, 0o644)
	}
	for _, args := range [][]string{{"marketplace", "add", mkt}, {"install", "pa@mk"}, {"install", "pb@mk"}} {
		if out, code := run(t, proj, args...); code != 0 {
			t.Fatalf("%v: %s", args, out)
		}
	}
	data := filepath.Join(home, "plugins", "data")
	writeTestFile(t, filepath.Join(data, "pa-mk", "state.json"), strings.Repeat("x", 1000), 0o644)
	writeTestFile(t, filepath.Join(data, "pa-mk", "deep", "more.bin"), strings.Repeat("y", 536), 0o644)
	writeTestFile(t, filepath.Join(data, "pb-mk", "big.bin"), strings.Repeat("z", 100), 0o644)

	sizes := func(args ...string) map[string]any {
		t.Helper()
		out, code := run(t, proj, args...)
		var rows []map[string]any
		if err := json.Unmarshal([]byte(out), &rows); err != nil || code != 0 {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		got := map[string]any{}
		for _, r := range rows {
			if v, ok := r["dataDirSize"]; ok {
				b, _ := json.Marshal(v)
				got[r["id"].(string)] = string(b)
			}
		}
		return got
	}
	if got := sizes("list", "--json"); len(got) != 0 {
		t.Fatalf("without --data-size: %v", got)
	}
	all := sizes("list", "--json", "--data-size")
	if all["pa@mk"] != `{"bytes":1536,"human":"1.5KB"}` || all["pb@mk"] != `{"bytes":100,"human":"100 bytes"}` || len(all) != 2 {
		t.Fatalf("--data-size: %v", all)
	}
	for _, args := range [][]string{{"list", "--json", "--data-size=pb@mk"}, {"list", "--json", "--data-size", "pb@mk"}} {
		if one := sizes(args...); len(one) != 1 || one["pb@mk"] == nil {
			t.Fatalf("%v: %v", args, one)
		}
	}
	if out, code := run(t, proj, "list", "--json", "--data-size=nobody@mk"); code == 0 || !strings.Contains(out, "--data-size names a plugin that is not installed") {
		t.Fatalf("an unknown plugin: %d %s", code, out)
	}
}

// restore-set-aside: nothing is ever set aside in sxh (no marketplace
// is replaced by an organization's declaration), so the command gives
// Claude Code's answer for that case.
func TestPluginRestoreSetAsideHasNothing(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SXH_CONFIG_DIR", filepath.Join(root, "home"))
	t.Setenv("HOME", root)
	for _, args := range [][]string{{"restore-set-aside", "pa@mk"}, {"restore-set-aside", "pa@mk", "--discard"}} {
		if out, code := run(t, root, args...); code != 0 || !strings.Contains(out, "No options or secrets are set aside for pa@mk.") {
			t.Fatalf("%v: %d %s", args, code, out)
		}
	}
}
