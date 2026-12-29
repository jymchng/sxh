package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// failAPI ends the fixture's turn with a provider failure as the daemon
// reports it: the raw error and Claude Code's text of it.
func failAPI(f *fx, raw, message string) {
	f.durable("turn.failed", map[string]any{"turn_id": "T1", "status": state.TurnFailed, "error": raw, "error_message": message})
}

// The turn error row of a provider failure shows Claude Code's text of
// it (turn.failed error_message), drawn as Claude Code draws it, and
// never the raw error.
func TestAPIErrorRows(t *testing.T) {
	long := "API Error: 400 " + strings.Repeat("x", 1200)
	cases := []struct {
		name, message string
		want          []string
	}{
		{"credit balance", providers.TextCreditBalance,
			[]string{"  ⎿ \u00a0Credit balance too low · Add funds: https://platform.claude.com/spending/billing"}},
		{"credit balance on api.anthropic.com", providers.TextCreditBalance + " · Add funds: clau.de/add-funds",
			[]string{"  ⎿ \u00a0Credit balance too low · Add funds: https://platform.claude.com/spending/billing"}},
		{"prompt too long", providers.TextPromptTooLong,
			[]string{"  ⎿ \u00a0Context limit reached · /compact or /clear to continue"}},
		{"request timed out", providers.TextRequestTimedOut,
			[]string{"  ⎿ \u00a0Request timed out"}},
		{"invalid API key", providers.TextInvalidAPIKey,
			[]string{"  ⎿ \u00a0Invalid API key · Fix external API key"}},
		{"rate limit", "API Error: Request rejected (429) · This request would exceed the rate limit for your organization of 50 requests per minute.",
			[]string{"∷ API Error: Request rejected (429) · This request would exceed the rate limit for your organization of 50", "  requests per minute."}},
		{"repeated 529", "API Error: Repeated 529 Overloaded errors. The API is at capacity — this is usually temporary. Try again in a moment. If it persists, check https://status.claude.com.",
			[]string{"∷ API Error: Repeated 529 Overloaded errors. The API is at capacity — this is usually temporary. Try again in"}},
		{"content filtered", "API Error: 400 Output blocked by content filtering policy",
			[]string{"∷ API Error: 400 Output blocked by content filtering policy"}},
		{"long text is cut", long,
			[]string{"∷ API Error: 400", "  xxxx", "x…", "  (ctrl+o to expand)"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, f := finishedTurn(t)
			f.tick(4 * time.Second)
			failAPI(f, `agent: provider anthropic: provider anthropic: bad_request: {"type":"error","error":{"type":"invalid_request_error","message":"raw body"}} (request id: req_011CXYZ)`, tc.message)
			scr := screenText(m, f.s, 120, 30, opts())
			for _, w := range tc.want {
				if !strings.Contains(scr, w) {
					t.Errorf("missing %q:\n%s", w, scr)
				}
			}
			// Claude Code 2.1.339: no summary row, and the error hangs
			// under what came before it, without a blank row.
			if !strings.Contains(scr, "● Started.\n"+strings.SplitN(tc.want[0], "\n", 2)[0][:4]) {
				t.Errorf("a blank row before the error:\n%s", scr)
			}
			for _, n := range []string{"✻ Failed", "raw body", "req_011CXYZ", "rejected the request", "send the prompt again", "Error: agent"} {
				if strings.Contains(scr, n) {
					t.Errorf("unexpected %q:\n%s", n, scr)
				}
			}
		})
	}
	// Auto-compact turned off by the user: Claude Code 2.1.339 says so.
	m, f := finishedTurn(t)
	failAPI(f, "raw", providers.TextPromptTooLong)
	o := opts()
	o.AutoCompactOff = true
	if scr := screenText(m, f.s, 120, 30, o); !strings.Contains(scr, "  ⎿ \u00a0Context limit reached · /compact or /clear to continue · auto-compact is off · /config to turn it on") {
		t.Errorf("auto-compact off:\n%s", scr)
	}
	// The detailed transcript (ctrl+o) shows a long text whole.
	m, f = finishedTurn(t)
	failAPI(f, "raw", long)
	o = opts()
	o.Detailed = true
	if scr := screenText(m, f.s, 120, 40, o); strings.Contains(scr, "(ctrl+o to expand)") || strings.Count(scr, "x") < 1200 {
		t.Errorf("detailed long text:\n%s", scr)
	}
	// The glyph is in the error colour, the text in red italics.
	m, f = finishedTurn(t)
	failAPI(f, "raw", "API Error: 500 Internal server error.")
	o = opts()
	var row string
	for _, l := range m.View(f.s, 100, 20, o) {
		if strings.Contains(l, "Internal server error") {
			row = l
		}
	}
	if !strings.Contains(row, "\x1b[3") || !strings.Contains(row, "∷") {
		t.Errorf("row not styled as Claude Code's: %q", row)
	}
	// A failure from an older daemon (no error_message) keeps its row.
	m, f = finishedTurn(t)
	f.finish("T1", state.TurnFailed, "agent: provider openai: provider openai: bad_request: 400 unknown parameter")
	if scr := screenText(m, f.s, 110, 16, opts()); !strings.Contains(scr, "Provider openai rejected the request: 400 unknown parameter") {
		t.Errorf("legacy failure:\n%s", scr)
	}
}

// The daemon's text reaches the TUI from turn.failed and from a fetched
// turn (turn.get, snapshots).
func TestAPIErrorMessageReduced(t *testing.T) {
	_, f := finishedTurn(t)
	failAPI(f, "raw", providers.TextCreditBalance)
	if tr := f.s.Turn("T1"); tr == nil || tr.ErrorMessage != providers.TextCreditBalance || tr.Error != "raw" {
		t.Fatalf("turn = %+v", tr)
	}
}

// A conversation the model ended with EndConversation: Claude Code
// 2.1.358 draws its notice in a rounded box as wide as the transcript,
// after a blank row, and nothing for the tool's calls (live,
// captures/cc-2.1.358/flags/end-conversation.txt).
func TestConversationEndedBox(t *testing.T) {
	const notice = "Claude ended this conversation. Start a new session (or /clear) to continue."
	m, f := finishedTurn(t)
	f.durable("turn.failed", map[string]any{"turn_id": "T1", "status": state.TurnFailed, "error": notice,
		"error_message": notice, "error_api": "conversation_ended", "error_class": "invalid_request"})
	scr := screenText(m, f.s, 100, 30, opts())
	want := "● Started.\n\n" +
		"╭" + strings.Repeat("─", 98) + "╮\n" +
		"│ " + notice + strings.Repeat(" ", 97-len(notice)) + "│\n" +
		"╰" + strings.Repeat("─", 98) + "╯"
	if !strings.Contains(scr, want) {
		t.Errorf("screen:\n%s\nwant\n%s", scr, want)
	}
	for _, n := range []string{"∷", "⎿", "✻ Failed"} {
		if strings.Contains(scr, n) {
			t.Errorf("unexpected %q:\n%s", n, scr)
		}
	}
	// Narrow: the notice wraps inside the box.
	scr = screenText(m, f.s, 50, 30, opts())
	for _, w := range []string{"│ Claude ended this conversation. Start a new    │", "│ session (or /clear) to continue.               │"} {
		if !strings.Contains(scr, w) {
			t.Errorf("missing %q:\n%s", w, scr)
		}
	}
	if r, ok := LookupTool("EndConversation"); !ok || !r.Hidden {
		t.Errorf("EndConversation's calls are drawn")
	}
}

// A call to EndConversation in a session that does not offer it: its
// error is drawn, as Claude Code 2.1.358 draws it without the flag.
func TestEndConversationDisabledRow(t *testing.T) {
	const out = "<tool_use_error>Error: No such tool available: EndConversation. EndConversation is disabled for this session, in subagents as well as here.</tool_use_error>"
	m, f := finishedTurn(t)
	f.runTool("T1", "c9", "EndConversation", map[string]any{}, out, true)
	scr := screenText(m, f.s, 120, 30, opts())
	if !strings.Contains(scr, "  ⎿ \u00a0Error: No such tool available: EndConversation. EndConversation is disabled for this session, in subagents as well\n     as here.\n") || strings.Contains(scr, "tool_use_error") {
		t.Errorf("screen:\n%s", scr)
	}
	// A call the session does offer draws nothing.
	m, f = finishedTurn(t)
	f.runTool("T1", "c9", "EndConversation", map[string]any{}, "Claude has ended this chat.", false)
	if scr := screenText(m, f.s, 120, 30, opts()); strings.Contains(scr, "EndConversation") || strings.Contains(scr, "ended this chat") {
		t.Errorf("a row for the call:\n%s", scr)
	}
}

// A call to a tool the session does not have is its error alone, with
// no call row: in the detailed view too, and for a tool whose calls
// have rows of their own or none (Claude Code 2.1.358, live: TodoWrite and
// TaskCreate in a session without them, ctrl+o).
func TestNoSuchToolRowEveryView(t *testing.T) {
	// A search tool's call, alone in its turn: in the detailed view its
	// error hangs under the prompt with no empty row, as elsewhere.
	gm := New()
	gf := newFx(t).withModel(gm)
	gf.at = t0.Add(-time.Minute)
	gf.startTurn("T1", "find it")
	gf.runTool("T1", "c1", "Grep", map[string]any{"pattern": "gamma"}, "<tool_use_error>Error: No such tool available: Grep. Grep is not available in this session.</tool_use_error>", true)
	gd := opts()
	gd.Detailed = true
	scr := screenText(gm, gf.s, 120, 30, gd)
	rows := strings.Split(scr, "\n")
	hung := false
	for i, r := range rows[:len(rows)-1] {
		if strings.HasPrefix(r, "❯ find it") {
			hung = strings.HasPrefix(rows[i+1], "  ⎿ \u00a0Error: No such tool available: Grep.")
		}
	}
	if !hung {
		t.Errorf("Grep, detailed:\n%s", scr)
	}
	for _, name := range []string{"TodoWrite", "TaskCreate"} {
		out := "<tool_use_error>Error: No such tool available: " + name + ". " + name + " is disabled for this session.</tool_use_error>"
		for _, detailed := range []bool{false, true} {
			m, f := finishedTurn(t)
			f.runTool("T1", "c9", name, map[string]any{"pattern": "gamma", "subject": "Read the notes"}, out, true)
			o := opts()
			o.Detailed = detailed
			scr := screenText(m, f.s, 120, 30, o)
			if !strings.Contains(scr, "  ⎿ \u00a0Error: No such tool available: "+name+". "+name+" is disabled for this session.\n") ||
				strings.Contains(scr, "Error: Error:") || strings.Contains(scr, "● "+name) || strings.Contains(scr, "Search(") {
				t.Errorf("%s, detailed %v:\n%s", name, detailed, scr)
			}
		}
	}
}

// OWN-122: a MarkChapter call the tool refuses (no title) draws Claude
// Code's "⎿  Invalid tool parameters" and nothing else (2.1.358, live,
// parity run oddcli2/chapters-tui); one that worked draws nothing.
func TestHiddenToolInvalidParametersRow(t *testing.T) {
	const out = "<tool_use_error>InputValidationError: MarkChapter failed due to the following issue:\nThe required parameter `title` is missing</tool_use_error>"
	m, f := finishedTurn(t)
	f.runTool("T1", "c9", "MarkChapter", map[string]any{"summary": "no title"}, out, true)
	scr := screenText(m, f.s, 120, 30, opts())
	if !strings.Contains(scr, "  ⎿ \u00a0Invalid tool parameters\n") || strings.Contains(scr, "InputValidationError") || strings.Contains(scr, "MarkChapter") {
		t.Errorf("screen:\n%s", scr)
	}
	m, f = finishedTurn(t)
	f.runTool("T1", "c9", "MarkChapter", map[string]any{"title": "Setting up"}, "Chapter marked. Continue your current work.", false)
	if scr := screenText(m, f.s, 120, 30, opts()); strings.Contains(scr, "MarkChapter") || strings.Contains(scr, "Chapter marked") || strings.Contains(scr, "Invalid tool") {
		t.Errorf("a row for a call that worked:\n%s", scr)
	}
}

// The notice of a stop blocked nine times wraps as Claude Code 2.1.358
// draws it (live at these widths): ten cells short of the width, and a
// row that is full to the last cell costs the next one a cell.
func TestWarningNoticeRowsWrap(t *testing.T) {
	const text = "A hook blocked the turn from ending 9 consecutive times\u2014overriding and ending turn. For Stop/SubagentStop hooks, check stop_hook_active in the input and return success while it's true. Set CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit."
	for w, want := range map[int][]string{
		76:  {"∷ A hook blocked the turn from ending 9 consecutive times\u2014overriding", "  and ending turn. For Stop/SubagentStop hooks, check", "  stop_hook_active in the input and return success while it's true.", "  Set CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit."},
		93:  {"∷ A hook blocked the turn from ending 9 consecutive times\u2014overriding and ending turn.", "  For Stop/SubagentStop hooks, check stop_hook_active in the input and return", "  success while it's true. Set CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit."},
		100: {"∷ A hook blocked the turn from ending 9 consecutive times\u2014overriding and ending turn. For", "  Stop/SubagentStop hooks, check stop_hook_active in the input and return success while it's", "  true. Set CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit."},
		110: {"∷ A hook blocked the turn from ending 9 consecutive times\u2014overriding and ending turn. For", "  Stop/SubagentStop hooks, check stop_hook_active in the input and return success while it's true. Set", "  CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit."},
		120: {"∷ A hook blocked the turn from ending 9 consecutive times\u2014overriding and ending turn. For Stop/SubagentStop", "  hooks, check stop_hook_active in the input and return success while it's true. Set", "  CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit."},
	} {
		c := RenderCtx{W: w, O: opts()}
		var got []string
		for _, r := range WarningNoticeRows(text, c) {
			got = append(got, strings.TrimRight(ansi.Strip(r), " "))
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%d columns:\n%s", w, strings.Join(got, "\n"))
		}
	}
}
