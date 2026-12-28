package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/cli"
)

// The commands that start sxh-daemon on their own (`sxh auto-mode`,
// `sxh purge`) obey sxhTui.autostart of the user settings, as sxh does.
func TestCliAutostartFollowsThePreference(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SXH_CONFIG_DIR", dir)
	if !cli.AutostartAllowed() {
		t.Fatal("autostart is on by default")
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"sxhTui":{"autostart":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cli.AutostartAllowed() {
		t.Fatal("sxhTui.autostart false ignored")
	}
}
