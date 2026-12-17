package extmodule

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/plugins"
)

// A plugin's agents/ folder is read recursively and a subfolder is part
// of the agent's ID, as Claude Code's `[plugin, ...namespace, name]`
// (knowledge 06: "p:review:security").
func TestPluginAgentsRecursiveWithSubfolderIDs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	write := func(rel, body string) {
		t.Helper()
		f := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".claude-plugin/plugin.json", `{"name":"p","version":"1.0.0"}`)
	write("agents/top.md", "---\nname: top\ndescription: top agent\n---\nbody\n")
	write("agents/review/security.md", "---\nname: security\ndescription: sec agent\n---\nbody\n")
	write("agents/review/deep/perf.md", "---\nname: perf\ndescription: perf agent\n---\nbody\n")
	p, err := plugins.Load(dir, plugins.ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	var comps, defs []string
	for _, c := range p.Agents {
		comps = append(comps, c.Name)
	}
	for _, d := range pluginAgentDefs(p, nil) {
		defs = append(defs, d.Name)
	}
	want := []string{"p:review:deep:perf", "p:review:security", "p:top"}
	for _, got := range [][]string{comps, defs} {
		if len(got) != len(want) {
			t.Fatalf("agents = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("agents = %v, want %v", got, want)
			}
		}
	}
}
