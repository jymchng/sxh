package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// CLAUDE_CODE_MANAGED_SETTINGS_PATH replaces the machine's policy folder,
// Claude Code's included, and its policy is applied.
func TestManagedSettingsPathEnv(t *testing.T) {
	t.Setenv(EnvManagedFile, "")
	t.Setenv("SXH_MANAGED_SETTINGS_PATH", "")
	dir := t.TempDir()
	t.Setenv(config.EnvManagedSettingsPath, dir)
	want := filepath.Join(dir, "managed-settings.json")
	if p := ResolvePaths(); p.Managed != want {
		t.Fatalf("managed %q, want %q", p.Managed, want)
	}
	if ManagedPath() != want || ClaudeManagedPath() != "" {
		t.Fatalf("ManagedPath %q ClaudeManagedPath %q", ManagedPath(), ClaudeManagedPath())
	}
	if err := os.WriteFile(want, []byte(`{"permissions":{"deny":["Bash(rm:*)"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "managed-settings.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "managed-settings.d", "10-extra.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ManagedDropIns(want); len(got) != 1 || filepath.Base(got[0]) != "10-extra.json" {
		t.Fatalf("drop-ins %v", got)
	}
}
