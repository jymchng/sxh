package hub

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

func testRenderCtx() transcript.RenderCtx {
	return transcript.RenderCtx{W: 80, O: transcript.Options{Theme: theme.Default(), Glyphs: term.Unicode}}
}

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

// A held task notification (Claude Code's in-human-turn frame) shows no
// row; sxh's own held notices after it keep theirs.
func TestHeldTaskNotificationsAreHidden(t *testing.T) {
	framed := "<system-reminder>\n[SYSTEM NOTIFICATION - NOT USER INPUT]\nThis is an automated background-task event, NOT a message from the user. It is delivered in the same turn as a genuine message from the user.\n\n<task-notification>\n<task-id>prc_1</task-id>\n</task-notification>\n</system-reminder>"
	mk := func(text string) *state.Item {
		raw, _ := json.Marshal(map[string]any{"text": text, "source": "turn_start_hook"})
		return &state.Item{ID: "it", Type: ItemContext, Content: raw}
	}
	c := testRenderCtx()
	if rows, ok := renderHeldNotices(mk(framed), c); !ok || len(rows) != 0 {
		t.Fatalf("framed only: %v %q", ok, rows)
	}
	rows, ok := renderHeldNotices(mk(framed+"\n"+heldPrefix+"\n[process manager] one\n\n[process manager] two"), c)
	if !ok || len(rows) != 1 || !strings.Contains(rows[0], "about 2 events") {
		t.Fatalf("framed and held: %v %q", ok, rows)
	}
}

// A background agent's Claude Code <task-notification> renders as
// `● Agent "<description>" finished` (BG-34).
func TestAgentTaskNotificationRow(t *testing.T) {
	c := testRenderCtx()
	c.S = state.New()
	rows := taskNotificationRows("<task-notification>\n<task-id>ses_c</task-id>\n<tool-use-id>call_1</tool-use-id>\n<status>completed</status>\n<summary>Agent \"Calculate 19 plus 23\" finished</summary>\n<note>…</note>\n<result>42</result>\n</task-notification>", c)
	if len(rows) != 1 || !strings.Contains(rows[0], `Agent "Calculate 19 plus 23" finished`) {
		t.Fatalf("rows: %q", rows)
	}
	// Claude Code: `● Agent "<d>" is waiting on its own background work · <elapsed>`.
	rows = taskNotificationRows("<task-notification>\n<task-id>ses_c</task-id>\n<status>completed</status>\n<summary>Agent \"Build it\" is waiting on its own background work</summary>\n<note>…</note>\n<result>started</result>\n<usage><subagent_tokens>10</subagent_tokens><tool_uses>1</tool_uses><duration_ms>76000</duration_ms></usage>\n</task-notification>", c)
	if len(rows) != 1 || !strings.Contains(term.StripANSI(rows[0]), `Agent "Build it" is waiting on its own background work · 1m 16s`) {
		t.Fatalf("waiting rows: %q", rows)
	}
	rows = taskNotificationRows("<task-notification>\n<task-id>ses_c</task-id>\n<status>failed</status>\n<summary>Agent \"x\" failed: boom</summary>\n</task-notification>", c)
	if len(rows) != 1 || !strings.Contains(rows[0], `Agent "x" failed`) {
		t.Fatalf("failed rows: %q", rows)
	}
}

// Background agents the user stopped (Claude Code 2.1.354, captures
// cc-2.1.354/stop-all-agents): one row each with the summary as it
// stands, also when their notices share a turn or came with a prompt.
func TestStoppedAgentRows(t *testing.T) {
	c := testRenderCtx()
	c.S = state.New()
	one := func(summary string) string {
		return "<task-notification>\n<task-id>ses_c</task-id>\n<status>killed</status>\n<summary>" + summary + "</summary>\n<note>n</note>\n</task-notification>"
	}
	plain := func(rows []string) string { return term.StripANSI(strings.Join(rows, "\n")) }
	want := "● Task \"kid1\" was stopped by the user\n● Task \"kid2\" was stopped by the user"
	k1, k2 := one(`Task "kid1" was stopped by the user`), one(`Task "kid2" was stopped by the user`)
	if got := plain(taskNotificationRows(k1+"\n"+k2, c)); got != want {
		t.Errorf("stop all: %q", got)
	}
	if got := plain(taskNotificationRows(one(`Agent "kid1" was stopped by user`), c)); got != `● Agent "kid1" was stopped by user` {
		t.Errorf("one: %q", got)
	}
	text := heldFrameOpen + "\n" + k1 + "\n" + heldFrameClose + "\n" + heldFrameOpen + "\n" + k2 + "\n" + heldFrameClose
	raw, _ := json.Marshal(map[string]any{"text": text, "source": "turn_start_hook"})
	rows, ok := renderHeldNotices(&state.Item{ID: "it", Type: ItemContext, Content: raw}, c)
	if got := plain(rows); !ok || got != want {
		t.Errorf("held: %v %q", ok, got)
	}
}

// A finished workflow's notice ends with how long it ran (Claude Code
// 2.1.358, live: `● Dynamic workflow "a terminal workflow" completed ·
// 45s`).
func TestWorkflowNoticeHasItsTime(t *testing.T) {
	f := newFx(t)
	f.ev("workflow.started", map[string]any{"task_id": "wabc", "run_id": "wf_1", "name": "ztuwf", "description": "a terminal workflow", "started_at": t0.Add(-time.Minute)}, nil, nil)
	notice := "<task-notification>\n<task-id>wabc</task-id>\n<status>completed</status>\n<summary>Dynamic workflow \"a terminal workflow\" completed</summary>\n<result>\"ok\"</result>\n</task-notification>"
	tr := &state.Turn{ID: "t9", SessionID: "S1", Status: state.TurnRunning, CreatedAt: t0, Metadata: map[string]string{"source": "subagent"}}
	f.ev("turn.started", map[string]any{"turn_id": "t9"}, nil, tr)
	f.item("u9", "t9", state.ItemUser, map[string]any{"text": notice})
	c := testRenderCtx()
	c.S = f.s
	row := func() string {
		rows, ok := renderNotice(f.s.Item("u9"), c)
		if !ok || len(rows) != 1 {
			t.Fatalf("rows: %v %q", ok, rows)
		}
		return term.StripANSI(rows[0])
	}
	if got := row(); got != `● Dynamic workflow "a terminal workflow" completed` {
		t.Errorf("running: %q", got)
	}
	f.ev("workflow.ended", map[string]any{"task_id": "wabc", "status": "completed", "agent_count": 1, "duration_ms": 45400}, nil, nil)
	if got := row(); got != `● Dynamic workflow "a terminal workflow" completed · 45s` {
		t.Errorf("ended: %q", got)
	}
}
