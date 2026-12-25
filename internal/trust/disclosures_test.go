package trust

import (
	"encoding/json"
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

// Claude Code 2.1.353 to 2.1.355 (live,
// captures/cc-2.1.355/trust-adds): the trust dialog no longer says what
// else a folder brings (2.1.351's "⚠ This folder adds skills or
// plugins, …"), so the disclosures do not list it (OWN-120).
func TestDiscloseHasNoAdds(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(t.TempDir(), "ws")
	for _, sub := range []string{".git", ".claude/skills", ".claude/agents"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(`{"enabledPlugins":{"a@b":true},"enableAllProjectMcpServers":true,"autoMemoryDirectory":"m","hooks":{"Stop":[{"hooks":[{"type":"command","command":"true"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	d := Disclose(dir)
	raw, err := json.Marshal(d)
	if err != nil || strings.Contains(string(raw), `"adds"`) {
		t.Fatalf("disclosures %s, %v", raw, err)
	}
	if len(d.HookSources) != 1 {
		t.Fatalf("hook sources %v", d.HookSources)
	}
}
