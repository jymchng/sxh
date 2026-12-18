package trust

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-trust-*): a
// status line command counts as a hook, env is reported, and the home folder's own settings are
// not a project's.
func TestDiscloseStatusLineAndHomeAsClaudeCode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "proj")
	for _, d := range []string{filepath.Join(dir, ".sxh"), filepath.Join(home, ".sxh")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".sxh", "settings.json"), []byte(`{"statusLine":{"type":"command","command":"echo hi"},"env":{"FOO":"1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".sxh", "settings.json"), []byte(`{"hooks":{"Stop":[]},"permissions":{"allow":["Read"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if d := Disclose(dir); !reflect.DeepEqual(d.HookSources, []string{filepath.Join(".sxh", "settings.json")}) {
		t.Fatalf("status line: %+v", d)
	}
	if d := Disclose(dir); !reflect.DeepEqual(d.EnvSources, []string{filepath.Join(".sxh", "settings.json")}) {
		t.Fatalf("env: %+v", d)
	}
	if d := Disclose(home); len(d.SettingsFiles) != 0 || len(d.HookSources) != 0 || d.AllowRules.Count != 0 {
		t.Fatalf("home: %+v", d)
	}
	for _, e := range Listing(home) {
		if e.Kind == KindSettings || e.Kind == KindHooks || e.Kind == KindPermissions {
			t.Fatalf("home listing: %+v", e)
		}
	}
}

// Claude Code 2.1.351 (live, captures/cc-2.1.351/screens/trust-adds-*):
// a skills, commands or agents folder, even empty, in the folder or above
// it up to the git root, and the settings keys that bring plugins, MCP
// servers or a memory folder.
func TestDiscloseAddsAsClaudeCode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	mk := func(p string) {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, body string) {
		mk(filepath.Dir(p))
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A git root stops the walk up (the machine's folders above stay out).
	base := t.TempDir()
	mk(filepath.Join(base, ".git"))
	for _, c := range []struct {
		name  string
		setup func(dir string)
		want  []string
	}{
		{"empty", func(string) {}, []string{}},
		{"empty skills folder", func(d string) { mk(filepath.Join(d, ".claude", "skills")) }, []string{AddsSkills}},
		{"commands", func(d string) { write(filepath.Join(d, ".sxh", "commands", "c.md"), "hi") }, []string{AddsSkills}},
		{"agents above", func(d string) { mk(filepath.Join(filepath.Dir(d), ".claude", "agents")) }, []string{AddsAgents}},
		{"all", func(d string) {
			mk(filepath.Join(d, ".sxh", "agents"))
			mk(filepath.Join(d, ".claude", "skills"))
			write(filepath.Join(d, ".claude", "settings.json"), `{"enabledPlugins":{"a@b":false},"enableAllProjectMcpServers":true,"autoMemoryDirectory":""}`)
		}, []string{AddsSkills, AddsAgents, AddsPlugins, AddsMCPServers, AddsMemory}},
		{"empty values", func(d string) {
			write(filepath.Join(d, ".claude", "settings.json"), `{"enabledPlugins":{},"enabledMcpjsonServers":[],"enableAllProjectMcpServers":false}`)
		}, []string{}},
		{"local settings", func(d string) {
			write(filepath.Join(d, ".claude", "settings.local.json"), `{"extraKnownMarketplaces":{"m":{}},"enabledMcpjsonServers":["m"]}`)
		}, []string{AddsPlugins, AddsMCPServers}},
	} {
		dir := filepath.Join(base, strings.ReplaceAll(c.name, " ", "-"), "ws")
		mk(dir)
		c.setup(dir)
		if got := Disclose(dir).Adds; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: adds %v, want %v", c.name, got, c.want)
		}
	}
	// Above the git root, and the home folder's own, do not count.
	repo := filepath.Join(base, "outer", "repo")
	mk(filepath.Join(repo, ".git"))
	mk(filepath.Join(base, "outer", ".claude", "skills"))
	if got := Disclose(filepath.Join(repo)).Adds; len(got) != 0 {
		t.Errorf("above the git root: %v", got)
	}
	mk(filepath.Join(home, ".claude", "skills"))
	proj := filepath.Join(home, "proj")
	mk(proj)
	if got := Disclose(proj).Adds; len(got) != 0 {
		t.Errorf("home's own folders: %v", got)
	}
}
