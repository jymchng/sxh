package market

import (
	"os"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// MOD-56: `plugin disable|enable cc-plugin-<x>@builtin` writes Claude
// Code's enabledPlugins entry; a built-in is on until an entry says off.
func TestBuiltinEnableDisable(t *testing.T) {
	m, _, _ := fixture(t)
	if !m.Enabled("cc-plugin-tips@builtin") {
		t.Fatal("a built-in is on by default")
	}
	id, scope, err := m.SetEnabled("cc-plugin-tips@builtin", "", false)
	if err != nil || id != "cc-plugin-tips@builtin" || scope != ScopeUser {
		t.Fatalf("disable = %q %q %v", id, scope, err)
	}
	if got := readFile(t, os.Getenv(settings.EnvUserFile)); !strings.Contains(got, `"cc-plugin-tips@builtin": false`) {
		t.Fatalf("user settings = %s", got)
	}
	if m.Enabled("cc-plugin-tips@builtin") {
		t.Fatal("still on")
	}
	if _, _, err := m.SetEnabled("cc-plugin-tips", "", true); err != nil || !m.Enabled("cc-plugin-tips@builtin") {
		t.Fatalf("enable by bare name: %v", err)
	}
	if _, _, err := m.SetEnabled("cc-plugin-privacy@builtin", "", false); err == nil {
		t.Fatal("privacy is not one of sxh's built-ins")
	}
}
