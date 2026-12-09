package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/shellenv"
)

// CLAUDE_CODE_MANAGED_SETTINGS_PATH (best guess): names the managed
// policy folder, or a managed .json file; only the process environment
// sets it.
func TestManagedSettingsOverride(t *testing.T) {
	t.Setenv(EnvManagedFile, "")
	dir := t.TempDir()
	t.Setenv("SXH_MANAGED_SETTINGS_PATH", "")
	t.Setenv(EnvManagedSettingsPath, "")
	if _, _, ok := ManagedSettingsOverride(); ok || ManagedSettingsPath() != "" {
		t.Fatalf("unset: %q", ManagedSettingsPath())
	}
	t.Setenv(EnvManagedSettingsPath, dir)
	if f, d, ok := ManagedSettingsOverride(); !ok || f != filepath.Join(dir, "managed-settings.json") || d != dir {
		t.Fatalf("folder: %q %q %v", f, d, ok)
	}
	if got := ManagedSettingsPath(); got != filepath.Join(dir, "managed-settings.json") {
		t.Fatalf("path: %q", got)
	}
	file := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(file, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvManagedSettingsPath, file)
	if f, d, ok := ManagedSettingsOverride(); !ok || f != file || d != dir {
		t.Fatalf("file: %q %q %v", f, d, ok)
	}
	t.Setenv(EnvManagedSettingsPath, "relative/dir")
	if _, _, ok := ManagedSettingsOverride(); ok {
		t.Fatal("a relative path was honoured")
	}
	// The SXH_ alias wins over the Claude Code name.
	other := filepath.Join(dir, "other")
	t.Setenv("SXH_MANAGED_SETTINGS_PATH", other)
	if _, d, ok := ManagedSettingsOverride(); !ok || d != other {
		t.Fatalf("alias: %q %v", d, ok)
	}
	// The test-only file still wins under go test.
	t.Setenv(EnvManagedFile, file)
	if got := ManagedSettingsPath(); got != file {
		t.Fatalf("test file: %q", got)
	}
}

// Trust model: no settings file's env and no client's launch
// environment can carry the variable.
func TestManagedSettingsOverrideTrust(t *testing.T) {
	for _, name := range []string{EnvManagedSettingsPath, "SXH_MANAGED_SETTINGS_PATH"} {
		if netx.IsSettingsEnvKey(name) {
			t.Errorf("%s is applied from settings files' env", name)
		}
		if !shellenv.Refused(name) {
			t.Errorf("%s is not refused in a client's launch environment", name)
		}
		if _, err := shellenv.FilterClientEnv(map[string]string{name: "/tmp/x"}, []string{name}); err == nil {
			t.Errorf("%s accepted from a client even when allow-listed", name)
		}
	}
}

// CLAUDE_CODE_AUTO_MODE_MODEL pins the classifier model over the
// settings' auto_mode.model.
func TestAutoModeModelEnv(t *testing.T) {
	c := Default()
	c.AutoMode.Model = "from-settings"
	t.Setenv("SXH_AUTO_MODE_MODEL", "")
	t.Setenv("CLAUDE_CODE_AUTO_MODE_MODEL", "haiku")
	applyEnv(&c)
	if c.AutoMode.Model != "haiku" {
		t.Fatalf("auto mode model %q", c.AutoMode.Model)
	}
}
