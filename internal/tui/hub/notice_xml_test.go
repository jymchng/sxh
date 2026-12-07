package hub

import (
	"reflect"
	"testing"
)

// A monitor's notices are Claude Code's <task-notification> (BG-33):
// the summary is the head and the <event> lines the body.
func TestNoticeBodyReadsMonitorTaskNotifications(t *testing.T) {
	head, body := noticeBody("<task-notification>\n<task-id>mon_1</task-id>\n<summary>Monitor event: \"ticker &amp; co\"</summary>\n<event>tick 1\ntick &lt;2&gt;</event>\n</task-notification>")
	if head != `Monitor event: "ticker & co"` || !reflect.DeepEqual(body, []string{"tick 1", "tick <2>"}) {
		t.Fatalf("event: %q %q", head, body)
	}
	if m := monitorSummaryRe.FindStringSubmatch(head); m == nil || m[1] != "ticker & co" {
		t.Fatalf("event description: %q", m)
	}
	head, body = noticeBody("<task-notification>\n<task-id>mon_1</task-id>\n<tool-use-id>c1</tool-use-id>\n<output-file>/tmp/p.log</output-file>\n<status>failed</status>\n<summary>Monitor \"build\" script failed (exit 3)</summary>\n<event>boom</event>\n</task-notification>")
	if head != `Monitor "build" script failed (exit 3)` || !reflect.DeepEqual(body, []string{"boom"}) {
		t.Fatalf("end: %q %q", head, body)
	}
	if m := monitorSummaryRe.FindStringSubmatch(head); m == nil || m[2] != "build" {
		t.Fatalf("end description: %q", m)
	}
}
