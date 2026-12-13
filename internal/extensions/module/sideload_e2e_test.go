package extmodule_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// The managed disableSideloadFlags refuses a session's plugin
// directories (--plugin-dir) with Claude Code's text (2.1.337 Y4t).
func TestDisableSideloadFlagsRefusesPluginDirs(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	writeFile(t, filepath.Join(root, "managed.json"), `{"disableSideloadFlags":true}`)
	writeFile(t, filepath.Join(root, "p", "plugin.json"), `{"name":"p"}`)
	e := fullEnv(t, nil, nil)
	sid := e.session(e.c, "controller")
	err := e.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "plugin_dirs": filepath.Join(root, "p")}, nil)
	if rpcCode(err) != -32602 || !strings.Contains(err.Error(), "--plugin-dir is disabled by your organization's managed settings (disableSideloadFlags).") {
		t.Fatalf("session.configure plugin_dirs = %v", err)
	}
}
