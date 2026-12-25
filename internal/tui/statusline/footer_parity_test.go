package statusline

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The footer in each state, as captured on Claude Code 2.1.337
// (docs/cc-parity/footer-parity.md). sxh has no auto mode: the captures
// taken in `auto mode on` are checked here with `accept edits on`, which
// follows the same rules (every mode but the default one does).

// Test stand-ins for the hub package's segments (the background-tasks
// pill, its `↓ to manage` hint and the todo list's `ctrl+t` hint), shown
// when the session carries the matching extension value.
const (
	extTestPill  = "test.footer.pill"
	extTestTodos = "test.footer.todos"
)

func init() {
	RegisterSegment(Segment{Name: TasksSegment, Priority: 14, Render: func(c Ctx) (string, string) {
		if c.S == nil {
			return "", ""
		}
		t, _ := c.S.Ext(extTestPill).(string)
		return c.Theme.Render(theme.Subtle, t), ""
	}})
	RegisterSegment(Segment{Name: "tasks.hint", Priority: 55, Render: func(c Ctx) (string, string) {
		if c.S == nil {
			return "", ""
		}
		if t, _ := c.S.Ext(extTestPill).(string); t == "" {
			return "", ""
		}
		if c.Val(ValFocus) != "" {
			return c.Theme.Render(theme.Subtle, "enter to view tasks"), ""
		}
		return c.Theme.Render(theme.Subtle, c.Glyphs.Down+" to manage"), ""
	}})
	RegisterSegment(Segment{Name: "todos", Priority: 25, Render: func(c Ctx) (string, string) {
		if c.S == nil {
			return "", ""
		}
		if on, _ := c.S.Ext(extTestTodos).(bool); !on {
			return "", ""
		}
		return c.Theme.Render(theme.Subtle, "ctrl+t to hide tasks"), ""
	}})
}

// footerCase is one state of the session footer.
type footerCase struct {
	name  string
	mode  string // session permission_mode ("" = not set)
	busy  bool
	draft bool
	pill  string // background-tasks pill text ("" = none)
	todos bool
	input string
	focus string
	w     int
	level string // session proactivity_level ("" = levels off)
	want  string
}

func (fc footerCase) ctx() Ctx {
	var cfg map[string]string
	if fc.mode != "" {
		cfg = map[string]string{"permission_mode": fc.mode}
	}
	if fc.level != "" {
		if cfg == nil {
			cfg = map[string]string{}
		}
		cfg["proactivity_level"] = fc.level
	}
	s := sessionWith(cfg)
	if fc.pill != "" {
		s.SetExt(extTestPill, fc.pill)
	}
	if fc.todos {
		s.SetExt(extTestTodos, true)
	}
	c := ctx(s)
	c.Gate = func(g string) bool { return g == "session_configure" || g == "permission_modes" }
	c.Busy, c.ComposerEmpty, c.Input = fc.busy, !fc.draft, fc.input
	c.Value = func(name string) string {
		if name == ValFocus {
			return fc.focus
		}
		return ""
	}
	return c
}

// COMP-38, COMP-39: text, order and separators in each state at 120
// columns.
func TestFooterMatchesClaudeCodeStates(t *testing.T) {
	cases := []footerCase{
		// Idle, empty composer: every mode shows; all but the default
		// one carry the cycle hint, the default one `? for shortcuts`.
		{name: "idle default (mode never set)", want: "  ⏸ manual mode on · ? for shortcuts"},
		{name: "idle default", mode: "default", want: "  ⏸ manual mode on · ? for shortcuts"},
		{name: "idle acceptEdits", mode: "acceptEdits", want: "  ⏵⏵ accept edits on (shift+tab to cycle)"},
		{name: "idle plan", mode: "plan", want: "  ⏸ plan mode on (shift+tab to cycle)"},
		{name: "idle bypass", mode: "bypassPermissions", want: "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		{name: "idle dontAsk", mode: "dontAsk", want: "  ⏵⏵ don't ask on (shift+tab to cycle)"},
		{name: "idle auto", mode: "auto", want: "  ⏵⏵ auto mode on (shift+tab to cycle)"},
		// A draft: the mode (and its cycle hint) only.
		{name: "draft default", mode: "default", draft: true, want: "  ⏸ manual mode on"},
		{name: "draft acceptEdits", mode: "acceptEdits", draft: true, want: "  ⏵⏵ accept edits on (shift+tab to cycle)"},
		// A turn: `esc to interrupt` after the mode and its cycle hint
		// (the owner's report: `⏵⏵ auto mode on (shift+tab to cycle) ·
		// esc to interrupt`).
		{name: "turn default", mode: "default", busy: true, want: "  ⏸ manual mode on · esc to interrupt"},
		{name: "turn acceptEdits", mode: "acceptEdits", busy: true, want: "  ⏵⏵ accept edits on (shift+tab to cycle) · esc to interrupt"},
		{name: "turn plan", mode: "plan", busy: true, want: "  ⏸ plan mode on (shift+tab to cycle) · esc to interrupt"},
		{name: "turn bypass", mode: "bypassPermissions", busy: true, want: "  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"},
		{name: "turn auto", mode: "auto", busy: true, want: "  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt"},
		// A draft during a turn: no key hint.
		{name: "turn draft", mode: "acceptEdits", busy: true, draft: true, want: "  ⏵⏵ accept edits on (shift+tab to cycle)"},
		{name: "turn draft default", mode: "default", busy: true, draft: true, want: "  ⏸ manual mode on"},
		// The background-tasks pill: no cycle hint and no `? for
		// shortcuts` beside it; `↓ to manage` ends the row.
		{name: "pill default", mode: "default", pill: "1 shell", want: "  ⏸ manual mode on · 1 shell · ↓ to manage"},
		{name: "pill acceptEdits", mode: "acceptEdits", pill: "1 shell", want: "  ⏵⏵ accept edits on · 1 shell · ↓ to manage"},
		{name: "pill turn", mode: "acceptEdits", pill: "1 shell", busy: true, want: "  ⏵⏵ accept edits on · 1 shell · esc to interrupt · ↓ to manage"},
		{name: "pill draft", mode: "acceptEdits", pill: "1 shell", draft: true, want: "  ⏵⏵ accept edits on · 1 shell"},
		{name: "pill focused", mode: "acceptEdits", pill: "1 shell", focus: "tasks", want: "  ⏵⏵ accept edits on · 1 shell · enter to view tasks"},
		{name: "pill focused over a draft", mode: "acceptEdits", pill: "1 shell", focus: "tasks", draft: true, want: "  ⏵⏵ accept edits on · 1 shell · enter to view tasks"},
		// The todo list's hint follows `esc to interrupt` and replaces
		// `? for shortcuts`.
		{name: "todos turn", mode: "acceptEdits", todos: true, busy: true, want: "  ⏵⏵ accept edits on (shift+tab to cycle) · esc to interrupt · ctrl+t to hide tasks"},
		{name: "todos idle default", mode: "default", todos: true, want: "  ⏸ manual mode on · ctrl+t to hide tasks"},
		{name: "todos pill turn", mode: "default", todos: true, pill: "2 shells", busy: true, want: "  ⏸ manual mode on · 2 shells · esc to interrupt · ctrl+t to hide tasks · ↓ to manage"},
		// With a proactivity level the mode stands with no cycle hint
		// and no `? for shortcuts` (Claude Code 2.1.337's footer; OWN-120).
		{name: "level auto", mode: "auto", level: "proactive", want: "  ⏵⏵ auto mode on"},
		{name: "level default mode", mode: "default", level: "ask", want: "  ⏸ manual mode on"},
		{name: "level turn", mode: "auto", level: "ask", busy: true, want: "  ⏵⏵ auto mode on · esc to interrupt"},
		// Shell mode stands alone.
		{name: "shell mode", mode: "acceptEdits", input: "shell", want: "  ! for shell mode"},
		{name: "shell mode in a turn with a pill", mode: "acceptEdits", input: "shell", busy: true, pill: "1 shell", draft: true, want: "  ! for shell mode"},
	}
	for _, fc := range cases {
		w := fc.w
		if w == 0 {
			w = 120
		}
		if got := plain(Footer(fc.ctx(), "", w)); got != fc.want {
			t.Errorf("%s:\n got %q\nwant %q", fc.name, got, fc.want)
		}
	}
}

// COMP-40: the widths Claude Code 2.1.337 was captured at. The row is
// padded two columns on each side; the mode and the pill never shrink;
// the cycle hint shows while `<mode> (shift+tab to cycle)`, plus
// ` · esc to interrupt…` during a turn, fits; the hints are cut with "…".
func TestFooterNarrowAsClaudeCode(t *testing.T) {
	const cycle = " (shift+tab to cycle)"
	cases := []footerCase{
		// `⏵⏵ auto mode on (shift+tab to cycle)` is 36 cells: shown from
		// 40 columns (captured at 40 and 39).
		{name: "auto idle 40", mode: "auto", w: 40, want: "  ⏵⏵ auto mode on" + cycle},
		{name: "auto idle 39", mode: "auto", w: 39, want: "  ⏵⏵ auto mode on"},
		{name: "auto idle 20", mode: "auto", w: 20, want: "  ⏵⏵ auto mode on"},
		// During a turn the hint needs 20 more cells (captured at 60, 59).
		{name: "auto turn 60", mode: "auto", busy: true, w: 60, want: "  ⏵⏵ auto mode on" + cycle + " · esc to interrupt"},
		{name: "auto turn 59", mode: "auto", busy: true, w: 59, want: "  ⏵⏵ auto mode on · esc to interrupt"},
		{name: "auto turn 39", mode: "auto", busy: true, w: 39, want: "  ⏵⏵ auto mode on · esc to interrupt"},
		{name: "auto turn 36", mode: "auto", busy: true, w: 36, want: "  ⏵⏵ auto mode on · esc to interr…"},
		{name: "auto turn 34", mode: "auto", busy: true, w: 34, want: "  ⏵⏵ auto mode on · esc to inte…"},
		{name: "auto turn 30", mode: "auto", busy: true, w: 30, want: "  ⏵⏵ auto mode on · esc to …"},
		{name: "auto turn 24", mode: "auto", busy: true, w: 24, want: "  ⏵⏵ auto mode on · e…"},
		// A draft during a turn: no interrupt hint, so the cycle hint
		// needs only its own room.
		{name: "auto turn draft 40", mode: "auto", busy: true, draft: true, w: 40, want: "  ⏵⏵ auto mode on" + cycle},
		// With the pill (captured at 50, 45, 40, 36, 30).
		{name: "accept pill 50", mode: "acceptEdits", pill: "1 shell", w: 50, want: "  ⏵⏵ accept edits on · 1 shell · ↓ to manage"},
		{name: "accept pill 45", mode: "acceptEdits", pill: "1 shell", w: 45, want: "  ⏵⏵ accept edits on · 1 shell · ↓ to mana…"},
		{name: "accept pill 40", mode: "acceptEdits", pill: "1 shell", w: 40, want: "  ⏵⏵ accept edits on · 1 shell · ↓ to…"},
		{name: "accept pill 36", mode: "acceptEdits", pill: "1 shell", w: 36, want: "  ⏵⏵ accept edits on · 1 shell · …"},
		{name: "accept pill 30", mode: "acceptEdits", pill: "1 shell", w: 30, want: "  ⏵⏵ accept edits on · 1 she"},
		// The default mode keeps `? for shortcuts` until it is cut.
		{name: "default idle 40", mode: "default", w: 40, want: "  ⏸ manual mode on · ? for shortcuts"},
		{name: "default idle 30", mode: "default", w: 30, want: "  ⏸ manual mode on · ? for …"},
	}
	for _, fc := range cases {
		row := Footer(fc.ctx(), "", fc.w)
		if got := plain(row); got != fc.want {
			t.Errorf("%s:\n got %q\nwant %q", fc.name, got, fc.want)
		}
		if n := ansi.StringWidth(row); n > fc.w {
			t.Errorf("%s: row is %d cells, more than %d", fc.name, n, fc.w)
		}
	}
	// Every width from 20 to 140: the row never exceeds it, the mode is
	// whole from 30 columns, and what is cut ends in "…".
	for _, fc := range []footerCase{
		{mode: "acceptEdits", busy: true, pill: "12 background tasks", todos: true},
		{mode: "bypassPermissions", busy: true},
		{mode: "auto", busy: true},
		{mode: "default"},
	} {
		for w := 20; w <= 140; w++ {
			row := Footer(fc.ctx(), "", w)
			if n := ansi.StringWidth(row); n > w {
				t.Fatalf("mode %s at %d columns: %d cells: %q", fc.mode, w, n, plain(row))
			}
			mode := map[string]string{"acceptEdits": "⏵⏵ accept edits on", "bypassPermissions": "⏵⏵ bypass permissions on", "auto": "⏵⏵ auto mode on", "default": "⏸ manual mode on"}[fc.mode]
			if w >= 30 && !strings.HasPrefix(plain(row), "  "+mode) {
				t.Fatalf("mode %s at %d columns: the mode was cut: %q", fc.mode, w, plain(row))
			}
		}
	}
}

// COMP-38: the mode indicator's glyph and colour per mode, the dim cycle
// hint and separators (Claude Code 2.1.337: default inactive, acceptEdits
// autoAccept, plan planMode, auto warning, bypassPermissions and dontAsk
// error).
func TestFooterModeColours(t *testing.T) {
	th := theme.Default()
	for _, tc := range []struct {
		mode, text string
		tok        theme.Token
	}{
		{"default", "⏸ manual mode on", theme.ModeManual},
		{"acceptEdits", "⏵⏵ accept edits on", theme.ModeAcceptEdits},
		{"plan", "⏸ plan mode on", theme.ModePlan},
		{"auto", "⏵⏵ auto mode on", theme.ModeAuto},
		{"bypassPermissions", "⏵⏵ bypass permissions on", theme.Error},
		{"dontAsk", "⏵⏵ don't ask on", theme.Error},
	} {
		row := Footer(footerCase{mode: tc.mode, busy: true}.ctx(), "", 120)
		if !strings.Contains(row, th.Render(tc.tok, tc.text)) {
			t.Errorf("%s: %q is not in its colour: %q", tc.mode, tc.text, row)
		}
		if tc.mode != "default" && !strings.Contains(row, th.Render(theme.Subtle, "(shift+tab to cycle)")) {
			t.Errorf("%s: the cycle hint is not dim: %q", tc.mode, row)
		}
		if !strings.Contains(row, th.Render(theme.Subtle, " · ")+th.Render(theme.Subtle, "esc to interrupt")) {
			t.Errorf("%s: separator or hint not dim: %q", tc.mode, row)
		}
	}
}

// The mode is hidden only when the daemon reports no modes at all, and
// the cycle hint when the mode cannot be changed from here.
func TestFooterModeNeedsDaemonSupport(t *testing.T) {
	c := footerCase{}.ctx()
	c.Gate = nil
	if got := plain(Footer(c, "", 120)); got != "  ? for shortcuts" {
		t.Fatalf("no permission_modes feature: %q", got)
	}
	c = footerCase{mode: "plan"}.ctx()
	c.Gate = func(g string) bool { return g == "permission_modes" }
	if got := plain(Footer(c, "", 120)); got != "  ⏸ plan mode on" {
		t.Fatalf("no session_configure: %q", got)
	}
	// An unbound cycle key: no hint.
	c = footerCase{mode: "plan"}.ctx()
	c.Keys = func(string) string { return "" }
	if got := plain(Footer(c, "", 120)); got != "  ⏸ plan mode on" {
		t.Fatalf("unbound key: %q", got)
	}
	// The hint follows the binding.
	c = footerCase{mode: "plan"}.ctx()
	c.Keys = func(a string) string { return map[string]string{"app:cycleMode": "alt+m"}[a] }
	if got := plain(Footer(c, "", 120)); got != "  ⏸ plan mode on (alt+m to cycle)" {
		t.Fatalf("rebound key: %q", got)
	}
}

// A right status (`ctx N%`, the custom status line) keeps its place
// while the mode fits beside it: the cycle hint goes first, then the
// hints are cut.
func TestFooterRightStatusBesideMode(t *testing.T) {
	fc := footerCase{mode: "acceptEdits", busy: true}
	c := fc.ctx()
	c.S.SetExt(ExtCommand, &CommandState{Text: "calc ⎇ main"})
	for w, want := range map[int]string{
		120: "  ⏵⏵ accept edits on (shift+tab to cycle) · esc to interrupt",
		60:  "  ⏵⏵ accept edits on · esc to interrupt",
		50:  "  ⏵⏵ accept edits on · esc to inte…",
	} {
		got := plain(Footer(c, "", w))
		if !strings.HasPrefix(got, want+" ") || !strings.HasSuffix(got, "calc ⎇ main") || ansi.StringWidth(got) != w-2 {
			t.Errorf("%d columns: %q", w, got)
		}
	}
	// Too narrow for the mode and the status: the status goes.
	if got := plain(Footer(c, "", 30)); got != "  ⏵⏵ accept edits on · esc …" {
		t.Errorf("30 columns: %q", got)
	}
}

// TERM-11: a mode alone too wide for the row is cut at a word, as
// Claude Code 2.1.341 shows it at 12 and 13 columns (`⏵⏵ auto`).
func TestFooterModeCutAtWord(t *testing.T) {
	for _, w := range []int{12, 13} {
		fc := footerCase{mode: "auto", w: w}
		if got := plain(Footer(fc.ctx(), "", w)); got != "  ⏵⏵ auto" {
			t.Errorf("%d columns: %q", w, got)
		}
	}
}
