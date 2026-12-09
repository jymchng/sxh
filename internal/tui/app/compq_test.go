package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// The tests below follow the decision table of
// docs/cc-parity/research/composer-keys.md: rows U3..U7, D3, D5, E1, E2,
// X1..X3, S1 and V1 (the rows without queued messages are tested in
// internal/tui/composer).

// queueFixture is a session with a running turn and the daemon-queued
// prompts "fix a" (q1, the oldest) and "fix b" (q2).
func queueFixture(t *testing.T, features ...string) (*fixture, *scriptLink) {
	t.Helper()
	link := newScriptLink(append([]string{"turn_queue"}, features...)...)
	link.on("turn.queue.remove", ok(nil))
	f := newFixtureWith(t, fixtureOpts{link: link})
	queueUI(f.m).enterSends = false
	f.turnStarted("t1", "work")
	f.turnQueued("q1", "fix a")
	f.turnQueued("q2", "fix b")
	return f, link
}

// caretOf renders the draft with "|" at the caret.
func caretOf(f *fixture) string {
	rs := []rune(f.m.comp.Value())
	c := f.m.comp.Cursor()
	return string(rs[:c]) + "|" + string(rs[c:])
}

func removed(link *scriptLink) string {
	var ids []string
	for _, c := range link.callsTo("turn.queue.remove") {
		ids = append(ids, c.params["turn_id"].(string))
	}
	return strings.Join(ids, ",")
}

func addHistory(f *fixture, text string) {
	_ = f.m.comp.History().Append(composer.HistoryEntry{TS: f.clock.Now().UTC(), Workspace: f.m.o.Workspace, SessionID: f.m.s.ID(), Text: text})
}

// U4: Up on the first row takes all queued prompts back above the
// draft; the caret keeps its place in the draft.
func TestQueueRowU4TakeAllAboveDraft(t *testing.T) {
	f, link := queueFixture(t)
	if f.m.comp.Placeholder() != "Press up to edit queued messages" {
		t.Fatalf("placeholder %q", f.m.comp.Placeholder())
	}
	f.typeText("tail")
	f.key("left")
	f.key("up")
	if got := caretOf(f); got != "fix a\nfix b\ntai|l" {
		t.Fatalf("draft after take-back = %q", got)
	}
	if got := removed(link); got != "q1,q2" {
		t.Fatalf("turn.queue.remove = %q", got)
	}
}

// U4 with an empty composer: the caret ends after the prompts.
func TestQueueRowU4EmptyComposer(t *testing.T) {
	f, _ := queueFixture(t)
	f.key("up")
	if got := caretOf(f); got != "fix a\nfix b|" {
		t.Fatalf("draft after take-back = %q", got)
	}
}

// U2 before U4: in a multi-line draft Up moves the caret first and only
// takes the queue back from the first row.
func TestQueueRowU2CaretBeforeQueue(t *testing.T) {
	f, link := queueFixture(t)
	f.m.comp.SetValue("one\ntwo")
	f.key("up")
	if got := caretOf(f); got != "one|\ntwo" || removed(link) != "" {
		t.Fatalf("up from the last line: %q removed %q", got, removed(link))
	}
	f.key("up")
	if got := caretOf(f); got != "fix a\nfix b\none|\ntwo" {
		t.Fatalf("up from the first line: %q", got)
	}
}

// U3: a cleared draft comes back before the queue is touched; the next
// Up takes the queue back above it.
func TestQueueRowU3ClearedDraftBeforeQueue(t *testing.T) {
	link := newScriptLink("turn_queue")
	link.on("turn.queue.remove", ok(nil))
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("oops")
	f.key("ctrl+c")
	if !f.m.comp.Empty() || !f.m.comp.ClearedDraftPending() {
		t.Fatalf("ctrl+c did not clear the draft: %q", f.m.comp.Value())
	}
	f.turnStarted("t1", "work")
	f.turnQueued("q1", "fix a")
	f.key("up")
	if got := caretOf(f); got != "oops|" || removed(link) != "" {
		t.Fatalf("first up: %q removed %q", got, removed(link))
	}
	f.key("up")
	if got := caretOf(f); got != "fix a\noops|" || removed(link) != "q1" {
		t.Fatalf("second up: %q removed %q", got, removed(link))
	}
}

// A queued turn that already started (or that another client took)
// cannot be taken back: it leaves the draft again and a toast says so.
func TestQueueTakeBackConflict(t *testing.T) {
	f, link := queueFixture(t)
	link.on("turn.queue.remove", func(p map[string]any) (any, error) {
		if p["turn_id"] == "q1" {
			return nil, errors.New("turn is not queued")
		}
		return map[string]any{}, nil
	})
	f.typeText("rest")
	f.key("left")
	f.key("up")
	if got := caretOf(f); got != "fix b\nres|t" {
		t.Fatalf("draft after the conflict = %q", got)
	}
	if !strings.Contains(f.toast(), "1 queued prompt(s) already started") {
		t.Fatalf("toast %q", f.toast())
	}
}

// The local queue (no connection yet) is taken back the same way.
func TestQueueRowU4LocalQueueAboveDraft(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{noConnect: true})
	for _, s := range []string{"one", "two"} {
		f.typeText(s)
		f.key("enter")
	}
	f.typeText("x")
	f.key("up")
	if got := caretOf(f); got != "one\ntwo\nx|" || len(f.m.queue) != 0 {
		t.Fatalf("draft %q queue %v", got, f.m.queue)
	}
}

// An observer cannot take prompts back, and a "!" shell draft is never
// merged with queued prompts.
func TestQueueUpNotForObserversOrShellDrafts(t *testing.T) {
	link := newScriptLink("turn_queue")
	f := newFixtureWith(t, fixtureOpts{link: link, role: daemonlink.RoleObserver})
	f.turnStarted("t1", "work")
	f.turnQueued("q1", "fix a")
	f.key("up")
	if f.m.comp.Placeholder() != "" || removed(link) != "" {
		t.Fatalf("observer: placeholder %q removed %q", f.m.comp.Placeholder(), removed(link))
	}

	f, link = queueFixture(t)
	f.typeText("!")
	if !f.m.comp.ShellMode() {
		t.Skip("shell mode is not available in this fixture")
	}
	f.typeText("ls")
	f.key("up")
	if removed(link) != "" || strings.Contains(f.m.comp.Value(), "fix a") {
		t.Fatalf("shell draft merged with the queue: %q", f.m.comp.Value())
	}
}

// E2: Enter on an empty composer does nothing by default, and sends the
// queued prompts now with SXH_QUEUE_ENTER_SENDS.
func TestQueueRowE2EmptyEnter(t *testing.T) {
	f, link := queueFixture(t, "turn_steer")
	link.on("turn.steer", func(p map[string]any) (any, error) {
		return map[string]any{"input_id": "inp-1", "outcome": "pending"}, nil
	})
	f.key("enter")
	if n := len(link.callsTo("turn.steer")) + len(link.callsTo("turn.submit")); n != 0 {
		t.Fatalf("empty Enter did something: %d calls", n)
	}
	queueUI(f.m).enterSends = true
	f.key("right") // any key: the placeholder follows the state
	if got := f.m.comp.Placeholder(); got != "Press up to edit queued messages, Enter to send them now" {
		t.Fatalf("placeholder %q", got)
	}
	f.key("enter")
	calls := link.callsTo("turn.steer")
	if len(calls) != 1 || calls[0].params["input"] != "fix a\n\nfix b" || removed(link) != "q1,q2" {
		t.Fatalf("turn.steer = %+v removed %q", calls, removed(link))
	}

	// Without the steer capability the hint and the key stay as before.
	f, link = queueFixture(t)
	queueUI(f.m).enterSends = true
	f.key("right")
	if got := f.m.comp.Placeholder(); got != "Press up to edit queued messages" {
		t.Fatalf("placeholder without turn_steer %q", got)
	}
	f.key("enter")
	if n := len(link.callsTo("turn.steer")); n != 0 {
		t.Fatalf("steered without the capability")
	}
}

// Claude Code 2.1.337 has no queue selection flow: the hints of
// 2.1.335's CLAUDE_CODE_KB_COHESION_FIXES flow are gone, and the
// variable no longer changes what Up does.
func TestQueueNoSelectionFlow(t *testing.T) {
	t.Setenv("SXH_KB_COHESION_FIXES", "1")
	t.Setenv("CLAUDE_CODE_KB_COHESION_FIXES", "1")
	f, link := queueFixture(t)
	if got := f.m.comp.Placeholder(); got != "Press up to edit queued messages" {
		t.Fatalf("placeholder %q", got)
	}
	f.key("up")
	if got := f.m.comp.Value(); got != "fix a\nfix b" || removed(link) != "q1,q2" {
		t.Fatalf("up: %q removed %q", got, removed(link))
	}
	if scr := f.screen(); strings.Contains(scr, "select a queued message") || strings.Contains(scr, "up again for") {
		t.Fatalf("a selection hint shows:\n%s", scr)
	}
}

// V1: in vim NORMAL mode `k` on the first line acts as Up for the queue.
func TestQueueRowV1VimK(t *testing.T) {
	f, link := queueFixture(t)
	f.m.comp.SetVim(true, nil)
	f.typeText("ab")
	f.key("esc")
	if f.m.comp.VimMode() != "normal" {
		t.Skipf("vim NORMAL not reached: %q", f.m.comp.VimMode())
	}
	f.key("k")
	if got := f.m.comp.Value(); got != "fix a\nfix b\nab" || removed(link) != "q1,q2" {
		t.Fatalf("k at the top: %q removed %q", got, removed(link))
	}

}

// D5 (KEY-08): Down on the last row focuses the footer pill, with text
// in the composer too; inside a multi-line draft or history it does not.
func TestFooterRowD5DownWithDraft(t *testing.T) {
	f := tui5Fixture(t)
	backgroundShell(f)
	addHistory(f, "old prompt")
	f.typeText("text")
	f.key("down")
	if fc := f.m.focus(); fc == nil || fc.Pill != hub.PillTasks {
		t.Fatalf("down with a draft: focus = %+v", fc)
	}
	// Claude Code 2.1.339 shows no key hint while the draft has text.
	if strings.Contains(f.screen(), "enter to view tasks") {
		t.Fatal("hint shown with a draft")
	}
	f.key("esc")
	if f.m.focus() != nil || f.m.comp.Value() != "text" {
		t.Fatalf("esc: focus %+v draft %q", f.m.focus(), f.m.comp.Value())
	}
	// Ctrl+N (history:next) on the last row, outside history, goes where
	// Down goes, as in Claude Code 2.1.339.
	f.key("ctrl+n")
	if fc := f.m.focus(); fc == nil || fc.Pill != hub.PillTasks {
		t.Fatalf("ctrl+n with a draft: focus = %+v", fc)
	}
	f.key("esc")

	f.m.comp.SetValue("one\ntwo")
	f.key("up")
	f.key("down") // back to the last line: a caret move
	if f.m.focus() != nil {
		t.Fatal("down inside a multi-line draft focused the footer")
	}
	f.key("down")
	if f.m.focus() == nil {
		t.Fatal("down on the last line did not focus the footer")
	}
	f.key("esc")

	f.m.comp.SetValue("")
	f.key("up") // history
	if f.m.comp.Value() != "old prompt" {
		t.Fatalf("history: %q", f.m.comp.Value())
	}
	f.key("down") // back to the draft, not the footer
	if f.m.focus() != nil || f.m.comp.Value() != "" {
		t.Fatalf("down in history: focus %+v draft %q", f.m.focus(), f.m.comp.Value())
	}
	f.key("down")
	if f.m.focus() == nil {
		t.Fatal("down outside history did not focus the footer")
	}
}

// D6: without a footer pill Down on the last row does nothing.
func TestFooterRowD6NothingToFocus(t *testing.T) {
	f, link := queueFixture(t)
	f.typeText("text")
	f.key("down")
	if f.m.focus() != nil || f.m.comp.Value() != "text" || removed(link) != "" {
		t.Fatalf("down: focus %+v draft %q", f.m.focus(), f.m.comp.Value())
	}
}

// ---- inputs the daemon queued itself are not the user's queued prompts ----

const subagentNotice = `<task-notification>
<task-id>ses_child1</task-id>
<tool-use-id>call_1</tool-use-id>
<status>completed</status>
<summary>Agent "Survey the parser" finished</summary>
<result>3 files inspected.</result>
</task-notification>`

// queuedNotice emits a queued turn the daemon enqueued for a finished
// background subagent (EnqueueInput, source "subagent").
func queuedNotice(f *fixture, id string, pos int) {
	q := f.ev("turn.queued", map[string]any{"turn_id": id, "position": pos, "source": "subagent"})
	q.Turn = &state.Turn{ID: id, SessionID: "ses-1", Input: subagentNotice, Status: state.TurnQueued, CreatedAt: f.clock.Now(),
		Metadata: map[string]string{"source": "subagent", "trigger": "task_notification", "child_session_id": "ses_child1", "status": "completed"}}
	f.emit(q)
}

// A queued system notice alone: no queued preview, no hint, and Up, send
// now and /unqueue leave it alone.
func TestQueuedNoticeIsNotAQueuedPrompt(t *testing.T) {
	for _, selectFlow := range []bool{false} {
		link := newScriptLink("turn_queue", "turn_steer")
		link.on("turn.queue.remove", ok(nil))
		link.on("turn.steer", ok(nil))
		f := newFixtureWith(t, fixtureOpts{link: link})
		queueUI(f.m).enterSends = true
		f.turnStarted("t1", "work")
		queuedNotice(f, "n1", 1)
		scr := f.screen()
		for _, bad := range []string{"task-notification", "automated notice", "Queued", "to send now", "Press up"} {
			if strings.Contains(scr, bad) {
				t.Fatalf("select=%v: a system notice shows as a queued prompt (%q):\n%s", selectFlow, bad, scr)
			}
		}
		if f.m.comp.Placeholder() != "" || f.m.queuedCount() != 0 || len(f.m.queuedRefs()) != 0 {
			t.Fatalf("select=%v: placeholder %q count %d", selectFlow, f.m.comp.Placeholder(), f.m.queuedCount())
		}
		f.key("up")
		f.key("enter")
		if f.m.comp.Value() != "" || removed(link) != "" {
			t.Fatalf("select=%v: Up touched the notice: draft %q removed %q", selectFlow, f.m.comp.Value(), removed(link))
		}
		f.key("alt+s")
		if n := len(link.callsTo("turn.steer")); n != 0 || removed(link) != "" {
			t.Fatalf("select=%v: send now sent the notice (%d steers, removed %q)", selectFlow, n, removed(link))
		}
		f.typeText("/unqueue")
		f.key("enter")
		if removed(link) != "" || !strings.Contains(f.toast(), "nothing is queued") {
			t.Fatalf("select=%v: /unqueue removed the notice: %q toast %q", selectFlow, removed(link), f.toast())
		}
	}
}

// A user prompt and a notice queued together: only the prompt is shown,
// counted, taken back, removed or sent now.
func TestQueuedNoticeBesideUserPrompt(t *testing.T) {
	link := newScriptLink("turn_queue", "turn_steer")
	link.on("turn.queue.remove", ok(nil))
	link.on("turn.steer", func(p map[string]any) (any, error) {
		return map[string]any{"input_id": "inp-1", "outcome": "pending"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	queuedNotice(f, "n1", 1)
	q := f.ev("turn.queued", map[string]any{"turn_id": "q1", "position": 2, "source": "user"})
	q.Turn = &state.Turn{ID: "q1", SessionID: "ses-1", Input: "fix a", Status: state.TurnQueued, CreatedAt: f.clock.Now(), Metadata: map[string]string{"source": "user"}}
	f.emit(q)
	queuedNotice(f, "n2", 3)
	scr := f.screen()
	if !strings.Contains(scr, f.m.g.Prompt+" fix a") || strings.Contains(scr, "task-notification") || strings.Count(scr, "Queued") != 1 {
		t.Fatalf("queued view:\n%s", scr)
	}
	if f.m.queuedCount() != 1 || f.m.comp.Placeholder() != "Press up to edit queued messages" {
		t.Fatalf("count %d placeholder %q", f.m.queuedCount(), f.m.comp.Placeholder())
	}
	f.key("alt+s")
	calls := link.callsTo("turn.steer")
	if len(calls) != 1 || calls[0].params["input"] != "fix a" || removed(link) != "q1" {
		t.Fatalf("send now: %+v removed %q", calls, removed(link))
	}

	f, link = queueFixture(t)
	queuedNotice(f, "n1", 3)
	f.key("up")
	if got := f.m.comp.Value(); got != "fix a\nfix b" || removed(link) != "q1,q2" {
		t.Fatalf("take-back with a notice queued: %q removed %q", got, removed(link))
	}
}

// The source may come with the event payload only (the turn itself was
// not fetched).
func TestQueuedNoticeSourceFromPayload(t *testing.T) {
	f, _ := queueFixture(t)
	q := f.ev("turn.queued", map[string]any{"turn_id": "n9", "position": 3, "source": "monitor"})
	q.Turn = &state.Turn{ID: "n9", SessionID: "ses-1", Input: "[monitor mon_1 \"logs\"] line", Status: state.TurnQueued, CreatedAt: f.clock.Now()}
	f.emit(q)
	if tr := f.m.s.Turn("n9"); tr == nil || tr.FromUser() || tr.Source() != "monitor" {
		t.Fatalf("source not taken from the payload: %+v", tr)
	}
	if f.m.queuedCount() != 2 || strings.Contains(f.screen(), "[monitor") {
		t.Fatalf("a monitor notice counts as a queued prompt:\n%s", f.screen())
	}
}

// Once delivered, a notice is never a user prompt in the transcript and
// never enters the prompt history.
func TestDeliveredNoticeIsNotAUserPrompt(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	for i, n := range []struct{ id, source, trigger, text string }{
		{"n1", "subagent", "task_notification", subagentNotice},
		{"n2", "system", "some_future_notice", "[sxh automated notice] something happened\nmore"},
	} {
		start := f.clock.Now()
		st := f.ev("turn.started", map[string]any{"turn_id": n.id, "source": n.source})
		st.Turn = &state.Turn{ID: n.id, SessionID: "ses-1", Input: n.text, Status: state.TurnRunning, StartedAt: &start, CreatedAt: start,
			Metadata: map[string]string{"source": n.source, "trigger": n.trigger}}
		user := f.ev("message.created", map[string]any{"item_id": "it-" + n.id, "turn_id": n.id, "type": state.ItemUser})
		user.Item = item("it-"+n.id, n.id, state.ItemUser, int64(i+1), map[string]any{"text": n.text})
		f.emit(st, user)
	}
	scr := f.screen()
	for _, bad := range []string{f.m.g.Prompt + " <task-notification", f.m.g.Prompt + " [sxh automated", "<task-notification"} {
		if strings.Contains(scr, bad) {
			t.Fatalf("a delivered notice renders as a user prompt (%q):\n%s", bad, scr)
		}
	}
	if !strings.Contains(scr, `Agent "Survey the parser" finished`) || !strings.Contains(scr, "[sxh automated notice] something happened") {
		t.Fatalf("notice rows missing:\n%s", scr)
	}
	for _, e := range f.m.sessionPrompts() {
		if strings.Contains(e.Text, "task-notification") || strings.Contains(e.Text, "automated notice") {
			t.Fatalf("a notice entered the prompt history: %q", e.Text)
		}
	}
}
