package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Plugin options, as Claude Code 2.1.351 keeps them (captures
// cc-2.1.351/r2-plugopts): `/plugin configure <plugin>` opens the
// options dialog of a plugin whose plugin.json declares userConfig;
// Save writes the plain values to the user settings' pluginConfigs and
// the sensitive ones to the credential store's pluginSecrets, then
// records "Saved plugin options" and reloads the plugins. Opened again,
// the saved secret shows "(unchanged)"; Esc records "Kept plugin
// options".
func TestPluginOptionsDialog(t *testing.T) {
	f := newFixture(t, harness.DaemonOptions{Env: []string{"SXH_CREDENTIAL_STORE=file"}})
	dir := filepath.Join(t.TempDir(), "optp")
	if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name": "optp", "version": "1.0.0", "description": "Options probe", "userConfig": {
  "api_token": {"type": "string", "title": "API token", "description": "The service token", "required": true, "sensitive": true},
  "region": {"type": "string", "title": "Region", "description": "Service region", "required": true},
  "level": {"type": "number", "title": "Level", "description": "A number", "min": 1, "max": 9, "default": 3},
  "verbose": {"type": "boolean", "title": "Verbose", "description": "Talk more"}}}`
	if err := os.WriteFile(filepath.Join(dir, ".claude-plugin", "plugin.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	term := f.start(normal, "--plugin-dir", dir)
	submit(term, "/plugin configure optp")
	term.WaitFor(harness.All("Configure optp", "Plugin options", "API token*", "Region*", "Verbose    false",
		"The service token", "↑/↓ to move · enter to continue · esc to cancel"))
	term.Checkpoint("plugin-options-dialog")
	term.Type("tok-e2e")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("API token  *******", "Service region"))
	term.Type("eu")
	term.Send(harness.KeyEnter)
	term.Type("12")
	term.Send(harness.KeyEnter)
	term.WaitFor("◀ false ▶")
	term.Send(harness.KeyEnter)
	term.WaitFor("Save · It takes a number between 1 and 9.")
	term.Checkpoint("plugin-options-invalid")
	term.Send(harness.KeyUp)
	term.Send(harness.KeyUp)
	term.WaitFor("❯ Level")
	term.Send(harness.KeyBackspace)
	term.Send(harness.KeyBackspace)
	term.Type("7")
	term.WaitFor(harness.All("Level      7", harness.Not("It takes a number")))
	term.Send(harness.KeyDown)
	term.Send(harness.KeyDown)
	term.WaitFor("❯ Save")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("Saved plugin options", "Reloaded:"))

	eventually(t, "pluginConfigs in the user settings", func() bool {
		raw, err := os.ReadFile(filepath.Join(f.d.Dir, "home", ".sxh", "settings.json"))
		var v struct {
			PluginConfigs map[string]struct {
				Options map[string]any `json:"options"`
			} `json:"pluginConfigs"`
		}
		if err != nil || json.Unmarshal(raw, &v) != nil {
			return false
		}
		o := v.PluginConfigs["optp@inline"].Options
		return o["region"] == "eu" && o["level"] == 7.0 && o["verbose"] == false && o["api_token"] == nil
	})
	eventually(t, "pluginSecrets in the credentials file", func() bool {
		raw, err := os.ReadFile(filepath.Join(f.d.Dir, "home", ".sxh", "credentials.json"))
		var v struct {
			PluginSecrets map[string]map[string]string `json:"pluginSecrets"`
		}
		return err == nil && json.Unmarshal(raw, &v) == nil && v.PluginSecrets["optp@inline"]["api_token"] == "tok-e2e"
	})

	submit(term, "/plugin configure optp")
	term.WaitFor(harness.All("Configure optp", "❯ API token  (unchanged)", "Region     eu"))
	term.Checkpoint("plugin-options-saved")
	term.Send(harness.KeyEsc)
	term.WaitFor("Kept plugin options")
}
