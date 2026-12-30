package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/btw"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// btwFixture scripts session.side_query.
func btwFixture(_ bool) func(t *testing.T) *fixture {
	return func(t *testing.T) *fixture {
		return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
			l.Handle("session.side_query", func(p any) (any, error) {
				var q struct {
					QueryID string `json:"query_id"`
				}
				_ = daemonlink.Params(daemonlink.FakeCall{Args: []any{p}}, &q)
				return map[string]any{"query_id": q.QueryID, "answer": "Add returns a+b; it lives in calc.go.", "model": "sxh-fake-1"}, nil
			})
			l.Respond("session.side_query.cancel", map[string]any{"cancelled": true})
		}, "side_query", "session_fork", "agent_fork_directive")
	}
}

func TestGoldenBtwAnswer(t *testing.T) {
	goldens(t, "btw-answer", btwFixture(false), func(f *fixture) { f.command("/btw what does Add do?") })
}

func TestBtwAnswerCopyAndClose(t *testing.T) {
	got := fakeNativeCopy(t, nil)
	f := btwFixture(false)(t)
	f.command("/btw what does Add do?")
	f.mustContain("/btw what does Add do?", "Add returns a+b; it lives in calc.go.", "c to copy · f to fork · esc to close")
	var p struct {
		SessionID string `json:"session_id"`
		Question  string `json:"question"`
		QueryID   string `json:"query_id"`
	}
	lastParams(t, f.link, "session.side_query", &p)
	if p.SessionID != "ses-1" || p.Question != "what does Add do?" || !strings.HasPrefix(p.QueryID, "sq_tui_") {
		t.Fatalf("params %+v", p)
	}
	if n := len(f.m.s.Items()); n != 0 {
		t.Fatalf("the side answer reached the transcript: %d items", n)
	}
	f.key("c")
	if len(*got) != 1 || (*got)[0] != "Add returns a+b; it lives in calc.go." {
		t.Fatalf("clipboard %q", *got)
	}
	f.key("esc")
	if f.m.dlg.Get(btw.ID) != nil {
		t.Fatal("Esc did not close the panel")
	}
	if len(f.link.CallsTo("session.side_query.cancel")) != 0 {
		t.Fatal("a finished query was cancelled")
	}
}

// Claude Code 2.1.341 (live, docs/cc-parity/captures/cc-2.1.341/btw-pane):
// the pane replaces the composer and the footer; typed keys go to it and
// are dropped, c still copies.
func TestBtwPaneTakesTypedKeys(t *testing.T) {
	got := fakeNativeCopy(t, nil)
	f := btwFixture(false)(t)
	f.command("/btw what does Add do?")
	f.typeText("qwo") // (space would close it, as Enter and Esc)
	if f.m.comp.Value() != "" || f.m.dlg.Get(btw.ID) == nil {
		t.Fatalf("composer %q, panel %v", f.m.comp.Value(), f.m.dlg.Get(btw.ID))
	}
	f.key("c")
	if f.m.comp.Value() != "" || len(*got) != 1 {
		t.Fatalf("composer %q, copies %d", f.m.comp.Value(), len(*got))
	}
	scr := f.screen()
	if strings.Contains(scr, "❯") || strings.Contains(scr, "for shortcuts") || !strings.Contains(scr, "▔▔▔") {
		t.Fatalf("composer or footer shown, or no ▔ rule:\n%s", scr)
	}
}

func TestBtwStreamsAndCancelsOnEsc(t *testing.T) {
	f := btwFixture(false)(t)
	// Run the command without its RPC: the query stays in flight.
	_ = f.m.sideQuery("what does Add do?")
	f.mustContain("Answering…")
	p, _ := f.m.dlg.Get(btw.ID).(*btw.Panel)
	if p == nil || !strings.HasPrefix(p.QueryID, "sq_tui_") {
		t.Fatalf("panel %+v", p)
	}
	f.emit(f.eph("side_query.delta", map[string]any{"query_id": "other", "delta": "NOT MINE"}))
	f.emit(f.eph("side_query.delta", map[string]any{"query_id": p.QueryID, "delta": "Add returns "}))
	f.emit(f.eph("side_query.delta", map[string]any{"query_id": p.QueryID, "delta": "a+b"}))
	// Claude Code 2.1.353 (live, captures cc-2.1.353/btw/cc-120-stream-*):
	// `Answering…` stays until the answer is whole; no partial text.
	f.mustContain("Answering…")
	if scr := f.screen(); strings.Contains(scr, "NOT MINE") || strings.Contains(scr, "Add returns") || strings.Contains(scr, "c to copy") {
		t.Fatalf("partial or foreign text shown, or copy offered, while the answer streams:\n%s", scr)
	}
	if p.Answer != "Add returns a+b" {
		t.Fatalf("streamed text kept: %q", p.Answer)
	}
	f.key("esc")
	var c struct {
		QueryID string `json:"query_id"`
	}
	lastParams(t, f.link, "session.side_query.cancel", &c)
	if c.QueryID != p.QueryID {
		t.Fatalf("cancel %+v", c)
	}
}

func TestBtwTypingThenEscCancels(t *testing.T) {
	f := btwFixture(false)(t)
	_ = f.m.sideQuery("what does Add do?")
	f.typeText("x")
	if f.m.comp.Value() != "" || f.m.dlg.Get(btw.ID) == nil {
		t.Fatalf("x reached the composer %q or closed the pane", f.m.comp.Value())
	}
	f.key("esc")
	if f.m.dlg.Get(btw.ID) != nil || len(f.link.CallsTo("session.side_query.cancel")) != 1 {
		t.Fatalf("panel %v, cancels %d", f.m.dlg.Get(btw.ID), len(f.link.CallsTo("session.side_query.cancel")))
	}
}

func TestBtwForkAndGates(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.side_query", map[string]any{"query_id": "q", "answer": "Add returns a+b.", "model": "sxh-fake-1"})
		l.Respond("agent.fork", map[string]any{"child_session_id": "ses_child9f3a", "name": "what-does-add"})
	}), append([]string{"side_query", "agent_fork_directive"}, recFeatures...)...)
	conversation(f, 1)
	f.command("/btw what does Add do?")
	f.key("f")
	var p struct {
		Directive string              `json:"directive"`
		Extra     []map[string]string `json:"extra_messages"`
	}
	lastParams(t, f.link, "agent.fork", &p)
	// D346-26: the question and its answer, and the question as the
	// directive, which tells sxh-daemon to send the question once and
	// the pick-up reminder (S346-31).
	if p.Directive != "what does Add do?" || len(p.Extra) != 2 || p.Extra[0]["role"] != "user" || p.Extra[0]["text"] != "what does Add do?" ||
		p.Extra[1]["role"] != "assistant" || p.Extra[1]["text"] != "Add returns a+b." {
		t.Fatalf("agent.fork %+v", p)
	}
	if f.m.dlg.Get(btw.ID) != nil {
		t.Fatal("panel stayed")
	}
	// 2.1.353 (live): `❯ /btw what does Add do?` / `⎿ ⑂ forked
	// what-does-add (9f3a)`.
	wantRecord(t, f, "btw", "what does Add do?", "⑂ forked what-does-add (9f3a)", "system", false)

	g := newTUI4Fixture(t, nil)
	g.command("/btw hi")
	if !strings.Contains(g.toastText(), "side_query") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
	h := newTUI4Fixture(t, withRecords(nil), append([]string{"side_query"}, recFeatures...)...)
	h.command("/btw")
	wantRecord(t, h, "btw", "", "Usage: /btw <your question>", "system", false)
}

// CMD-26: Esc or Ctrl+C while a fork runs aborts it (Claude Code): the
// panel reports the abort, the forked agent is stopped when agent.fork
// answers, and nothing is recorded.
func TestBtwForkAbort(t *testing.T) {
	p := btw.New("q1", "q", true)
	p.Answer, p.Done = "a", true
	_, cmd := p.HandleAction(dialogs.Env{}, btw.ActFork, "f")
	if cmd == nil || !p.Forking() {
		t.Fatal("f did not start a fork")
	}
	_, cmd = p.HandleAction(dialogs.Env{}, keymap.AppEscape, "esc")
	found := false
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, sub := range msg {
				run(sub)
			}
		case btw.Closed:
			found = found || msg.AbortFork
		}
	}
	run(cmd)
	if !found {
		t.Fatal("Esc while forking did not abort the fork")
	}

	var f *fixture
	f = newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.side_query", map[string]any{"query_id": "q", "answer": "Add returns a+b.", "model": "sxh-fake-1"})
		l.Handle("agent.fork", func(any) (any, error) {
			// Esc arrives while agent.fork runs.
			f.m.s.SetExt(extBtwForkAborted, true)
			return map[string]any{"child_session_id": "ses_child9f3a", "name": "what does Add do?"}, nil
		})
		l.Respond("agent.cancel", map[string]any{"cancelled": true})
	}), append([]string{"side_query", "agent_fork_directive"}, recFeatures...)...)
	conversation(f, 1)
	f.command("/btw what does Add do?")
	f.key("f")
	var c struct {
		SessionID string `json:"session_id"`
	}
	lastParams(t, f.link, "agent.cancel", &c)
	if c.SessionID != "ses_child9f3a" {
		t.Fatalf("agent.cancel %+v", c)
	}
	if n := len(f.link.CallsTo("session.record_local_command")); n != 0 {
		t.Fatalf("an aborted fork was recorded (%d records)", n)
	}
}

// CMD-81: mid-turn the spinner row stays right above the pane's rule; a
// permission request that arrives while the pane is up waits under it,
// the pane says so (and the spinner goes), and it shows once Esc closes
// the pane (Claude Code 2.1.341, live:
// docs/cc-parity/captures/cc-2.1.341/btw-pane/request-waits-under-pane.txt).
func TestBtwPaneMidTurnSpinnerAndWaitingRequest(t *testing.T) {
	f := btwFixture(false)(t)
	tips(f.m).next = &builtinTips[0] // as after an earlier turn
	startTurn(f, "turn-1", "run the tests", 1)
	f.command("/btw what does Add do?")
	scr := f.screen()
	lines := strings.Split(scr, "\n")
	rule := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "▔▔▔") {
			rule = i
		}
	}
	// The spinner row, then its tip, right above the rule (Claude Code
	// 2.1.341 keeps the live rows above a pane opened mid-turn).
	if rule < 2 || !strings.Contains(lines[rule-2], "Tailing…") || !strings.Contains(lines[rule-1], "Tip:") {
		t.Fatalf("no spinner and tip rows right above the rule:\n%s", scr)
	}
	if strings.Contains(scr, "❯ \n") || strings.Contains(scr, "esc to interrupt") {
		t.Fatalf("composer or footer under the pane:\n%s", scr)
	}
	start := f.clock.Now()
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "operation": "execute", "state": "PENDING", "expires_at": start.Add(10 * time.Minute).UnixNano()})
	f.emit(perm, f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnWaitingForApproval}))
	f.mustContain(btw.WaitingNote, "Add returns a+b")
	if s := f.screen(); strings.Contains(s, "Do you want to proceed?") || strings.Contains(s, "Tailing…") {
		t.Fatalf("the request jumped over the pane:\n%s", s)
	}
	if top := f.m.dlg.Top(); top == nil || top.ID() != btw.ID {
		t.Fatalf("top dialog %v", top)
	}
	f.key("esc")
	f.mustContain("Do you want to proceed?")
	if strings.Contains(f.screen(), btw.WaitingNote) {
		t.Fatal("note stayed")
	}
}

// CMD-130 (Claude Code 2.1.351 to 2.1.353, live: captures
// cc-2.1.353/btw/cc-120-fork-midturn-*): a side question asked while a
// turn ran reports its fork on the notifications row and records
// nothing, also when the turn has ended by then.
func TestBtwForkAskedMidTurnIsANotice(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.side_query", map[string]any{"query_id": "q", "answer": "Add returns a+b.", "model": "sxh-fake-1"})
		l.Respond("agent.fork", map[string]any{"child_session_id": "ses_child9f3a", "name": "what-does-add"})
	}), append([]string{"side_query", "agent_fork_directive"}, recFeatures...)...)
	conversation(f, 1)
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t9"}))
	f.command("/btw what does Add do?")
	p, _ := f.m.dlg.Get(btw.ID).(*btw.Panel)
	if p == nil || !p.MidTurn {
		t.Fatalf("panel %+v", p)
	}
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t9"}))
	if f.m.busy() {
		t.Fatal("the turn still runs")
	}
	f.key("f")
	if f.m.dlg.Get(btw.ID) != nil {
		t.Fatal("panel stayed")
	}
	if got := f.toastText(); got != "⑂ forked what-does-add (9f3a)" {
		t.Fatalf("notice %q", got)
	}
	if n := len(f.link.CallsTo("session.record_local_command")); n != 0 {
		t.Fatalf("%d records", n)
	}
}

// CMD-130 (2.1.353, live: cc-120-error.ansi, cc-120-tool-call.ansi,
// cc-120-empty.ansi): a synthetic answer (a failed request, a tool
// call) is plain text that can be copied but not forked and is not kept
// in the history; an empty reply is `✘ No response received`.
func TestBtwSyntheticAndEmptyAnswers(t *testing.T) {
	answer := map[string]any{"query_id": "q", "answer": "(API error: 400 stub says no)", "model": "m", "synthetic": true}
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("session.side_query", func(any) (any, error) { return answer, nil })
	}, "side_query", "agent_fork_directive")
	conversation(f, 1)
	f.command("/btw will it fail?")
	scr := f.screen()
	if !strings.Contains(scr, "    (API error: 400 stub says no)") || !strings.Contains(scr, "  c to copy · esc to close") || strings.Contains(scr, "f to fork") {
		t.Fatalf("synthetic answer:\n%s", scr)
	}
	f.key("f")
	if len(f.link.CallsTo("agent.fork")) != 0 || len(f.m.btwHistory()) != 0 {
		t.Fatalf("forked (%d) or kept in the history (%d)", len(f.link.CallsTo("agent.fork")), len(f.m.btwHistory()))
	}
	f.key("esc")
	answer = map[string]any{"query_id": "q", "answer": "", "model": "m"}
	f.command("/btw say nothing")
	scr = f.screen()
	if !strings.Contains(scr, "    ✘ No response received") || !strings.Contains(scr, "\n  esc to close") || strings.Contains(scr, "c to copy") {
		t.Fatalf("empty reply:\n%s", scr)
	}
}

// CMD-130 (2.1.353, live: cc-120-idle-answer.ansi): the answer is drawn
// as an assistant message's text is: bold, italic and a boxed table.
func TestBtwAnswerIsFullMarkdown(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.side_query", map[string]any{"query_id": "q", "model": "m",
			"answer": "The codeword is **marmalade** with *emphasis*.\n\n| a | b |\n|---|---|\n| 1 | 2 |"})
	}, "side_query")
	f.command("/btw what is the codeword")
	scr := f.screen()
	for _, want := range []string{"    The codeword is marmalade with emphasis.", "    ┌─────┬─────┐", "    │ 1   │ 2   │", "    └─────┴─────┘"} {
		if !strings.Contains(scr, want) {
			t.Errorf("no %q in:\n%s", want, scr)
		}
	}
	lines, _ := f.m.Render(f.m.w, f.m.h)
	if raw := strings.Join(lines, "\n"); !strings.Contains(raw, "\x1b[1mmarmalade") || !strings.Contains(raw, "\x1b[3memphasis") {
		t.Errorf("no bold or italic run:\n%q", raw)
	}
}
