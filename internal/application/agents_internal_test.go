package application

import "testing"

func TestNarrowModeNeverWidens(t *testing.T) {
	accepted := []string{"default", "acceptEdits", "plan", "dontAsk", "bypassPermissions"}
	cases := []struct {
		parent, def, want string
		note              bool
	}{
		{"", "", "default", false},
		{"default", "plan", "plan", false},
		{"acceptEdits", "plan", "plan", false},
		{"acceptEdits", "default", "default", false},
		{"default", "dontAsk", "dontAsk", false},
		{"bypassPermissions", "acceptEdits", "acceptEdits", false},
		{"plan", "default", "plan", true},                 // widening refused
		{"plan", "dontAsk", "plan", true},                 // plan stays narrowest
		{"default", "bypassPermissions", "default", true}, // widening refused
		{"dontAsk", "acceptEdits", "dontAsk", true},       // widening refused
		{"default", "unknown", "default", true},           // unsupported mode
		{"bypassPermissions", "bypassPermissions", "bypassPermissions", false},
	}
	for _, c := range cases {
		got, note := narrowMode(c.parent, c.def, accepted)
		if got != c.want || (note != "") != c.note {
			t.Errorf("narrowMode(%q, %q) = %q, %q; want %q, note=%v", c.parent, c.def, got, note, c.want, c.note)
		}
	}
}

// Claude Code 2.1.351 (parity teams.tui): a teammate's message is
// titled from on one line.
func TestTeammateMessageTitleOneLine(t *testing.T) {
	in := "Another Claude session sent a message:\n<teammate-message teammate_id=\"mate\">\n{\"type\":\"idle_notification\"}\n</teammate-message>\n\nThis came from another Claude session."
	want := "Another Claude session sent a message: <teammate-message teammate_id=\"mate\"> {\"type\":\"idle_notification\"} </teammate-message> This came from another Claude session."
	if got := titleOneLine(in); got != want {
		t.Fatalf("got %q", got)
	}
}
