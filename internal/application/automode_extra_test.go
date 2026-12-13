package application

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// 04:69: a command that publishes to a repository gets a repoVisibility
// meta value per target; an unresolved target is {"remote":"",
// "visibility":"unknown"}; other commands get none.
func TestRepoVisibilityMeta(t *testing.T) {
	oldGit, oldLookup := repoGitOut, repoVisibilityLookup
	defer func() { repoGitOut, repoVisibilityLookup = oldGit, oldLookup }()
	config := map[string]string{
		"rev-parse --abbrev-ref HEAD":          "feature/x",
		"config --get remote.origin.url":       "git@github.com:acme/app.git",
		"config --get remote.fork.url":         "https://user:tok@github.com/me/app",
		"config --get branch.feature/x.remote": "",
	}
	repoGitOut = func(_ context.Context, _ string, args ...string) string { return config[strings.Join(args, " ")] }
	asked := 0
	repoVisibilityLookup = func(_ context.Context, r repoTarget) string {
		asked++
		if r.slug == "acme/app" {
			return "private"
		}
		return "public"
	}
	for _, tc := range []struct {
		command string
		want    []string
	}{
		{"ls -la && git status", nil},
		{"git push --force origin master", []string{`{"repoVisibility":{"remote":"acme/app","branch":"feature/x","visibility":"private"}}`}},
		{"git commit -m x && git push", []string{`{"repoVisibility":{"remote":"acme/app","branch":"feature/x","visibility":"private"}}`}},
		{"git push fork HEAD; git push https://gitlab.example.com/g/sub/p.git main", []string{
			`{"repoVisibility":{"remote":"me/app","branch":"feature/x","visibility":"public"}}`,
			`{"repoVisibility":{"remote":"g/sub/p","visibility":"public"}}`,
		}},
		{"git push nowhere main", []string{`{"repoVisibility":{"remote":"","visibility":"unknown"}}`}},
		{"git -C /other push", []string{`{"repoVisibility":{"remote":"","visibility":"unknown"}}`}},
		{"gh pr create --repo other/repo --fill", []string{`{"repoVisibility":{"remote":"other/repo","visibility":"public"}}`}},
		{"gh pr create --fill", []string{`{"repoVisibility":{"remote":"acme/app","branch":"feature/x","visibility":"private"}}`}},
	} {
		var got []string
		for _, m := range repoVisibilityMeta(context.Background(), "/w", tc.command) {
			got = append(got, string(m))
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q:\n got %q\nwant %q", tc.command, got, tc.want)
		}
	}
	if asked > 4 {
		t.Errorf("lookups = %d, want the answers cached", asked)
	}
}

// D346-34: the script files of the settings' PreToolUse and
// PermissionRequest command hooks are found; other events, programs of
// the system and missing files are not.
func TestSettingsHookScripts(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	for _, f := range []string{filepath.Join(project, ".claude/hooks/guard.sh"), filepath.Join(project, "tools/ask.py"), filepath.Join(home, "bin/check"), filepath.Join(project, "stop.sh")} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := func(c string, args ...any) map[string]any {
		h := map[string]any{"type": "command", "command": c}
		if len(args) > 0 {
			h["args"] = args
		}
		return map[string]any{"matcher": "Bash", "hooks": []any{h}}
	}
	hooks := map[string]any{
		"PreToolUse": []any{
			cmd(`"$CLAUDE_PROJECT_DIR"/.claude/hooks/guard.sh --strict`),
			cmd("python3", "tools/ask.py"),
			cmd("/usr/bin/env bash ~/bin/check; ./missing.sh"),
			map[string]any{"hooks": []any{map[string]any{"type": "prompt", "prompt": "stop.sh"}}},
		},
		"PermissionRequest": []any{cmd("${SXH_PROJECT_DIR}/tools/ask.py")},
		"Stop":              []any{cmd("./stop.sh")},
	}
	got := settingsHookScripts(hooks, project, home)
	want := []string{filepath.Join(home, "bin/check"), filepath.Join(project, ".claude/hooks/guard.sh"), filepath.Join(project, "tools/ask.py")}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if settingsHookScripts(nil, project, home) != nil {
		t.Fatal("no hooks: want nil")
	}
}
