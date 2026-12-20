package dialogs

import (
	"strings"
	"testing"
)

// Claude Code 2.1.351, signed in
// (docs/cc-parity/captures/cc-2.1.351/signedin 28): the warning of a
// launch with --dangerously-load-development-channels: the first option
// is focused and numbered, Enter confirms, "Exit" declines, Esc cancels.
func TestDevChannelsWarningAsClaudeCode(t *testing.T) {
	e := env(nil)
	d := NewDevChannelsWarning([]string{"server:chan"})
	got := plain(d.View(e, 120, 30))
	for _, want := range []string{
		"  WARNING: Loading development channels\n\n",
		"  --dangerously-load-development-channels is for local channel development only. Do not use this option to run\n  channels you have downloaded off the internet.\n\n",
		"  Please use --channels to run a list of approved channels.\n\n",
		"  Channels: server:chan\n\n",
		"  ❯ 1. I am using this for local development\n    2. Exit\n\n  enter to confirm · esc to cancel",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if m, ok := act(t, e, d, key("enter")).(BypassDecisionMsg); !ok || !m.Accepted || m.Cancelled {
		t.Fatalf("enter on the focused option = %+v, want the confirmation", m)
	}
	d = NewDevChannelsWarning([]string{"server:chan"})
	act(t, e, d, key("down"))
	if m, ok := act(t, e, d, key("enter")).(BypassDecisionMsg); !ok || m.Accepted || m.Cancelled {
		t.Fatalf("Exit = %+v", m)
	}
	d = NewDevChannelsWarning([]string{"server:chan"})
	if m, ok := act(t, e, d, key("esc")).(BypassDecisionMsg); !ok || !m.Cancelled || m.Accepted {
		t.Fatalf("esc = %+v", m)
	}
}
