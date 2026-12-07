package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestChatView: the chat view of a brief-mode session (defaultView
// "chat", --brief) shows "You" and "Claude" messages with their times;
// tool calls, reasoning and the text of turns that sent a message are
// hidden; ctrl+o (the detailed view) shows everything, and outside the
// chat view a sent message reads as an assistant message.
func TestChatView(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "fix the build")
	f.user("T1", "fix the build")
	f.reasoning("T1", "looking at the makefile")
	f.runTool("T1", "c1", "execute_shell", map[string]any{"command": "make"}, "ok\n", false)
	f.assistant("T1", "narration the user does not see")
	f.call("T1", "c2", BriefTool, map[string]any{"message": "The build is **fixed**."})
	o := opts()
	o.Chat = true
	o.Clock = anim.TimeFormat{H24: true, UTC: true, Loc: time.UTC}
	if scr := screenText(m, f.s, 80, 20, o); strings.Contains(scr, "fixed") {
		t.Fatalf("a message shows once it is sent:\n%s", scr)
	}
	f.result("T1", "c2", "The build is fixed.", false)
	f.finish("T1", state.TurnCompleted, "")
	f.startTurn("T2", "and the tests?")
	f.user("T2", "and the tests?")
	f.assistant("T2", "They pass.")
	f.finish("T2", state.TurnCompleted, "")
	scr := screenText(m, f.s, 80, 30, o)
	stamp := o.Clock.Format(f.at)
	for _, want := range []string{"  You " + stamp, "  fix the build", "  Claude " + stamp, "  The build is fixed.", "● They pass."} {
		if !strings.Contains(scr, want) {
			t.Fatalf("chat view misses %q:\n%s", want, scr)
		}
	}
	for _, bad := range []string{"Bash(make)", "narration", "❯ ", "SendUserMessage"} {
		if strings.Contains(scr, bad) {
			t.Fatalf("chat view shows %q:\n%s", bad, scr)
		}
	}
	o.Detailed = true
	scr = screenText(m, f.s, 80, 60, o)
	for _, want := range []string{"❯ fix the build", "Bash(make)", "narration", "● The build is fixed."} {
		if !strings.Contains(scr, want) {
			t.Fatalf("the detailed view shows everything (%q):\n%s", want, scr)
		}
	}
	o.Detailed, o.Chat = false, false
	if scr = screenText(m, f.s, 80, 40, o); !strings.Contains(scr, "● The build is fixed.") || strings.Contains(scr, "SendUserMessage") {
		t.Fatalf("outside the chat view a sent message is an assistant message:\n%s", scr)
	}
}

func TestChatStamp(t *testing.T) {
	c := anim.TimeFormat{H24: true, Loc: time.UTC}
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{now.Add(-time.Hour), "14:00"},
		{now.Add(-24 * time.Hour), "Sunday 15:00"},
		{now.Add(-9 * 24 * time.Hour), "Saturday, Nov 28, 15:00"},
	} {
		if got := c.Stamp(tc.at, now); got != tc.want {
			t.Errorf("Stamp(%v) = %q, want %q", tc.at, got, tc.want)
		}
	}
}
