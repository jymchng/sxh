package application

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// STORE-01: with the data directory in ~/.sxh, a sandboxed command still
// cannot see the daemon's state (database, tokens, credentials,
// conversations, memory), but it can read what the user configures and
// installs there (skills, agents, commands, settings). A data directory
// of its own is hidden whole.
func TestDaemonStatePathsKeepUserConfigVisible(t *testing.T) {
	home := filepath.Join(t.TempDir(), "sxh")
	t.Setenv("SXH_CONFIG_DIR", home)
	for _, d := range []string{"skills/x", "agents", "commands", "plugins", "projects/-p", "artifacts", "memory/user", "session-env", "file-history", "worktrees"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"config.json", "settings.json", "tui.json", "sxh.db", "http.token", "mcp-oauth.json", ".credentials.json", "history.jsonl", ".sxh.json", "daemon.log", "credentials.json", "credentials-meta.json"} {
		if err := os.WriteFile(filepath.Join(home, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.DataDir = home
	dirs, files := daemonStatePaths(&cfg)
	hidden := map[string]bool{}
	for _, p := range append(dirs, files...) {
		rel, _ := filepath.Rel(home, p)
		hidden[rel] = true
	}
	for _, want := range []string{"projects", "artifacts", "memory", "session-env", "file-history", "worktrees", "sxh.db", "http.token", "mcp-oauth.json", ".credentials.json", "history.jsonl", ".sxh.json", "daemon.log", "credentials.json", "credentials-meta.json"} {
		if !hidden[want] {
			t.Errorf("%s is not hidden", want)
		}
	}
	for _, visible := range []string{"skills", "agents", "commands", "plugins", "config.json", "settings.json", "tui.json"} {
		if hidden[visible] {
			t.Errorf("%s is hidden", visible)
		}
	}
	if hidden["."] {
		t.Error("the whole directory is hidden")
	}

	// A data directory that is not the user's directory: hidden whole.
	other := t.TempDir()
	cfg.DataDir = other
	dirs, files = daemonStatePaths(&cfg)
	sort.Strings(dirs)
	sort.Strings(files)
	// The stored API keys of ~/.sxh stay hidden too (security review
	// 2026-12-11, AUTH-08).
	if len(dirs) != 1 || dirs[0] != other || len(files) != 2 ||
		files[0] != filepath.Join(home, "credentials-meta.json") || files[1] != filepath.Join(home, "credentials.json") {
		t.Fatalf("own data directory: %v %v", dirs, files)
	}
}
