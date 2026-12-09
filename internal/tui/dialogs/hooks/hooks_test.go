package hooks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func TestDecodeOrderAndLabels(t *testing.T) {
	const doc = `{"workspace": "/ws", "trusted": true, "off": false, "events": ["PreToolUse", "Stop"], "hooks": [
	  {"event": "Stop", "matcher": "", "command": "b", "scope": "plugin", "source": "plugin:x"},
	  {"event": "Custom", "command": "c", "scope": "other", "source": "s"},
	  {"event": "PreToolUse", "matcher": "Bash", "command": "~/.config/sxh/hooks/check.sh", "timeout_ms": 5000, "scope": "user", "source": "config:hooks"}]}`
	var l List
	if err := json.Unmarshal([]byte(doc), &l); err != nil {
		t.Fatal(err)
	}
	d := New(l)
	// Events in the daemon's order, unknown ones last.
	if got := strings.Join(d.events(), ","); got != "PreToolUse,Stop,Custom" { // Claude Code's order, then others
		t.Fatalf("events %s", got)
	}
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	s := term.StripANSI(strings.Join(d.View(env, 100, 40), "\n"))
	for _, want := range []string{"3 hooks on 3 events", "[User]   ~/.config/sxh/hooks/check.sh", "Bash · command", "[Plugin] b", "[other]  c", "All events"} {
		if !strings.Contains(s, want) {
			t.Fatalf("lacks %q:\n%s", want, s)
		}
	}
	if l.Hooks[2].TimeoutMS != 5000 || (Hook{Type: "http"}).kind() != "http" {
		t.Fatal("timeout or type")
	}
	// A hook's view has no action: Enter does nothing, Esc goes back.
	d.HandleAction(env, keymap.SelectAccept, "enter")
	if _, cmd := d.HandleAction(env, keymap.SelectAccept, "enter"); cmd != nil || d.Opened() != "2" {
		t.Fatalf("hook view: opened %q", d.Opened())
	}
	d.HandleAction(env, keymap.SelectCancel, "esc")
	if d.Opened() != "" {
		t.Fatal("Esc did not go back")
	}
}
