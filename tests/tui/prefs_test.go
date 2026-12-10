package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// daemonUserSettings reads the user settings file of the harness daemon
// (its private home), where the TUI's preferences are written through
// settings.update.
func daemonUserSettings(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.d.Dir, "home", ".sxh", "settings.json"))
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("settings.json: %v\n%s", err, raw)
	}
	return m
}

// CONF-120, CONF-125, CONF-127, CONF-128: /config opens Claude Code's
// panel; a row and /config key=value write the user settings through
// sxh-daemon; the close summary is kept under the command.
func TestConfigWritesTheUserSettings(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	term.Type("/config")
	term.WaitFor("/config")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("⌕ Search settings…", "Auto-compact", "↑ to switch tabs"))
	term.Type("verbose")
	term.WaitFor("Verbose output")
	term.Send(harness.KeyDown)
	term.WaitFor("space to toggle")
	term.Type(" ")
	term.Send(harness.KeyEsc)
	term.WaitFor("Set Verbose output to on")
	deadline := time.Now().Add(harness.Scale(10 * time.Second))
	for daemonUserSettings(t, f)["verbose"] != true {
		if time.Now().After(deadline) {
			t.Fatalf("verbose not written: %v", daemonUserSettings(t, f))
		}
		time.Sleep(50 * time.Millisecond)
	}

	term.Type("/config editor=vim")
	term.WaitFor("/config editor=vim")
	term.Send(harness.KeyEnter)
	term.WaitFor("Set Editor mode to vim")
	deadline = time.Now().Add(harness.Scale(10 * time.Second))
	for daemonUserSettings(t, f)["editorMode"] != "vim" {
		if time.Now().After(deadline) {
			t.Fatalf("editorMode not written: %v", daemonUserSettings(t, f))
		}
		time.Sleep(50 * time.Millisecond)
	}
}
