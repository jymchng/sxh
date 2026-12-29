package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

var t0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func env(g *term.GlyphSet) dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: g, Keys: keymap.Default(), Now: t0,
		Gate: func(n string) bool { return n == "permission_grants" }}
}

func plain(lines []string) string {
	for i, l := range lines {
		lines[i] = strings.TrimRight(ansi.Strip(l), " ")
	}
	return strings.Join(lines, "\n")
}

func entries() []Entry {
	ago := func(d time.Duration) time.Time { return t0.Add(-d) }
	return []Entry{
		{SessionID: "a", Name: "idle one", Status: StatusIdle, LastActivityAt: ago(time.Hour)},
		{SessionID: "b", Name: "wants approval", Status: StatusNeedsInput, NeedsInput: true, PendingApprovals: 2, TurnID: "tb", Activity: "approve Bash: make", LastActivityAt: ago(time.Minute)},
		{SessionID: "c", Name: "busy", Status: StatusRunning, TurnID: "tc", Activity: "Reading go.mod", CreatedAt: ago(5 * time.Minute), UpdatedAt: ago(30 * time.Second)},
		{SessionID: "d", Name: "broke", Status: StatusFailed, Activity: "provider error", UpdatedAt: ago(2 * time.Hour)},
		{SessionID: "e", Name: "queued", Status: StatusQueued, CreatedAt: ago(time.Minute)},
	}
}

func TestGroupOf(t *testing.T) {
	// Claude Code's groups: a failed or interrupted session is Completed
	// (owner decision 2026-12-04).
	for _, c := range []struct {
		e    Entry
		want Group
	}{
		{Entry{Status: StatusNeedsInput}, GroupNeedsYou},
		{Entry{Status: StatusRunning, ChildrenNeedingInput: 1}, GroupNeedsYou},
		{Entry{Status: StatusRunning}, GroupRunning},
		{Entry{Status: StatusQueued}, GroupRunning},
		{Entry{Status: StatusFailed}, GroupIdle},
		{Entry{Status: StatusInterrupted}, GroupIdle},
		{Entry{Status: StatusIdle}, GroupIdle},
		// Claude Code has no stalled signal: the turn stays at work.
		{Entry{Status: StatusRunning, Stalled: true}, GroupRunning},
		// overview_working: at work without a turn of its own.
		{Entry{Status: StatusWorking}, GroupRunning},
		{Entry{Status: StatusWorking, Busy: true}, GroupRunning},
		{Entry{Status: StatusStopped}, GroupIdle},
		{Entry{Status: StatusIdle, BackgroundShells: 1}, GroupIdle},
	} {
		if got := groupOf(&c.e); got != c.want {
			t.Errorf("%+v: %v, want %v", c.e.Status, got, c.want)
		}
	}
	if GroupNeedsYou.String() != "Needs input" || GroupRunning.String() != "Working" || GroupIdle.String() != "Completed" {
		t.Error("group names are not Claude Code's")
	}
}

func TestReasonChipsAndAge(t *testing.T) {
	if got := reasonChip(&Entry{PendingApprovals: 3}); got != "approval ×3" {
		t.Error(got)
	}
	if got := reasonChip(&Entry{PendingInteractions: 1}); got != "question" {
		t.Error(got)
	}
	if got := reasonChip(&Entry{Status: StatusRunning, Stalled: true}); got != "" {
		t.Error("a stalled chip:", got)
	}
	for d, want := range map[time.Duration]string{-time.Second: "0s", 41 * time.Second: "41s", 5 * time.Minute: "5m", 3 * time.Hour: "3h", 50 * time.Hour: "2d"} {
		if got := FormatAge(d); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
}

func TestHubGroupsGlyphsAndCounts(t *testing.T) {
	h := New(Options{Workspace: "/w", CanSubmit: true, CanApprove: true, Motion: anim.MotionFull})
	h.SetOverview(entries(), "", t0, false)
	out := plain(h.View(env(term.Unicode), 100, 30))
	for _, want := range []string{"1 awaiting input · 2 working · 2 completed", "Needs input", "✻ wants approval", "approval ×2", "∙ broke", "Working", "✻ queued", "Completed", "∙ idle one", "refreshing every 2s"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if i, j, k := strings.Index(out, "Needs input"), strings.Index(out, "Working"), strings.Index(out, "Completed"); i > j || j > k {
		t.Error("the groups are not Needs input, Working, Completed")
	}
	if h.Title() != "1 awaiting input · sxh agents" {
		t.Errorf("title %q", h.Title())
	}
	ascii := plain(h.View(env(term.ASCIIGlyphs), 100, 30))
	for _, want := range []string{"! wants approval", "x broke", "* queued", ". idle one"} {
		if !strings.Contains(ascii, want) {
			t.Errorf("ASCII view lacks %q:\n%s", want, ascii)
		}
	}
	for _, r := range ascii {
		if r > 127 && r != '×' && r != '·' {
			t.Errorf("non-ASCII %q in ASCII view", r)
			break
		}
	}
	reduced := New(Options{Motion: anim.MotionReduced})
	es := entries()
	for i := range es {
		if es[i].Name == "busy" {
			es[i].LastActivityAt = t0 // active: the row would spin
		}
	}
	reduced.SetOverview(es, "", t0, false)
	if out := plain(reduced.View(env(term.Unicode), 100, 30)); !strings.Contains(out, "● busy") {
		t.Errorf("reduced motion glyph:\n%s", out)
	}
	if reduced.Animating(t0) {
		t.Error("reduced motion animates")
	}
}

func TestHubLiveSaysNoPolling(t *testing.T) {
	h := New(Options{Live: true})
	h.SetOverview(entries(), "", t0, false)
	if out := plain(h.View(env(term.Unicode), 100, 30)); strings.Contains(out, "refreshing every") {
		t.Errorf("live hub says it polls:\n%s", out)
	}
}

func TestHubErrorAndFallback(t *testing.T) {
	h := New(Options{})
	h.SetOverview(nil, "connection refused", t0, false)
	if out := plain(h.View(env(term.Unicode), 80, 24)); !strings.Contains(out, "connection refused") {
		t.Errorf("error not shown:\n%s", out)
	}
	list := []state.SessionInfo{{ID: "x", Name: "listed", Status: "ACTIVE", UpdatedAt: t0}}
	aps := []state.Approval{{ID: "ap", SessionID: "x", Tool: "Bash", State: state.ApprovalPending, CreatedAt: t0.Add(-time.Minute)}}
	es := FromSessions(list, aps)
	if len(es) != 1 || es[0].PendingApprovals != 1 || groupOf(&es[0]) != GroupNeedsYou {
		t.Fatalf("fallback entries %+v", es)
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	var mod tea.KeyMod
	if strings.HasPrefix(k, "alt+") {
		mod, k = tea.ModAlt, strings.TrimPrefix(k, "alt+")
	}
	if strings.HasPrefix(k, "ctrl+") {
		mod, k = mod|tea.ModCtrl, strings.TrimPrefix(k, "ctrl+")
	}
	codes := map[string]rune{"home": tea.KeyHome, "down": tea.KeyDown, "up": tea.KeyUp, "right": tea.KeyRight,
		"esc": tea.KeyEscape, "enter": tea.KeyEnter, "space": tea.KeySpace}
	if c, ok := codes[k]; ok {
		msg := tea.KeyPressMsg{Code: c, Mod: mod}
		if k == "space" {
			msg.Text = " "
		}
		return msg
	}
	msg := tea.KeyPressMsg{Code: []rune(k)[0], Mod: mod}
	if mod == 0 {
		msg.Text = k
	}
	return msg
}

// key delivers a key the way the app does: bound actions first, then
// HandleKey; it returns the emitted intent, if any.
func key(h *Hub, e dialogs.Env, k string) tea.Msg {
	msg := keyMsg(k)
	var cmd tea.Cmd
	handled := false
	if r := e.Keys.Resolve(h.Contexts(), msg, t0); r.Action != "" {
		handled, cmd = h.HandleAction(e, r.Action, r.Key)
	}
	if !handled {
		_, cmd = h.HandleKey(e, msg)
	}
	if cmd != nil {
		return cmd()
	}
	return nil
}

func TestHubKeysEmitIntents(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CanApprove: true, CameFrom: "a", CameFromTitle: "idle one"})
	h.SetOverview(entries(), "", t0, false)
	if h.Selected() != "a" {
		t.Fatalf("the session the user came from is not selected: %q", h.Selected())
	}
	if m := key(h, e, "home"); m != nil {
		t.Fatalf("home emitted %T", m)
	}
	// Needs input: b waits for an approval (d failed: Completed).
	if h.Selected() != "b" {
		t.Fatalf("home selected %q", h.Selected())
	}
	if m, ok := key(h, e, "space").(PeekIntent); !ok || m.SessionID != "b" {
		t.Fatalf("space: %#v", m)
	}
	h.SetPeek(PeekData{SessionID: "b", Approvals: []state.Approval{{ID: "ap", SessionID: "b", Tool: "Bash", State: state.ApprovalPending,
		Input: json.RawMessage(`{"command":"make"}`), Scopes: []string{"once", "session"}}}})
	if d, ok := key(h, e, "s").(DecideIntent); !ok || !d.Approve || d.Scope != "session" || d.ApprovalID != "ap" {
		t.Fatalf("s: %#v", d)
	}
	if d, ok := key(h, e, "r").(DecideIntent); !ok || d.Approve {
		t.Fatalf("r: %#v", d)
	}
	key(h, e, "esc")
	if h.PeekOpen() != "" {
		t.Fatal("esc kept the peek")
	}
	if m, ok := key(h, e, "right").(AttachIntent); !ok || m.SessionID != "b" {
		t.Fatalf("right: %#v", m)
	}
	key(h, e, "down") // the Running header is a row too (Enter folds it)
	if h.Selected() != "§h:running" {
		t.Fatalf("down: %q", h.Selected())
	}
	key(h, e, "down")
	if h.Selected() != "c" {
		t.Fatalf("down: %q", h.Selected())
	}
	if m, ok := key(h, e, "ctrl+x").(StopIntent); !ok || m.SessionID != "c" || m.TurnID != "tc" {
		t.Fatalf("ctrl+x: %#v", m)
	}
	if m, ok := key(h, e, "ctrl+x").(DeleteIntent); !ok || m.SessionID != "c" {
		t.Fatalf("ctrl+x ctrl+x: %#v", m)
	}
	if _, ok := key(h, e, "alt+l").(RefreshIntent); !ok {
		t.Fatal("alt+l did not refresh")
	}
	key(h, e, "alt+f")
	if !strings.Contains(plain(h.View(e, 100, 30)), "forking needs daemon fork support") {
		t.Fatal("fork gate hint missing")
	}
	key(h, e, "alt+down")
	if h.Selected() != "§h:idle" {
		t.Fatalf("alt+down landed on %q, want the Idle header", h.Selected())
	}
	for _, r := range "run the linter" {
		key(h, e, string(r))
	}
	if m, ok := key(h, e, "enter").(DispatchIntent); !ok || m.Text != "run the linter" || m.Attach {
		t.Fatalf("enter: %#v", m)
	}
	if h.Input() != "" { // sent: the input is free for the next task
		t.Fatalf("input kept after dispatch: %q", h.Input())
	}
	// Claude Code: the first Esc on a typed task says `esc again to
	// clear`, the second clears it, any other key forgets the first.
	key(h, e, "z")
	if m := key(h, e, "esc"); m != nil || h.Input() != "z" {
		t.Fatalf("first esc with input: %#v, input %q", m, h.Input())
	}
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "\n  esc again to clear") {
		t.Fatalf("no `esc again to clear` footer:\n%s", out)
	}
	key(h, e, "y")
	if m := key(h, e, "esc"); m != nil || h.Input() != "zy" {
		t.Fatalf("esc after another key cleared at once: %#v, input %q", m, h.Input())
	}
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "enter to create · esc×2 to clear · ctrl+f to find") && !strings.Contains(out, "esc again to clear") {
		t.Fatalf("footer while typing:\n%s", out)
	}
	if m := key(h, e, "esc"); m != nil || h.Input() != "" {
		t.Fatalf("second esc: %#v, input %q", m, h.Input())
	}
	if m, ok := key(h, e, "esc").(LeaveIntent); !ok || m.Quit {
		t.Fatalf("esc: %#v", m)
	}
}

func TestHubObserverCannotAct(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{})
	h.SetOverview(entries(), "", t0, false)
	key(h, e, "home")
	key(h, e, "space")
	h.SetPeek(PeekData{SessionID: "b", Approvals: []state.Approval{{ID: "ap", SessionID: "b", State: state.ApprovalPending}}})
	if m := key(h, e, "a"); m != nil {
		t.Fatalf("observer decided: %#v", m)
	}
	if !strings.Contains(plain(h.View(e, 100, 30)), "deciding needs the approver role") {
		t.Fatal("role hint missing")
	}
	key(h, e, "esc")
	for _, r := range "do it" {
		key(h, e, string(r))
	}
	if m := key(h, e, "enter"); m != nil {
		t.Fatalf("observer dispatched: %#v", m)
	}
}

// ---- transcript rows ----

type fx struct {
	t   *testing.T
	s   *state.Session
	seq int64
}

func newFx(t *testing.T) *fx {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "S1", Name: "calc"}})
	return &fx{t: t, s: s}
}

func (f *fx) ev(typ string, payload any, it *state.Item, turn *state.Turn) {
	f.t.Helper()
	f.seq++
	raw, _ := json.Marshal(payload)
	ch := f.s.Apply(state.Event{Envelope: events.Envelope{Type: typ, Sequence: f.seq, SessionID: "S1", OccurredAt: t0, Payload: raw}, Item: it, Turn: turn})
	if ch.Gap != nil {
		f.t.Fatalf("%s: gap", typ)
	}
}

func (f *fx) item(id, turn, typ string, content any) {
	raw, _ := json.Marshal(content)
	f.ev("message.created", map[string]any{"item_id": id, "turn_id": turn, "type": typ},
		&state.Item{ID: id, SessionID: "S1", TurnID: turn, Type: typ, Seq: f.seq + 1, Content: raw, CreatedAt: t0}, nil)
}

func (f *fx) turn(id string, meta map[string]string, status string) {
	start := t0.Add(-10 * time.Second)
	tr := &state.Turn{ID: id, SessionID: "S1", Status: status, StartedAt: &start, CreatedAt: start, Metadata: meta}
	typ := "turn.started"
	if status == state.TurnCompleted {
		tr.CompletedAt = &t0
		typ = "turn.completed"
	}
	f.ev(typ, map[string]any{"turn_id": id}, nil, tr)
}

func (f *fx) render(w int, detailed bool) string {
	m := transcript.New()
	m.Sync(f.s, state.Change{Session: true})
	return plain(m.View(f.s, w, 60, transcript.Options{Theme: theme.Default(), Glyphs: term.Unicode, Now: t0, Motion: anim.MotionReduced, Detailed: detailed}))
}

func TestRowsTaskToolAndInbound(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "count lines"})
	f.item("c", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "Agent", "arguments": map[string]any{"description": "Count lines", "subagent_type": "Explore"}})
	f.ev("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "t1", "description": "Count lines", "subagent_type": "Explore"}, nil, nil)
	f.ev("subagent.progress", map[string]any{"child_session_id": "ch", "activity": "Reading long.txt", "tokens": 2500}, nil, nil)
	out := f.render(80, false)
	for _, want := range []string{"Explore(Count lines)", "Reading long.txt", "2.5k tokens"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	f.ev("subagent.completed", map[string]any{"child_session_id": "ch", "call_id": "k1", "status": "completed", "result_preview": "400 lines", "duration_ms": 15000,
		"usage": map[string]any{"input_tokens": 3000, "output_tokens": 500, "tool_calls": 7}}, nil, nil)
	f.item("r", "t1", state.ItemToolResult, map[string]any{"call_id": "k1", "output": map[string]any{"output": "400 lines"}})
	f.item("m", "t1", state.ItemInbound, map[string]any{"message_id": "m1", "from_label": "reviewer", "relation": "peer", "text": "LGTM"})
	out = f.render(80, false)
	for _, want := range []string{"Done (7 tool uses", "Message from @reviewer · LGTM"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// Expanded (ctrl+o): Claude Code's form, `› Message from <name>`
	// with no `@`, relation or hint, then the whole text two columns in
	// (knowledge 06 "The expanded form of a subagent's message").
	f.item("m2", "t1", state.ItemInbound, map[string]any{"message_id": "m2", "from_label": "general-purpose", "relation": "child", "text": "## Report\n\nAll done."})
	out = f.render(80, true)
	if !strings.Contains(out, "› Message from general-purpose\n  ## Report\n\n  All done.") || strings.Contains(out, "Message from @general-purpose") ||
		strings.Contains(out, "general-purpose (subagent)") {
		t.Errorf("expanded message:\n%s", out)
	}
}

func TestRowsScheduleAndGoal(t *testing.T) {
	f := newFx(t)
	f.ev("schedule.created", map[string]any{"schedule_id": "sch_1", "schedule": map[string]any{"id": "sch_1", "prompt": "check CI", "interval_ms": 300000, "enabled": true}}, nil, nil)
	f.turn("t1", map[string]string{"source": "schedule", "trigger": "schedule", "schedule_id": "sch_1"}, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "check CI"})
	f.turn("t1", map[string]string{"source": "schedule", "trigger": "schedule", "schedule_id": "sch_1"}, state.TurnCompleted)
	f.turn("t2", map[string]string{"source": "system", "trigger": "goal_continue"}, state.TurnRunning)
	f.item("u2", "t2", state.ItemUser, map[string]any{"text": "Continue toward the goal: tests pass. Evaluator: 2 fail"})
	f.ev("goal.set", map[string]any{"condition": "tests pass"}, nil, nil)
	f.ev("goal.evaluated", map[string]any{"turn_id": "t2", "met": false, "reason": "2 tests fail"}, nil, nil)
	f.turn("t2", map[string]string{"source": "system", "trigger": "goal_continue"}, state.TurnCompleted)
	out := f.render(100, false)
	for _, want := range []string{"∷ Running scheduled task (", "◯ Goal not yet met… continuing"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// The continuation prompt is a hidden row (BG-31).
	for _, not := range []string{"Evaluator:", "Continuing toward the goal", "Continue toward the goal"} {
		if strings.Contains(out, not) {
			t.Errorf("continuation text %q shown:\n%s", not, out)
		}
	}
}

func TestRowsHeldNoticesExpand(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "hi"})
	f.item("h", "t1", ItemContext, map[string]any{"source": "turn_start_hook", "text": heldPrefix + "\nfirst notice\n\nsecond notice"})
	f.item("o", "t1", ItemContext, map[string]any{"source": "other", "text": "unrelated"})
	if out := f.render(80, false); !strings.Contains(out, "about 2 events since the last turn (ctrl+o to expand)") || strings.Contains(out, "first notice") {
		t.Errorf("collapsed:\n%s", out)
	}
	if out := f.render(80, true); !strings.Contains(out, "first notice") || !strings.Contains(out, "second notice") {
		t.Errorf("expanded:\n%s", out)
	}
}

// ---- footer ----

func TestPillsAndPanel(t *testing.T) {
	f := newFx(t)
	pill := func() string {
		b := f.s.Background()
		return PillText(b.RunningShells(), b.ActiveMonitors(), 0)
	}
	if p := Pills(pill(), len(PanelRows(f.s, ""))); len(p) != 0 {
		t.Fatalf("pills with nothing running: %v", p)
	}
	f.ev("process.started", map[string]any{"process_id": "p1", "command": "make"}, nil, nil)
	f.ev("monitor.started", map[string]any{"monitor_id": "m1", "process_id": "p2", "description": "watch"}, nil, nil)
	f.ev("subagent.started", map[string]any{"child_session_id": "c1", "description": "Look around", "subagent_type": "Explore", "background": true}, nil, nil)
	if p := Pills(pill(), len(PanelRows(f.s, ""))); len(p) != 2 {
		t.Fatal("no pills with work running")
	}
	rows := PanelRows(f.s, "")
	if len(rows) != 1 || rows[0].ChildID != "c1" {
		t.Fatalf("panel rows %+v", rows)
	}
	out := plain(PanelView(env(term.Unicode), f.s, 80, 6, "", "main", -1))
	if !strings.Contains(out, "main") || !strings.Contains(out, "Explore") {
		t.Fatalf("panel:\n%s", out)
	}
	f.ev("subagent.started", map[string]any{"child_session_id": "c2", "description": "Look again", "subagent_type": "Explore", "background": true}, nil, nil)
	out = plain(PanelView(env(term.Unicode), f.s, 80, 1, "", "main", -1))
	if n := strings.Count(out, "\n") + 1; n > 3 || !strings.Contains(out, "1 more") {
		t.Fatalf("panel with maxRows 1 (%d lines):\n%s", n, out)
	}
}

func TestRowsSentMessage(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "tell the reviewer"})
	f.item("c", "t1", state.ItemToolCall, map[string]any{"call_id": "s1", "name": "SendMessage", "arguments": map[string]any{"to": "reviewer", "text": "ready"}})
	f.item("r", "t1", state.ItemToolResult, map[string]any{"call_id": "s1", "output": map[string]any{"output": "Queued for reviewer (2 waiting)."},
		"data": map[string]any{"message_id": "m1", "outcome": "queued", "to_session_id": "ses-r", "to_name": "reviewer", "queued_messages": 2}})
	f.item("c2", "t1", state.ItemToolCall, map[string]any{"call_id": "s2", "name": "SendMessage", "arguments": map[string]any{"to": "parent", "text": "done"}})
	f.item("r2", "t1", state.ItemToolResult, map[string]any{"call_id": "s2", "output": map[string]any{"output": "Resumed lead."},
		"data": map[string]any{"outcome": "resumed", "to_name": "lead"}})
	out := f.render(100, false)
	for _, want := range []string{"SendMessage(reviewer)", "Queued for @reviewer at its next tool round (2 waiting)", "SendMessage(parent)", "Resumed @lead"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

// TestRowsStillRunningAndStopTask: the turn summary names the shells and
// monitors still running (BG-01, BG-17); the stop tools read `Stop Task`
// (BG-18).
func TestRowsStillRunningAndStopTask(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "start the dev server and watch CI"})
	f.ev("process.started", map[string]any{"process_id": "p1", "command": "npm run dev"}, nil, nil)
	f.ev("process.started", map[string]any{"process_id": "p2", "command": "gh run watch"}, nil, nil)
	f.ev("monitor.started", map[string]any{"monitor_id": "m1", "process_id": "p2", "description": "CI status"}, nil, nil)
	f.turn("t1", nil, state.TurnCompleted)
	if out := f.render(100, false); !strings.Contains(out, "1 shell, 1 monitor still running") {
		t.Errorf("summary:\n%s", out)
	}
	for _, name := range []string{"TaskStop", "monitor_stop"} {
		if r, ok := transcript.LookupTool(name); !ok || r.Title != "Stop Task" {
			t.Errorf("%s renders as %q", name, r.Title)
		}
	}
}

// The row under `Stop Task` is what was stopped, cut at two lines and
// 160 cells (Claude Code 2.1.354).
func TestStopTaskRow(t *testing.T) {
	for _, tc := range []struct{ command, want string }{
		{"sleep 50; echo hi", "● Stop Task\n  ⎿  sleep 50; echo hi · stopped"},
		{"a\nb\nc", "● Stop Task\n  ⎿  a\n     b… · stopped"},
		{strings.Repeat("x", 200), strings.Repeat("x", 6) + "… · stopped"},
	} {
		f := newFx(t)
		f.turn("t1", nil, state.TurnRunning)
		f.item("c", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "TaskStop", "arguments": map[string]any{"task_id": "prc_1"}})
		out, _ := json.Marshal(map[string]any{"message": "Successfully stopped task: prc_1", "task_id": "prc_1", "task_type": "local_bash", "command": tc.command})
		f.item("r", "t1", state.ItemToolResult, map[string]any{"call_id": "k1", "output": map[string]any{"output": string(out)}})
		f.turn("t1", nil, state.TurnCompleted)
		got := strings.ReplaceAll(f.render(100, false), "\u00a0", " ")
		if !strings.Contains(got, tc.want) || strings.Contains(got, "prc_1") {
			t.Errorf("want %q in:\n%s", tc.want, got)
		}
	}
}

// TestPanelQueuedAndUnread: a child's panel row counts the messages
// waiting for it and marks an unread message from it (MSG-16).
func TestPanelQueuedAndUnread(t *testing.T) {
	f := newFx(t)
	f.ev("subagent.started", map[string]any{"child_session_id": "c1", "description": "Look around", "subagent_type": "Explore", "background": true}, nil, nil)
	f.ev("message.received", map[string]any{"message_id": "m1", "from_session_id": "c1", "from_label": "Explore", "relation": "child", "preview": "found it", "queued_messages": 0}, nil, nil)
	f.s.SetChildQueued("c1", 2)
	out := plain(PanelView(env(term.Unicode), f.s, 100, 6, "", "main", -1))
	if !strings.Contains(out, "2 queued · new message") {
		t.Fatalf("panel:\n%s", out)
	}
	f.s.MarkChildRead("c1")
	if out := plain(PanelView(env(term.Unicode), f.s, 100, 6, "", "main", -1)); strings.Contains(out, "new message") {
		t.Fatalf("read marker kept:\n%s", out)
	}
}

// The cursor sits on the input row whether or not a hint row is shown
// (owner report: it jumped to the rule below the input with a hint).
func TestCursorOnInputRowWithHint(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true})
	h.SetOverview(entries(), "", t0, false)
	for _, hint := range []string{"", "cannot remove the session you are attached to"} {
		h.Toast(hint, t0)
		lines := h.View(e, 80, 24)
		_, y, ok := h.Cursor(e, 80, 24)
		if !ok || !strings.Contains(plain(lines[y:y+1]), "describe a task") {
			t.Fatalf("hint %q: cursor row %d is %q, not the input", hint, y, lines[y])
		}
	}
}

// HUB-12, Claude Code 2.1.341 (live, hub-remove-own.txt): Ctrl+X works on
// the session the view was opened from too. The first press arms it
// (`ctrl+x to confirm`), the second asks the app to remove it; once the
// app removed it the row leaves, nothing is attached any more, and Esc
// leaves sxh naming the session to resume.
func TestStopOnCameFromSessionRemovesIt(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CameFrom: "a", CameFromTitle: "idle one", Attached: "a"})
	h.SetOverview(entries(), "", t0, false)
	if h.Selected() != "a" {
		t.Fatalf("selected %q", h.Selected())
	}
	if out := plain(h.View(e, 100, 24)); !strings.Contains(out, "enter to return · space to reply · ctrl+x to remove · ? for shortcuts") {
		t.Fatalf("footer of the attached session:\n%s", out)
	}
	if m := key(h, e, "ctrl+x"); m != nil {
		t.Fatalf("ctrl+x #1 on an idle attached session emitted %#v", m)
	}
	if out := plain(h.View(e, 100, 24)); !strings.Contains(out, "ctrl+x again to remove") || !strings.Contains(out, "ctrl+x to confirm") {
		t.Fatalf("first press did not arm:\n%s", out)
	}
	m := key(h, e, "ctrl+x")
	if d, ok := m.(DeleteIntent); !ok || d.SessionID != "a" {
		t.Fatalf("ctrl+x #2 emitted %#v, want DeleteIntent for a", m)
	}
	h.RemovedOwn("a")
	es := entries()
	h.SetOverview(es, "", t0, false) // the overview may still list it
	if out := plain(h.View(e, 100, 24)); strings.Contains(out, es[0].Name) || strings.Contains(out, "enter to return") {
		t.Fatalf("the removed session is still listed:\n%s", out)
	}
	if l, ok := key(h, e, "esc").(LeaveIntent); !ok || !l.Quit || l.Removed != "a" {
		t.Fatalf("esc after the removal: %#v", l)
	}
}

// Leaving sxh from the agents view (Ctrl+C twice, /exit) prints no
// resume line (Claude Code 2.1.341, live).
func TestLeaveFromViewIsSilent(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CameFrom: "a", Attached: "a"})
	h.SetOverview(entries(), "", t0, false)
	h.Interrupt(e)
	_, cmd := h.Interrupt(e)
	if cmd == nil {
		t.Fatal("ctrl+c twice did nothing")
	}
	if l, ok := cmd().(LeaveIntent); !ok || !l.Quit || !l.Silent {
		t.Fatalf("ctrl+c twice: %#v", l)
	}
	h, e = newHub(Options{CanSubmit: true, CameFrom: "a", Attached: "a"})
	typeIn(h, e, "/exit")
	if l, ok := kx(h, e, "enter").(LeaveIntent); !ok || !l.Quit || !l.Silent {
		t.Fatalf("/exit: %#v", l)
	}
}

// AGENT-06/11: a child waiting on its own shell shows the structured
// text with `since <clock>` and no counters; progress clears it.
func TestPanelWaitingOnShell(t *testing.T) {
	f := newFx(t)
	f.ev("subagent.started", map[string]any{"child_session_id": "c1", "description": "Build", "subagent_type": "Explore", "background": true}, nil, nil)
	f.ev("subagent.progress", map[string]any{"child_session_id": "c1", "activity": "Running make", "tokens": 4200}, nil, nil)
	since := time.Date(2026, 12, 3, 16, 23, 0, 0, time.Local)
	f.ev("subagent.waiting", map[string]any{"child_session_id": "c1", "activity": "waiting on 1 shell",
		"shells": 1, "since": since.UTC().Format(time.RFC3339Nano)}, nil, nil)
	out := plain(PanelView(env(term.Unicode), f.s, 100, 6, "", "main", -1))
	if !strings.Contains(out, "waiting on 1 shell · Build · since 4:23 PM") || strings.Contains(out, "tokens") {
		t.Fatalf("waiting row:\n%s", out)
	}
	f.ev("subagent.progress", map[string]any{"child_session_id": "c1", "activity": "Reading log"}, nil, nil)
	if out := plain(PanelView(env(term.Unicode), f.s, 100, 6, "", "main", -1)); strings.Contains(out, "since") || !strings.Contains(out, "◯ Explore  Build ") || strings.Contains(out, "Reading log") {
		// Claude Code 2.1.358 (live): the row names the agent's
		// description while it works, not what it does at the moment.
		t.Fatalf("after progress:\n%s", out)
	}
}

// AGENT-06: a child waiting for approval shows `▲ approval: <tool> ·
// waiting 40s`; a failed child stays 30 s after the server's end time
// and a successful one leaves at once.
func TestPanelApprovalAndLinger(t *testing.T) {
	f := newFx(t)
	f.ev("subagent.started", map[string]any{"child_session_id": "c1", "description": "Build", "subagent_type": "Explore", "background": true}, nil, nil)
	f.ev("subagent.started", map[string]any{"child_session_id": "c2", "description": "Lint", "subagent_type": "Explore", "background": true}, nil, nil)
	f.ev("subagent.attention", map[string]any{"child_session_id": "c1", "event": "permission.requested", "kind": "approval",
		"state": "requested", "approval_id": "a1", "tool": "Bash"}, nil, nil)
	e := env(term.Unicode)
	e.Now = t0.Add(40 * time.Second)
	if out := plain(PanelView(e, f.s, 100, 6, "", "main", -1)); !strings.Contains(out, "▲ approval: Bash · waiting 40s") {
		t.Fatalf("approval row:\n%s", out)
	}
	f.ev("subagent.completed", map[string]any{"child_session_id": "c1", "status": "failed", "error": "boom", "duration_ms": 1000}, nil, nil)
	f.ev("subagent.completed", map[string]any{"child_session_id": "c2", "status": "completed", "duration_ms": 1000}, nil, nil)
	at := func(d time.Duration) string {
		e := env(term.Unicode)
		e.Now = t0.Add(d)
		return plain(PanelView(e, f.s, 100, 6, "", "main", -1))
	}
	// Claude Code 2.1.337: the completed child leaves at once, the
	// failed one stays 30 s as `failed · <elapsed>`.
	if out := at(3 * time.Second); !strings.Contains(out, "Build") || !strings.Contains(out, "failed · ") || strings.Contains(out, "Lint") {
		t.Fatalf("at 3s:\n%s", out)
	}
	if out := at(10 * time.Second); !strings.Contains(out, "failed · ") {
		t.Fatalf("at 10s:\n%s", out)
	}
	if out := at(31 * time.Second); strings.Contains(out, "failed") {
		t.Fatalf("at 31s:\n%s", out)
	}
	if got := NextLinger(f.s, t0.Add(10*time.Second)); !got.Equal(t0.Add(FailedLinger)) {
		t.Fatalf("NextLinger = %v", got)
	}
	if n := len(PanelRows(f.s, "")); n != 0 {
		t.Fatalf("PanelRows without a clock keeps %d finished rows", n)
	}
}

// HUB-11, Claude Code 2.1.341 (live, hub-footer.txt): the footer starts
// with the window's permission mode in its colour (nothing in the default
// mode), a typed task reads `esc twice to clear`, and the first Esc's
// `esc again to clear` leaves after 800 ms. The ? grid has Claude Code's
// hints.
func TestFooterModeAndEsc(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CameFrom: "a", Attached: "a", Mode: "auto"})
	h.SetOverview(entries(), "", t0, false)
	foot := func() string { v := h.View(e, 100, 24); return v[len(v)-1] }
	if f := foot(); !strings.Contains(f, "\x1b[38;5;220m⏵⏵ auto mode") || !strings.Contains(plain([]string{f}), "⏵⏵ auto mode · enter to return · space to reply · ctrl+x to remove · ? for shortcuts") {
		t.Fatalf("auto footer: %q", f)
	}
	for mode, want := range map[string]string{"plan": "⏸ plan mode · ", "acceptEdits": "⏵⏵ accept edits · ", "bypassPermissions": "⏵⏵ bypass permissions · ", "dontAsk": "⏵⏵ don't ask · ", "default": "  enter to return"} {
		h.o.Mode = mode
		if f := plain([]string{foot()}); !strings.Contains(f, want) {
			t.Errorf("%s footer: %q", mode, f)
		}
	}
	h.o.Mode = "auto"
	typeIn(h, e, "abcdef")
	if f := plain([]string{foot()}); !strings.Contains(f, "⏵⏵ auto mode · enter to create · esc twice to clear · ctrl+f to find") {
		t.Fatalf("typed footer: %q", f)
	}
	e.Now = t0
	key(h, e, "esc")
	if f := plain([]string{foot()}); strings.TrimSpace(f) != "esc again to clear" {
		t.Fatalf("after one esc: %q", f)
	}
	if next := h.NextFrame(t0); !next.Equal(t0.Add(800 * time.Millisecond)) {
		t.Fatalf("next frame %v", next)
	}
	e.Now = t0.Add(800 * time.Millisecond)
	if f := plain([]string{foot()}); !strings.Contains(f, "esc twice to clear") {
		t.Fatalf("after 800 ms: %q", f)
	}
	key(h, e, "esc") // a first Esc again: the text stays
	if h.Input() != "abcdef" {
		t.Fatalf("a late second esc cleared the task")
	}
	key(h, e, "esc")
	if h.Input() != "" {
		t.Fatalf("two quick escs kept %q", h.Input())
	}
	h.shortcuts = true
	grid := plain(h.View(e, 100, 24))
	for _, want := range []string{"ctrl+r to rename", "ctrl+j to add a line", "ctrl+x to remove", "esc to quit", "? to close"} {
		if !strings.Contains(grid, want) {
			t.Errorf("grid lacks %q:\n%s", want, grid)
		}
	}
	for _, bad := range []string{"reorder", "f1 for all keys", "for newline", "esc to return"} {
		if strings.Contains(grid, bad) {
			t.Errorf("grid has %q:\n%s", bad, grid)
		}
	}
}

// HUB-16: with one session Claude Code 2.1.341 (live,
// hub-footer-menu.txt) still explains its three sections and keeps the
// paragraph, the row under its own section's description; a second
// session gives the plain list.
func TestHubLoneRowKeepsSections(t *testing.T) {
	e := env(term.Unicode)
	one := Entry{SessionID: "b", Name: "second prompt", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED", Activity: "OK.", CreatedAt: t0.Add(-time.Minute)}
	h := New(Options{Intent: true, CanSubmit: true})
	h.SetOverview([]Entry{one}, "", t0, false)
	out := plain(h.View(e, 100, 30))
	for _, want := range []string{"Needs input\n  Sessions that have a question", "Working\n  Sessions at work", "Completed\n  Finished sessions wait here for you to review\n", "A different way to work with sxh"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if r := rowOf(t, out, "second prompt"); !strings.Contains(r, "OK.") {
		t.Errorf("row %q", r)
	}
	if !strings.Contains(out, "review\n❯ ") || h.Selected() != "b" {
		t.Errorf("row not under Completed or not selected (%q):\n%s", h.Selected(), out)
	}
	two := one
	two.SessionID, two.Name = "c", "third"
	h.SetOverview([]Entry{one, two}, "", t0, false)
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "Sessions that have a question") || strings.Contains(out, "A different way") {
		t.Errorf("two rows keep the explanations:\n%s", out)
	}
}

// HUB-16, TERM-11: Claude Code 2.1.341's rows by height (live, 100 and
// 80 columns, captures cc-2.1.341/small and hub-footer-menu.txt): the
// screen's first row is empty; a short list keeps its rows and the
// header gives way from the top (a notice cut in part, or a header with
// one row left, shows empty rows). One session: the sections under it
// give way first ("Completed", then "Working", one empty row left above
// the paragraph), then the header, down to the session row, its empty
// row and the paragraph; shorter, the rows above the session go, then
// the sections. (Claude Code's own result depends on the order of the
// resizes before it; these are its rows on a first shrink from 30 rows.)
func TestHubLayoutByHeight(t *testing.T) {
	e := env(term.Unicode)
	o := headerOptions()
	o.Intent, o.CanSubmit, o.CameFrom, o.Moved = true, true, "a", true
	h := New(o)
	h.SetOverview([]Entry{{SessionID: "a", Name: "first prompt", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED", Activity: "OK.", AttachedClients: 1, NeedsInput: true, CreatedAt: t0.Add(-time.Minute)}}, "", t0, false)
	top := func(hgt, n int) []string {
		lines := strings.Split(plain(h.View(e, 100, hgt)), "\n")
		for i := range lines {
			lines[i] = strings.TrimSpace(lines[i])
			if r := []rune(lines[i]); len(r) > 12 {
				lines[i] = strings.TrimSpace(string(r[:12]))
			}
		}
		return lines[:n]
	}
	for _, c := range []struct {
		hgt  int
		want string
	}{
		{25, "|▄▀▀▀ ▀▄ ▄▀ █|▀▀▄   █   █▀|▀▀▀  ▄▀ ▀▄ ▀||Your session"},
		{23, "|▄▀▀▀ ▀▄ ▄▀ █|▀▀▄   █   █▀|▀▀▀  ▄▀ ▀▄ ▀||Your session|keep it runn||Needs input|Sessions tha|❯ ✻ first pr||Working|Sessions at||"},
		{22, "|▄▀▀▀ ▀▄ ▄▀ █|▀▀▄   █   █▀|▀▀▀  ▄▀ ▀▄ ▀||Your session|keep it runn||Needs input|Sessions tha|❯ ✻ first pr||Working|Sessions at|"},
		{20, "|▄▀▀▀ ▀▄ ▄▀ █|▀▀▄   █   █▀|▀▀▀  ▄▀ ▀▄ ▀||Your session|keep it runn||Needs input|Sessions tha|❯ ✻ first pr|||A different"},
		{17, "▀▀▄   █   █▀|▀▀▀  ▄▀ ▀▄ ▀||Your session|keep it runn||Needs input|Sessions tha|❯ ✻ first pr||A different"},
		{16, "||Your session|keep it runn||Needs input|Sessions tha|❯ ✻ first pr||A different"},
		{12, "|Needs input|Sessions tha|❯ ✻ first pr||A different"},
		{10, "|❯ ✻ first pr||A different"},
		{8, "|A different"},
	} {
		n := strings.Count(c.want, "|") + 1
		if got := strings.Join(top(c.hgt, n), "|"); got != c.want {
			t.Errorf("one session at %d rows:\n got %q\nwant %q", c.hgt, got, c.want)
		}
	}
	h.SetOverview([]Entry{
		{SessionID: "a", Name: "first prompt", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED", Activity: "OK.", AttachedClients: 1, NeedsInput: true, CreatedAt: t0.Add(-time.Minute)},
		{SessionID: "b", Name: "another task", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED", Activity: "OK.", CreatedAt: t0.Add(-time.Minute)},
	}, "", t0, false)
	for _, c := range []struct {
		hgt  int
		want string
	}{
		{20, "|▄▀▀▀ ▀▄ ▄▀ █|▀▀▄   █   █▀|▀▀▀  ▄▀ ▀▄ ▀||Your session"},
		{16, "|1 awaiting i||Your session|keep it runn||Needs input"},
		{14, "|Your session|keep it runn||Needs input"},
		{12, "||Needs input"},
	} {
		n := strings.Count(c.want, "|") + 1
		if got := strings.Join(top(c.hgt, n), "|"); got != c.want {
			t.Errorf("two sessions at %d rows:\n got %q\nwant %q", c.hgt, got, c.want)
		}
	}
}
