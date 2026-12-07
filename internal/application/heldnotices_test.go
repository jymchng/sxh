package application

import (
	"strings"
	"testing"
)

// BG-35: held task notifications reach the user's turn in Claude Code's
// in-human-turn frame; sxh's own notices keep their header.
func TestHeldNoticesText(t *testing.T) {
	xml := "<task-notification>\n<task-id>prc_1</task-id>\n<status>killed</status>\n<summary>Task \"x\" was stopped by the user</summary>\n</task-notification>"
	got := heldNoticesText([]string{xml, "[process manager] reaped prc_2"})
	if !strings.HasPrefix(got, "<system-reminder>\n[SYSTEM NOTIFICATION - NOT USER INPUT]\nThis is an automated background-task event, NOT a message from the user. It is delivered in the same turn as a genuine message from the user") ||
		!strings.Contains(got, xml+"\n</system-reminder>\n[sxh notices held since your last turn]\n[process manager] reaped prc_2") {
		t.Fatalf("held notices:\n%s", got)
	}
	if got := heldNoticesText([]string{xml}); strings.Contains(got, "[sxh notices held") {
		t.Fatalf("a task notification alone needs no sxh header:\n%s", got)
	}
}
