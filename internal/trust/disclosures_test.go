package trust

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscloseAndRepoRoot(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pkg")
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(".sxh/settings.json", `{"permissions":{"allow":["Bash(make *)","Read"],"additionalDirectories":["/data"]},"hooks":{"Stop":[]},"apiKeyHelper":"./key.sh"}`)
	write(".claude/settings.local.json", `{"permissions":{"allow":["Read"]}}`)
	write(".sxh/permissions.json", `{"rules":[{"tools":["Bash"],"resources":["ls *"],"effect":"allow"},{"tools":["Write"],"effect":"ask"}]}`)

	d := Disclose(dir)
	if d.AllowRules.Count != 4 || !reflect.DeepEqual(d.AllowRules.Items, []string{"Bash(make *)", "Read", "Bash(ls *)"}) ||
		!reflect.DeepEqual(d.AllowRules.Sources, []string{".sxh/settings.json", ".sxh/permissions.json", ".claude/settings.local.json"}) {
		t.Fatalf("allow rules %+v", d.AllowRules)
	}
	if d.AdditionalDirectories.Count != 1 || d.AdditionalDirectories.Items[0] != "/data" {
		t.Fatalf("directories %+v", d.AdditionalDirectories)
	}
	if !reflect.DeepEqual(d.HookSources, []string{".sxh/settings.json"}) || !reflect.DeepEqual(d.HelperSources, []string{".sxh/settings.json"}) {
		t.Fatalf("hooks %v helpers %v", d.HookSources, d.HelperSources)
	}
	if !reflect.DeepEqual(d.SettingsFiles, []string{".sxh/settings.json", ".claude/settings.local.json"}) || d.Unreadable {
		t.Fatalf("files %v unreadable %v", d.SettingsFiles, d.Unreadable)
	}
	real, _ := filepath.EvalSymlinks(root)
	if got := RepoRoot(dir); got != real {
		t.Fatalf("repo root %q, want %q", got, real)
	}
	if got := RepoRoot(t.TempDir()); got != "" && got == real {
		t.Fatalf("unrelated repo root %q", got)
	}
}
