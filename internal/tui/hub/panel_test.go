package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The agent panel against the Claude Code 2.1.337 captures in
// docs/cc-parity/captures/agent-panel/claude-code (AGENT-06, AGENT-07).

// evAt applies an event that occurred at time at.
func (f *fx) evAt(at time.Time, typ string, payload any) {
	f.t.Helper()
	f.seq++
	raw, _ := json.Marshal(payload)
	ch := f.s.Apply(state.Event{Envelope: events.Envelope{Type: typ, Sequence: f.seq, SessionID: "S1", OccurredAt: at, Payload: raw}})
	if ch.Gap != nil {
		f.t.Fatalf("%s: gap", typ)
	}
}

// agent starts a background child at t0+after with tokens reported.
func (f *fx) agent(id, typ, desc string, after time.Duration, tokens int) {
	f.t.Helper()
	f.evAt(t0.Add(after), "subagent.started", map[string]any{"child_session_id": id, "description": desc, "subagent_type": typ, "background": true})
	if tokens > 0 {
		f.evAt(t0.Add(after), "subagent.progress", map[string]any{"child_session_id": id, "tokens": tokens})
	}
}

func panelAt(f *fx, d time.Duration, w, maxRows int, viewing string, sel int) []string {
	e := env(term.Unicode)
	e.Now = t0.Add(d)
	out := PanelView(e, f.s, w, maxRows, viewing, "main", sel)
	for i, l := range out {
		out[i] = strings.TrimRight(stripANSI(l), " ")
	}
	return out
}

func stripANSI(s string) string { return plain([]string{s}) }

func wantRows(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("panel:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestPanelColumnsAsClaudeCode: capture run2-launch-6 (120 columns): the
// types share a column, the status is right-aligned two columns from the
// edge, and a row without tokens shows its elapsed time alone.
func TestPanelColumnsAsClaudeCode(t *testing.T) {
	f := newFx(t)
	f.agent("c1", "general-purpose", "Alpha slow script", 0, 12200)
	f.agent("c2", "Explore", "Beta slow script", 10*time.Second, 0)
	wantRows(t, panelAt(f, 14*time.Second, 120, 5, "", -1),
		"  ● main",
		"  ◯ general-purpose  Alpha slow script                                                            14s · ↓ 12.2k tokens",
		"  ◯ Explore          Beta slow script                                                                               4s",
	)
}

// TestPanelNarrowAsClaudeCode: captures run3-08-main-w100 … w30: the
// activity is cut with an ellipsis; when it has no room the status
// follows the type and is cut at the edge.
func TestPanelNarrowAsClaudeCode(t *testing.T) {
	f := newFx(t)
	f.agent("c1", "general-purpose", "Two: wait 150 and a much longer description to test truncation of the row", 0, 12200)
	f.agent("c2", "general-purpose", "Three: wait 200", 9*time.Second, 12200)
	at := 103 * time.Second
	for _, tc := range []struct {
		w    int
		rows []string
	}{
		{100, []string{
			"  ◯ general-purpose  Two: wait 150 and a much longer description to test … 1m 43s · ↓ 12.2k tokens",
			"  ◯ general-purpose  Three: wait 200                                       1m 34s · ↓ 12.2k tokens"}},
		{80, []string{
			"  ◯ general-purpose  Two: wait 150 and a much longer … 1m 43s · ↓ 12.2k tokens",
			"  ◯ general-purpose  Three: wait 200                   1m 34s · ↓ 12.2k tokens"}},
		{63, []string{
			"  ◯ general-purpose  Two: wait 150 a… 1m 43s · ↓ 12.2k tokens",
			"  ◯ general-purpose  Three: wait 200  1m 34s · ↓ 12.2k tokens"}},
		{56, []string{
			"  ◯ general-purpose  Two: wai… 1m 43s · ↓ 12.2k tokens",
			"  ◯ general-purpose  Three: w… 1m 34s · ↓ 12.2k tokens"}},
		{50, []string{
			"  ◯ general-purpose  Tw… 1m 43s · ↓ 12.2k tokens",
			"  ◯ general-purpose  Th… 1m 34s · ↓ 12.2k tokens"}},
		{40, []string{
			"  ◯ general-purpose 1m 43s · ↓ 12.2k to…",
			"  ◯ general-purpose 1m 34s · ↓ 12.2k to…"}},
		{30, []string{
			"  ◯ general-purpose 1m 43s · …",
			"  ◯ general-purpose 1m 34s · …"}},
	} {
		got := panelAt(f, at, tc.w, 5, "", -1)
		wantRows(t, got, append([]string{"  ● main"}, tc.rows...)...)
		for _, l := range got {
			if term.Width(l) > tc.w {
				t.Errorf("width %d: row is %d cells: %q", tc.w, term.Width(l), l)
			}
		}
	}
}

// TestPanelSelectionAndView: captures run2-02-down, run2-14-view-agent,
// run2-15-up-main: `❯` in column 0 on the selected row; the viewed row
// is `●`, main `◯` while a child is viewed.
func TestPanelSelectionAndView(t *testing.T) {
	f := newFx(t)
	f.agent("c1", "general-purpose", "Alpha slow script", 0, 12200)
	wantRows(t, panelAt(f, 66*time.Second, 120, 5, "", 1),
		"  ● main",
		"❯ ◯ general-purpose  Alpha slow script                                                          1m 6s · ↓ 12.2k tokens")
	wantRows(t, panelAt(f, 68*time.Second, 120, 5, "c1", 1),
		"  ◯ main",
		"❯ ● general-purpose  Alpha slow script                                                          1m 8s · ↓ 12.2k tokens")
	wantRows(t, panelAt(f, 71*time.Second, 120, 5, "c1", 0),
		"❯ ◯ main",
		"  ● general-purpose  Alpha slow script                                                         1m 11s · ↓ 12.2k tokens")
}

// TestPanelColours: capture run2-23-after-stop.ansi: the pointer and the
// selected row's type and activity take the suggestion colour, the glyph
// of a stopped row the error colour, and the status keeps the default
// foreground; unselected rows are dim and the viewed row is bold.
func TestPanelColours(t *testing.T) {
	f := newFx(t)
	f.agent("c1", "general-purpose", "Alpha slow script", 0, 12200)
	f.agent("c2", "Explore", "Beta", 0, 0)
	th := theme.Default()
	e := env(term.Unicode)
	e.Now = t0.Add(5 * time.Second)
	rows := PanelView(e, f.s, 120, 5, "", "main", 1)
	sug := th.Render(theme.Suggestion, "general-purpose")
	if !strings.HasPrefix(rows[1], th.Render(theme.Suggestion, "❯")+" ") || !strings.Contains(rows[1], sug) {
		t.Fatalf("selected row not in the suggestion colour: %q", rows[1])
	}
	if strings.Contains(rows[1], th.Render(theme.Suggestion, "5s · ↓ 12.2k tokens")) || strings.Contains(rows[1], th.Render(theme.Subtle, "5s · ↓ 12.2k tokens")) {
		t.Fatalf("the selected row's status is styled: %q", rows[1])
	}
	if !strings.Contains(rows[2], th.Render(theme.Subtle, "Explore")) || !strings.Contains(rows[2], th.Render(theme.Subtle, "5s")) {
		t.Fatalf("unselected row not dim: %q", rows[2])
	}
	bold := th.Spec(theme.Text)
	bold.Bold = true
	if !strings.Contains(rows[0], bold.Render("● main")) {
		t.Fatalf("the viewed main row is not bold: %q", rows[0])
	}
	f.evAt(t0.Add(111*time.Second), "subagent.completed", map[string]any{"child_session_id": "c1", "status": "cancelled", "duration_ms": 111000})
	e.Now = t0.Add(113 * time.Second)
	rows = PanelView(e, f.s, 120, 5, "", "main", 1)
	if !strings.Contains(rows[1], th.Render(theme.Error, "◯ ")) {
		t.Fatalf("stopped row's glyph is not in the error colour: %q", rows[1])
	}
	if got := stripANSI(rows[1]); !strings.HasSuffix(got, "stopped · 1m 51s · ↓ 12.2k tokens") {
		t.Fatalf("stopped row: %q", got)
	}
}

// TestPanelFinishedRows: a completed child leaves at once (the footer
// then reads `/tasks to see subagents` for 30 s); a failed or stopped
// one stays 30 s with its outcome before the elapsed time; the viewed
// child stays with its timer frozen (captures run3-07, run2-22,
// run3-10).
func TestPanelFinishedRows(t *testing.T) {
	f := newFx(t)
	f.agent("c1", "general-purpose", "One", 0, 0)
	f.agent("c2", "general-purpose", "Two", 0, 0)
	f.agent("c3", "general-purpose", "Three", 0, 0)
	end := t0.Add(60 * time.Second)
	f.evAt(end, "subagent.completed", map[string]any{"child_session_id": "c1", "status": "completed", "duration_ms": 60000})
	f.evAt(end, "subagent.completed", map[string]any{"child_session_id": "c2", "status": "failed", "error": "boom", "duration_ms": 60000})
	wantRows(t, panelAt(f, 61*time.Second, 60, 5, "", -1),
		"  ● main",
		"  ◯ general-purpose  Two                    failed · 1m 0s",
		"  ◯ general-purpose  Three                           1m 1s")
	rows := func(d time.Duration, keep string) []*state.Subagent { return PanelRowsAt(f.s, keep, t0.Add(d)) }
	if !SubagentsHintAt(f.s, rows(61*time.Second, ""), t0.Add(61*time.Second)) {
		t.Fatal("no `/tasks to see subagents` after a background agent completed")
	}
	if got := NextSubagentsHint(f.s, rows(61*time.Second, ""), t0.Add(61*time.Second)); !got.Equal(end.Add(SubagentsHintFor)) {
		t.Fatalf("NextSubagentsHint = %v", got)
	}
	if SubagentsHintAt(f.s, rows(91*time.Second, ""), t0.Add(91*time.Second)) {
		t.Fatal("`/tasks to see subagents` still shows after 30 s")
	}
	// The failed row leaves after 30 s, without the hint.
	wantRows(t, panelAt(f, 91*time.Second, 60, 5, "", -1),
		"  ● main",
		"  ◯ general-purpose  Three                          1m 31s")
	// The viewed child stays, frozen, and raises no hint.
	wantRows(t, panelAt(f, 200*time.Second, 60, 5, "c1", -1),
		"  ◯ main",
		"  ● general-purpose  One                             1m 0s",
		"  ◯ general-purpose  Three                          3m 20s")
	if SubagentsHintAt(f.s, rows(61*time.Second, "c1"), t0.Add(61*time.Second)) {
		t.Fatal("the viewed finished child raised `/tasks to see subagents`")
	}
}

// TestPanelWindow: at most maxRows agents show; the window follows the
// selected (or viewed) row, `↑ N more` ends the main row and `↓ N more`
// keeps a row under the last one (Claude Code's h4i and its more rows).
func TestPanelWindow(t *testing.T) {
	f := newFx(t)
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		f.agent(id, "Explore", "task "+id, 0, 0)
	}
	got := panelAt(f, 5*time.Second, 40, 5, "", -1)
	wantRows(t, got,
		"  ● main",
		"  ◯ Explore  task a                 5s",
		"  ◯ Explore  task b                 5s",
		"  ◯ Explore  task c                 5s",
		"  ◯ Explore  task d                 5s",
		"  ◯ Explore  task e                 5s",
		"  ↓ 2 more")
	got = panelAt(f, 5*time.Second, 40, 5, "", 7)
	wantRows(t, got,
		"  ● main                     ↑ 2 more",
		"  ◯ Explore  task c                 5s",
		"  ◯ Explore  task d                 5s",
		"  ◯ Explore  task e                 5s",
		"  ◯ Explore  task f                 5s",
		"❯ ◯ Explore  task g                 5s",
		"")
	if got := panelAt(f, 5*time.Second, 40, 5, "f", -1); !strings.Contains(got[0], "↑ 1 more") || !strings.Contains(got[5], "● Explore  task f") {
		t.Fatalf("the window does not follow the viewed row:\n%s", strings.Join(got, "\n"))
	}
	for at, want := range map[[3]int][2]int{{-1, 3, 5}: {0, 3}, {0, 7, 5}: {0, 5}, {4, 7, 5}: {0, 5}, {5, 7, 5}: {1, 6}, {6, 7, 5}: {2, 7}, {6, 7, 0}: {6, 7}} {
		if s, e := panelWindow(at[0], at[1], at[2]); s != want[0] || e != want[1] {
			t.Errorf("panelWindow%v = %d,%d, want %v", at, s, e, want)
		}
	}
}

// TestPanelHint: the hint by selection (captures run2-01, run2-02,
// run2-03, run2-15, run2-14, run2-22, run3-09): stop-all only while more
// than one agent runs and the terminal is at least 90 columns wide.
func TestPanelHint(t *testing.T) {
	f := newFx(t)
	f.agent("c1", "general-purpose", "One", 0, 0)
	f.agent("c2", "Explore", "Two", 0, 0)
	rows := PanelRows(f.s, "")
	const all = "ctrl+x ctrl+k"
	for _, tc := range []struct {
		sel     int
		viewing string
		w       int
		want    string
	}{
		{0, "", 120, "↑/↓ to select"},
		{0, "c1", 120, "↑/↓ to select · enter to view"},
		{1, "", 120, "enter to view · x to stop · ctrl+x ctrl+k to stop all agents"},
		{1, "", 89, "enter to view · x to stop"},
		{1, "c1", 120, "↑/↓ to select · ctrl+x ctrl+k to stop all agents"},
		{2, "c1", 120, "enter to view · x to stop · ctrl+x ctrl+k to stop all agents"},
		{3, "", 120, ""},
		{-1, "", 120, ""},
	} {
		if got := PanelHint(rows, tc.sel, tc.viewing, all, tc.w); got != tc.want {
			t.Errorf("PanelHint(sel %d, viewing %q, w %d) = %q, want %q", tc.sel, tc.viewing, tc.w, got, tc.want)
		}
	}
	if got := PanelHint(rows, 1, "", "", 120); got != "enter to view · x to stop" {
		t.Errorf("unbound stop-all: %q", got)
	}
	f.evAt(t0.Add(time.Second), "subagent.completed", map[string]any{"child_session_id": "c1", "status": "cancelled"})
	rows = PanelRowsAt(f.s, "", t0.Add(2*time.Second))
	if got := PanelHint(rows, 1, "", all, 120); got != "enter to view · x to clear" {
		t.Errorf("stopped row: %q", got)
	}
	if got := PanelHint(rows, 2, "", all, 120); got != "enter to view · x to stop" {
		t.Errorf("one agent left running: %q", got)
	}
}

// TestPillText: Claude Code's pill labels (NRn, wBt): shells and
// monitors by name, `N background tasks` once background agents run
// beside them, and no pill for agents alone.
func TestPillText(t *testing.T) {
	for _, tc := range []struct {
		shells, monitors, agents int
		want                     string
	}{
		{0, 0, 0, ""}, {0, 0, 3, ""},
		{1, 0, 0, "1 shell"}, {2, 0, 0, "2 shells"},
		{0, 1, 0, "1 monitor"}, {0, 2, 0, "2 monitors"},
		{1, 2, 0, "1 shell, 2 monitors"},
		{1, 0, 3, "4 background tasks"}, {1, 1, 1, "3 background tasks"},
	} {
		if got := PillText(tc.shells, tc.monitors, tc.agents); got != tc.want {
			t.Errorf("PillText(%d, %d, %d) = %q, want %q", tc.shells, tc.monitors, tc.agents, got, tc.want)
		}
	}
}
