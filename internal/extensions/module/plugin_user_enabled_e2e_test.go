package extmodule_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// gitRepo makes dir a git repository holding its files, in one commit.
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// Claude Code 2.1.347 (D347-26): a plugin that the user's own
// enabledPlugins turn on and that is not installed on this machine is
// downloaded in the background when the workspace's first session
// appears, from the marketplace the user's settings declare, and the
// session loads it without a restart.
func TestUserEnabledPluginDownloadedAtStart(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "")
	t.Setenv("SXH_DISABLE_NONESSENTIAL_TRAFFIC", "")
	ext, mkt := filepath.Join(root, "ext"), filepath.Join(root, "mkt")
	writeFile(t, filepath.Join(ext, ".claude-plugin", "plugin.json"), `{"name":"ext","version":"2.0.0"}`)
	writeFile(t, filepath.Join(ext, "skills", "hello", "SKILL.md"), "---\ndescription: say hello\n---\nHello.\n")
	gitRepo(t, ext)
	writeFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"),
		`{"name":"remote-mkt","owner":{"name":"me"},"plugins":[{"name":"ext","source":{"source":"url","url":"file://`+ext+`"}}]}`)
	gitRepo(t, mkt)
	writeFile(t, filepath.Join(root, "home", "settings.json"),
		`{"extraKnownMarketplaces":{"remote-mkt":{"source":{"source":"git","url":"file://`+mkt+`"}}},"enabledPlugins":{"ext@remote-mkt":true}}`)

	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	// Nothing is downloaded for a folder that is not trusted.
	if err := e.c.Do(ctx, "workspace.trust.set", map[string]any{"path": e.ws, "trusted": true}, nil); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	if _, err := e.c.SkillsList(ctx, sid); err != nil {
		t.Fatal(err)
	}
	var pl struct {
		Plugins []struct {
			ID      string `json:"id"`
			Version string `json:"version"`
			Scope   string `json:"scope"`
			Status  string `json:"status"`
		} `json:"plugins"`
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": sid}, &pl); err != nil {
			t.Fatal(err)
		}
		if len(pl.Plugins) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(pl.Plugins) != 1 || pl.Plugins[0].ID != "ext@remote-mkt" || pl.Plugins[0].Version != "2.0.0" || pl.Plugins[0].Status != "enabled" {
		t.Fatalf("plugin.list = %+v", pl.Plugins)
	}
	// The session has its skill.
	deadline = time.Now().Add(10 * time.Second)
	for {
		list, err := e.c.SkillsList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, s := range list.Skills {
			found = found || s.Name == "ext:hello"
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the plugin's skill is not listed: %+v", list.Skills)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
