package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The tests below follow the decision table of
// docs/cc-parity/research/composer-keys.md: rows U3..U7, D3, D5, E1, E2,
// X1..X3, S1 and V1 (the rows without queued messages are tested in
// internal/tui/composer).

// queueFixture is a session with a running turn and the daemon-queued
// prompts "fix a" (q1, the oldest) and "fix b" (q2).
func queueFixture(t *testing.T, selectFlow bool, features ...string) (*fixture, *scriptLink) {
	t.Helper()
	link := newScriptLink(append([]string{"turn_queue"}, features...)...)
	link.on("turn.queue.remove", ok(nil))
	f := newFixtureWith(t, fixtureOpts{link: link})
	queueUI(f.m).selectFlow = selectFlow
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
	f, link := queueFixture(t, false)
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
	f, _ := queueFixture(t, false)
	f.key("up")
	if got := caretOf(f); got != "fix a\nfix b|" {
		t.Fatalf("draft after take-back = %q", got)
	}
}

// U2 before U4: in a multi-line draft Up moves the caret first and only
// takes the queue back from the first row.
func TestQueueRowU2CaretBeforeQueue(t *testing.T) {
	f, link := queueFixture(t, false)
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
	f, link := queueFixture(t, false)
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

	f, link = queueFixture(t, false)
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
	f, link := queueFixture(t, false, "turn_steer")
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
	f, link = queueFixture(t, false)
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

// U5, U6, U7 and the hints: Up selects the newest queued prompt, then
// the older one, then goes on to history.
func TestQueueSelectRowsU5U6U7(t *testing.T) {
	f, link := queueFixture(t, true)
	addHistory(f, "old prompt")
	if got := f.m.comp.Placeholder(); got != "Press up to select a queued message, then Enter to edit it" {
		t.Fatalf("placeholder %q", got)
	}
	// Claude Code 2.1.336: every queued prompt has its pointer while
	// nothing is selected.
	if scr := f.screen(); !strings.Contains(scr, f.m.g.Prompt+" fix a") || !strings.Contains(scr, f.m.g.Prompt+" fix b") {
		t.Fatalf("queue view without a selection:\n%s", scr)
	}
	f.key("up")
	if f.m.queueSelIndex() != 1 || f.m.comp.Placeholder() != "Press Enter to edit the selected message, or up again for an older one" {
		t.Fatalf("first up: sel %d placeholder %q", f.m.queueSelIndex(), f.m.comp.Placeholder())
	}
	scr := f.screen()
	if !strings.Contains(scr, f.m.g.Prompt+" fix b") || strings.Contains(scr, f.m.g.Prompt+" fix a") || !strings.Contains(scr, "  fix a") {
		t.Fatalf("selected row not marked:\n%s", scr)
	}
	if !strings.Contains(scr, "Press Enter to edit the selected message, or up again for an older one") {
		t.Fatalf("hint not on screen:\n%s", scr)
	}
	f.key("up")
	if f.m.queueSelIndex() != 0 || f.m.comp.Placeholder() != "Press Enter to edit the selected message, or up again for history" {
		t.Fatalf("second up: sel %d placeholder %q", f.m.queueSelIndex(), f.m.comp.Placeholder())
	}
	if scr := f.screen(); !strings.Contains(scr, f.m.g.Prompt+" fix a") || strings.Contains(scr, f.m.g.Prompt+" fix b") {
		t.Fatalf("selected row not marked:\n%s", scr)
	}
	f.key("up")
	if f.m.queueSelIndex() != -1 || f.m.comp.Value() != "old prompt" || removed(link) != "" {
		t.Fatalf("third up: sel %d draft %q removed %q", f.m.queueSelIndex(), f.m.comp.Value(), removed(link))
	}
}

// The selected row is drawn in the selection colour, the others stay
// subtle.
func TestQueueSelectedRowColour(t *testing.T) {
	f, _ := queueFixture(t, true)
	f.key("up")
	rows := strings.Join(f.m.liveArea(80, false), "\n")
	o := f.m.trOptions()
	sel := transcript.UserPrompt("fix b", 80, o, transcript.UserPromptStyle{Glyph: true, Selected: true, MaxLines: 2})[0]
	other := transcript.UserPrompt("fix a", 80, o, transcript.UserPromptStyle{Dim: true, MaxLines: 2})[0]
	plain := transcript.UserPrompt("fix b", 80, o, transcript.UserPromptStyle{Glyph: true, MaxLines: 2})[0]
	if f.m.th.Spec(theme.Suggestion).FG == nil || sel == plain {
		t.Fatalf("the selected row is not in the suggestion colour: %q", sel)
	}
	if strings.Contains(other, f.m.g.Prompt) {
		t.Fatalf("an unselected row keeps the pointer: %q", other)
	}
	for _, want := range []string{sel, other} {
		if !strings.Contains(rows, want) {
			t.Fatalf("queue view lacks %q:\n%q", want, rows)
		}
	}
}

// E1: Enter takes the selected prompt back above the draft, and only
// that one.
func TestQueueSelectRowE1EnterEdits(t *testing.T) {
	f, link := queueFixture(t, true)
	f.typeText("note")
	f.key("up")
	f.key("up")
	if f.m.queueSelIndex() != 0 || f.m.comp.Value() != "note" {
		t.Fatalf("selection with a draft: sel %d draft %q", f.m.queueSelIndex(), f.m.comp.Value())
	}
	f.key("enter")
	if got := caretOf(f); got != "fix a\nnote|" || removed(link) != "q1" {
		t.Fatalf("after Enter: %q removed %q", got, removed(link))
	}
	if f.m.queueSelIndex() != -1 || len(link.callsTo("turn.submit")) != 0 {
		t.Fatalf("Enter submitted or kept the selection")
	}
}

// E1 for the local queue: the selected entry leaves it.
func TestQueueSelectRowE1LocalQueue(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{noConnect: true})
	queueUI(f.m).selectFlow = true
	for _, s := range []string{"one", "two", "three"} {
		f.typeText(s)
		f.key("enter")
	}
	f.key("up")
	f.key("up")
	f.key("enter")
	if got := f.m.comp.Value(); got != "two" || strings.Join(f.m.localPrompts(), ",") != "one,three" {
		t.Fatalf("draft %q queue %v", got, f.m.queue)
	}
}

// D3: Down moves the selection back toward the newest prompt and then
// leaves it.
func TestQueueSelectRowD3Down(t *testing.T) {
	f, _ := queueFixture(t, true)
	f.key("up")
	f.key("up")
	f.key("down")
	if f.m.queueSelIndex() != 1 {
		t.Fatalf("down: sel %d", f.m.queueSelIndex())
	}
	f.key("down")
	if f.m.queueSelIndex() != -1 || f.m.comp.Value() != "" {
		t.Fatalf("down from the newest: sel %d draft %q", f.m.queueSelIndex(), f.m.comp.Value())
	}
	if got := f.m.comp.Placeholder(); got != "Press up to select a queued message, then Enter to edit it" {
		t.Fatalf("placeholder %q", got)
	}
}

// X1: Esc leaves the selection and does nothing else; the next Esc
// interrupts the turn as usual.
func TestQueueSelectRowX1Esc(t *testing.T) {
	f, link := queueFixture(t, true)
	cancels := func() int { return len(link.FakeLink.CallsTo("turn.cancel")) }
	f.key("up")
	f.key("esc")
	if f.m.queueSelIndex() != -1 || cancels() != 0 {
		t.Fatalf("esc: sel %d cancels %d", f.m.queueSelIndex(), cancels())
	}
	f.key("esc")
	if cancels() != 1 {
		t.Fatalf("second esc did not interrupt: %d", cancels())
	}
}

// X2: typing, or an editing key that changes nothing, leaves the
// selection.
func TestQueueSelectRowX2Edits(t *testing.T) {
	f, link := queueFixture(t, true)
	f.key("up")
	f.typeText("x")
	if f.m.queueSelIndex() != -1 || f.m.comp.Value() != "x" {
		t.Fatalf("typing: sel %d draft %q", f.m.queueSelIndex(), f.m.comp.Value())
	}
	f.key("backspace")
	f.key("up")
	if f.m.queueSelIndex() != 1 {
		t.Fatalf("up again: sel %d", f.m.queueSelIndex())
	}
	f.key("backspace")
	if f.m.queueSelIndex() != -1 || removed(link) != "" {
		t.Fatalf("backspace on the empty composer: sel %d", f.m.queueSelIndex())
	}
	f.key("enter") // no selection: Enter is an ordinary (empty) submit
	if removed(link) != "" {
		t.Fatalf("Enter took a prompt back without a selection")
	}
}

// X3: the selection follows its prompt and ends when the prompt leaves
// the queue.
func TestQueueSelectRowX3QueueChanges(t *testing.T) {
	f, _ := queueFixture(t, true)
	f.key("up") // q2, index 1
	gone := f.ev("turn.cancelled", map[string]any{"turn_id": "q1"})
	gone.Turn = &state.Turn{ID: "q1", SessionID: "ses-1", Input: "fix a", Status: state.TurnCancelled, CreatedAt: f.clock.Now()}
	f.emit(gone)
	if f.m.queueSelIndex() != 0 || f.m.comp.Placeholder() != "Press Enter to edit the selected message, or up again for history" {
		t.Fatalf("after q1 left: sel %d placeholder %q", f.m.queueSelIndex(), f.m.comp.Placeholder())
	}
	gone = f.ev("turn.cancelled", map[string]any{"turn_id": "q2"})
	gone.Turn = &state.Turn{ID: "q2", SessionID: "ses-1", Input: "fix b", Status: state.TurnCancelled, CreatedAt: f.clock.Now()}
	f.emit(gone)
	if f.m.queueSelIndex() != -1 || f.m.comp.Placeholder() != "" {
		t.Fatalf("after q2 left: sel %d placeholder %q", f.m.queueSelIndex(), f.m.comp.Placeholder())
	}
}

// S1: with a selection, send-now sends the queued prompts, not the
// draft.
func TestQueueSelectRowS1SendNow(t *testing.T) {
	f, link := queueFixture(t, true, "turn_steer")
	link.on("turn.steer", func(p map[string]any) (any, error) {
		return map[string]any{"input_id": "inp-1", "outcome": "pending"}, nil
	})
	f.typeText("keep")
	f.key("up")
	f.key("alt+s")
	calls := link.callsTo("turn.steer")
	if len(calls) != 1 || calls[0].params["input"] != "fix a\n\nfix b" || f.m.comp.Value() != "keep" {
		t.Fatalf("turn.steer = %+v draft %q", calls, f.m.comp.Value())
	}
}

// The selection hints with Enter-sends-now.
func TestQueueSelectHintWithEnterSends(t *testing.T) {
	f, _ := queueFixture(t, true, "turn_steer")
	queueUI(f.m).enterSends = true
	f.key("right")
	if got := f.m.comp.Placeholder(); got != "Press up to select a queued message to edit, or Enter to send them now" {
		t.Fatalf("placeholder %q", got)
	}
}

// V1: in vim NORMAL mode `k` on the first line acts as Up for the queue.
func TestQueueRowV1VimK(t *testing.T) {
	f, link := queueFixture(t, false)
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

	f, _ = queueFixture(t, true)
	f.m.comp.SetVim(true, nil)
	f.typeText("ab")
	f.key("esc")
	f.key("k")
	f.key("k")
	if f.m.queueSelIndex() != 0 {
		t.Fatalf("k k: sel %d", f.m.queueSelIndex())
	}
	f.key("j")
	if f.m.queueSelIndex() != 1 || f.m.comp.Value() != "ab" {
		t.Fatalf("j: sel %d draft %q", f.m.queueSelIndex(), f.m.comp.Value())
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
	f.has("enter to view tasks")
	f.key("esc")
	if f.m.focus() != nil || f.m.comp.Value() != "text" {
		t.Fatalf("esc: focus %+v draft %q", f.m.focus(), f.m.comp.Value())
	}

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
	f, link := queueFixture(t, false)
	f.typeText("text")
	f.key("down")
	if f.m.focus() != nil || f.m.comp.Value() != "text" || removed(link) != "" {
		t.Fatalf("down: focus %+v draft %q", f.m.focus(), f.m.comp.Value())
	}
}

// ---- inputs the daemon queued itself are not the user's queued prompts ----

const subagentNotice = `<task_notification child_session="ses_child1" status="completed" subagent_type="Explore" description="Survey the parser">
This is an automated notice from sxh: the background agent finished.
Result: 3 files inspected.
</task_notification>`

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
	for _, selectFlow := range []bool{false, true} {
		link := newScriptLink("turn_queue", "turn_steer")
		link.on("turn.queue.remove", ok(nil))
		link.on("turn.steer", ok(nil))
		f := newFixtureWith(t, fixtureOpts{link: link})
		queueUI(f.m).selectFlow = selectFlow
		queueUI(f.m).enterSends = true
		f.turnStarted("t1", "work")
		queuedNotice(f, "n1", 1)
		scr := f.screen()
		for _, bad := range []string{"task_notification", "automated notice", "Queued", "to send now", "Press up"} {
			if strings.Contains(scr, bad) {
				t.Fatalf("select=%v: a system notice shows as a queued prompt (%q):\n%s", selectFlow, bad, scr)
			}
		}
		if f.m.comp.Placeholder() != "" || f.m.queuedCount() != 0 || len(f.m.queuedRefs()) != 0 {
			t.Fatalf("select=%v: placeholder %q count %d", selectFlow, f.m.comp.Placeholder(), f.m.queuedCount())
		}
		f.key("up")
		f.key("enter")
		if f.m.comp.Value() != "" || f.m.queueSelIndex() != -1 || removed(link) != "" {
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
	if !strings.Contains(scr, f.m.g.Prompt+" fix a") || strings.Contains(scr, "task_notification") || strings.Count(scr, "Queued") != 1 {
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

	f, link = queueFixture(t, false)
	queuedNotice(f, "n1", 3)
	f.key("up")
	if got := f.m.comp.Value(); got != "fix a\nfix b" || removed(link) != "q1,q2" {
		t.Fatalf("take-back with a notice queued: %q removed %q", got, removed(link))
	}

	f, link = queueFixture(t, true)
	queuedNotice(f, "n1", 3)
	f.key("up")
	if f.m.queueSelIndex() != 1 || f.m.queuedRefs()[1].id != "q2" {
		t.Fatalf("selection with a notice queued: sel %d", f.m.queueSelIndex())
	}
}

// The source may come with the event payload only (the turn itself was
// not fetched).
func TestQueuedNoticeSourceFromPayload(t *testing.T) {
	f, _ := queueFixture(t, false)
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
	for _, bad := range []string{f.m.g.Prompt + " <task_notification", f.m.g.Prompt + " [sxh automated", "<task_notification"} {
		if strings.Contains(scr, bad) {
			t.Fatalf("a delivered notice renders as a user prompt (%q):\n%s", bad, scr)
		}
	}
	if !strings.Contains(scr, `Agent "Survey the parser" finished`) || !strings.Contains(scr, "[sxh automated notice] something happened") {
		t.Fatalf("notice rows missing:\n%s", scr)
	}
	for _, e := range f.m.sessionPrompts() {
		if strings.Contains(e.Text, "task_notification") || strings.Contains(e.Text, "automated notice") {
			t.Fatalf("a notice entered the prompt history: %q", e.Text)
		}
	}
}
