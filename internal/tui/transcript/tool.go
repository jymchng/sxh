package transcript

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Tool calls: "● Title(arg)" and the "  ⎿  " rows under it (design §2.3).

// toolPhase is where a tool call is in its life.
type toolPhase uint8

const (
	phasePending     toolPhase = iota // no start seen yet: "Waiting…"
	phaseApproval                     // blocked on a pending approval
	phaseRunning                      // started, no result yet
	phaseOK                           // result, not an error
	phaseError                        // error result
	phaseDenied                       // approval denied
	phaseExpired                      // approval expired
	phaseInterrupted                  // turn cancelled/interrupted before a result
	phaseNoResult                     // turn ended otherwise without a result
	phaseAutoBlocked                  // blocked by the auto mode classifier
)

// toolView gathers what a tool call's rendering depends on.
type toolView struct {
	call   *state.Item
	callID string
	name   string
	args   json.RawMessage
	result *state.Item
	output string
	isErr  bool
	// refused: the call was refused before it ran, by the permission
	// check or a hook, and nobody was asked (the result's refused).
	// Claude Code 2.1.358 counts such a shell command among the calls
	// that did not run ("Did not run 1 call", "⎿  Not run · permission
	// denied") and shows the whole refusal of another tool (live,
	// parity scenario norun).
	refused bool
	// exitCode is the process exit status when the result reports one
	// ({exit_code} in the tool_result content).
	exitCode *int
	ts       *state.ToolState
	appr     *state.Approval
	phase    toolPhase
	// sendNow: the call's turn was cut by send now (its interrupted row
	// drops the question, as Claude Code's Fn({isBySendNow})).
	sendNow bool
	// auto is the auto mode classifier's decision on the call, if it
	// made one.
	auto autoDecision
	// stopTurn: the denial of this call stopped the turn (Esc, or "No"
	// without a comment, on its permission prompt). Claude Code draws
	// such a call as interrupted, `⎿  Interrupted · What should Claude
	// do instead?`, not as rejected (BG-32).
	stopTurn bool
	// ws is the session's workspace: file tools name a file in it by its
	// relative path, as Claude Code does (`Write(note.txt)`).
	ws string
}

// inspectTool resolves a tool call's linked result, live state and
// approval, and its phase.
func inspectTool(s *state.Session, call *state.Item) toolView {
	v := toolView{call: call, ws: s.Info().WorkspacePath}
	v.callID, v.name, v.args = toolCall(call)
	if v.callID != "" {
		v.result = s.ToolResult(v.callID)
		v.ts = s.Tool(v.callID)
	}
	if v.ts != nil && v.ts.ApprovalID != "" {
		v.appr = s.Approval(v.ts.ApprovalID)
	}
	interrupted := false
	if v.result != nil {
		_, v.output, v.isErr = toolResult(v.result)
		v.exitCode = resultExitCode(v.result)
		interrupted = resultOf(v.result).Interrupted
		v.refused = v.isErr && resultOf(v.result).Refused != ""
		v.auto = resultOf(v.result).Auto
	}
	t := s.Turn(call.TurnID)
	ended := t != nil && (state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted)
	v.sendNow = t != nil && t.CutBySendNow()
	switch {
	case v.appr != nil && v.appr.State == state.ApprovalDenied:
		v.phase = phaseDenied
		v.stopTurn = ended && turnStopped(t) && !v.sendNow && denialStops(v.appr.ResolutionNote) && lastStepOfTurn(s, call)
	case v.appr != nil && v.appr.State == state.ApprovalExpired && v.result == nil:
		v.phase = phaseExpired
	case v.result != nil && v.isErr && (v.auto.Decision == autoBlocked || v.auto.Decision == autoUnavailable):
		v.phase = phaseAutoBlocked
	case v.result != nil && v.isErr && interrupted && neverStarted(v.output):
		// The turn was stopped before this call started (Esc during an
		// earlier call of the reply, or "No" to one): Claude Code
		// 2.1.353 draws it as a call that did not run (`Did not run 1
		// call`, `Rejected write to <file>`) with the interrupted row,
		// and only the call that was running as `No result recorded`
		// (live: captures/cc-2.1.353/tool-call-markers p1-screen.txt,
		// esc-during-tool, interrupted-rows).
		v.phase = phaseDenied
		v.stopTurn = !v.sendNow
	case v.result != nil && v.isErr && (interrupted || (ended && turnStopped(t) && cancelText(v.output))):
		// The turn was cancelled while the call ran: "Interrupted", never
		// the tool's cancellation text ("context canceled").
		v.phase = phaseInterrupted
	case v.result != nil && v.isErr:
		v.phase = phaseError
	case v.result != nil:
		v.phase = phaseOK
	case ended && turnStopped(t):
		v.phase = phaseInterrupted
	case ended:
		v.phase = phaseNoResult
	case v.appr.Pending():
		v.phase = phaseApproval
	case v.ts != nil && (v.ts.Running || !v.ts.StartedAt.IsZero()):
		v.phase = phaseRunning
	default:
		v.phase = phasePending
	}
	return v
}

// userRejectedText is the result of a call the user refused, and of
// one that had not started when the user stopped the turn (the daemon's
// tools.UserRejected, Claude Code's text); a call stopped while it ran
// has a correction after it.
const userRejectedText = "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). STOP what you are doing and wait for the user to tell you how to proceed."

// neverStarted reports the result text of a call that was cut before it
// started: the refusal alone, or Claude Code 2.1.353's marker of a call
// skipped after another was refused or its task stopped (`[Tool call
// skipped: your task was stopped before this call ran. …`).
func neverStarted(out string) bool {
	out = strings.TrimSpace(out)
	return out == userRejectedText || strings.HasPrefix(out, "[Tool call skipped: ")
}

// denialStops reports the note of a denial that also stops the turn:
// none ("No" without a comment) or the one Esc sends. A denial with a
// comment goes back to the model, which continues.
func denialStops(note string) bool {
	note = strings.TrimSpace(note)
	return note == "" || note == "cancelled by user"
}

// lastStepOfTurn reports that nothing but tool calls and results follows
// the call in its turn (the model did not go on after it).
func lastStepOfTurn(s *state.Session, call *state.Item) bool {
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it == call || it.ID == call.ID {
			return true
		}
		if it.TurnID == call.TurnID && it.Type != state.ItemToolCall && it.Type != state.ItemToolResult && !modelOnlyContext(it) {
			return false
		}
	}
	return false
}

// modelOnlyContext recognises the context items the model alone reads
// (modelOnlySources).
func modelOnlyContext(it *state.Item) bool {
	if it.Type != "context" {
		return false
	}
	var v struct {
		Source string `json:"source"`
	}
	_ = json.Unmarshal(it.Content, &v)
	return modelOnlySources[v.Source]
}

// turnStopped reports a turn the user cancelled or interrupted.
func turnStopped(t *state.Turn) bool {
	return t != nil && (t.Status == state.TurnCancelled || t.Status == state.TurnInterrupted)
}

// cancelText recognises the output of a call that ended because its
// context was cancelled, from daemons that do not mark the result
// interrupted.
func cancelText(out string) bool {
	switch strings.TrimSpace(out) {
	case "context canceled", "tool execution aborted: context canceled", "signal: killed":
		return true
	}
	return false
}

// timeoutArg reads a tool's timeout argument for "timeout 30s": timeout
// (seconds or a Go duration), timeout_ms or timeout_s.
func timeoutArg(args json.RawMessage) time.Duration {
	var a map[string]json.RawMessage
	if json.Unmarshal(args, &a) != nil {
		return 0
	}
	num := func(k string) float64 {
		var f float64
		if json.Unmarshal(a[k], &f) == nil {
			return f
		}
		return 0
	}
	if f := num("timeout_ms"); f > 0 {
		return time.Duration(f) * time.Millisecond
	}
	if f := num("timeout_s"); f > 0 {
		return time.Duration(f * float64(time.Second))
	}
	if f := num("timeout"); f > 0 {
		return time.Duration(f * float64(time.Second))
	}
	var s string
	if json.Unmarshal(a["timeout"], &s) == nil {
		if d, err := time.ParseDuration(s); err == nil && d > 0 {
			return d
		}
	}
	return 0
}

// formatTimeout renders 30s, 2m, 1h 30m (whole units without zero parts).
func formatTimeout(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return itoa(int(d/time.Hour)) + "h"
	case d >= time.Minute && d%time.Minute == 0:
		return itoa(int(d/time.Minute)) + "m"
	}
	return anim.FormatElapsed(d)
}

// started is when the call began (for the blink phase and elapsed time).
func (v toolView) started() time.Time {
	if v.ts != nil && !v.ts.StartedAt.IsZero() {
		return v.ts.StartedAt
	}
	return v.call.CreatedAt
}

// blinks reports whether the bullet blinks (pending or running).
func (v toolView) blinks() bool { return v.phase == phasePending || v.phase == phaseRunning }

// ticks reports whether the row shows a live elapsed time.
func (v toolView) ticks() bool {
	return v.phase == phaseRunning && v.ts != nil && !v.ts.StartedAt.IsZero() && v.ts.EndedAt.IsZero()
}

// toolTitle returns the header title and the argument summary.
func toolTitle(name string, args json.RawMessage) (string, string) {
	if r, ok := toolRenderer(name); ok {
		title := r.Title
		if r.TitleFor != nil {
			title = r.TitleFor(args)
		}
		if title == "" {
			title = name
		}
		arg := ""
		if r.Arg != nil {
			arg = r.Arg(args)
		}
		return title, arg
	}
	if title, arg, ok := mcpTitle(name, args); ok {
		return title, arg
	}
	return name, compactArgs(args)
}

// compactArgs is the fallback argument summary: compact JSON.
func compactArgs(args json.RawMessage) string {
	t := bytes.TrimSpace(args)
	if len(t) == 0 || string(t) == "null" || string(t) == "{}" {
		return ""
	}
	var b bytes.Buffer
	if json.Compact(&b, t) != nil {
		return string(t)
	}
	return b.String()
}

// argString reads a string field of tool arguments.
func argString(args json.RawMessage, key string) string {
	if len(args) == 0 {
		return ""
	}
	// A render asks for the same argument many times (the hint, the
	// kind, the group): each document is decoded once (TERM-25).
	k := argKey{&args[0], len(args), key}
	argMemo.mu.Lock()
	if v, ok := argMemo.m[k]; ok {
		argMemo.mu.Unlock()
		return v
	}
	argMemo.mu.Unlock()
	var m map[string]json.RawMessage
	var s string
	if json.Unmarshal(args, &m) == nil && json.Unmarshal(m[key], &s) != nil {
		s = ""
	}
	argMemo.mu.Lock()
	if len(argMemo.m) >= 4096 {
		argMemo.m = map[argKey]string{}
	}
	argMemo.m[k] = s
	argMemo.mu.Unlock()
	return s
}

type argKey struct {
	p   *byte
	n   int
	key string
}

var argMemo = struct {
	mu sync.Mutex
	m  map[argKey]string
}{m: map[argKey]string{}}

// headerHang is the continuation indent of a wrapped tool header.
const headerHang = 6

// renderToolCall renders a tool call header and its result rows.
func renderToolCall(it *state.Item, c RenderCtx) []string {
	v := inspectTool(c.S, it)
	if noSuchTool(v) {
		// A tool that does not exist has no row of its own in Claude
		// Code: only "⎿  Error: No such tool available: <name>", in the
		// detailed view too and whatever the tool's own rows are (2.1.358,
		// live: Grep and TaskCreate in a session without them).
		// A long one wraps at words under the result glyph (2.1.358,
		// live: "… in subagents as well" / "as here.").
		avail := max(c.W-ResultIndent, 1)
		text := term.Sanitize(strings.TrimSpace(noSuchToolOutput(v)), term.Inline)
		return fitLines(resultBlock(wrapSpans([]span{{text: text, sp: c.O.Theme.Spec(theme.Error)}}, avail, avail), c), c.W)
	}
	if r, ok := toolRenderer(v.name); ok && r.Whole != nil && r.WholeAlways {
		if rows := r.Whole(it, v.result, c); rows != nil {
			return fitStrings(rows, c.W)
		}
	}
	if r, ok := toolRenderer(v.name); ok && r.HiddenUntilDone && !c.O.Detailed && (v.phase == phasePending || v.phase == phaseRunning || v.phase == phaseApproval) {
		return nil
	}
	if v.phase == phaseAutoBlocked {
		return fitLines(autoBlockedRows(v, c), c.W)
	}
	if r, ok := toolRenderer(v.name); ok && (r.Hidden || r.HiddenUntilDone) && invalidParams(v) && !c.O.Detailed {
		// A tool without a row of its own (AskUserQuestion has none
		// until it is answered), called with input it
		// refuses: only "⎿  Invalid tool parameters" (Claude Code
		// 2.1.358, live, parity run oddcli2/chapters-tui).
		return fitLines(resultBlock([]sline{{{text: invalidParamsText, sp: c.O.Theme.Spec(theme.Error)}}}, c), c.W)
	}
	if v.phase == phaseOK {
		if r, ok := toolRenderer(v.name); ok && r.Whole != nil && !r.WholeAlways {
			if rows := r.Whole(it, v.result, c); rows != nil {
				return fitStrings(rows, c.W)
			}
		}
	}
	out := fitLines(toolHeader(v, c), c.W)
	if v.phase == phaseOK {
		if r, ok := toolRenderer(v.name); ok && r.Body != nil {
			if body := r.Body(it, v.result, c); body != nil {
				return append(append(out, fitStrings(body, c.W)...), fitLines(autoAllowedRows(v, c), c.W)...)
			}
		}
	}
	if v.phase == phaseDenied {
		// A tool with its own rejected rows (`Rejected write to <file>`
		// and the refused content) keeps them when the denial stopped
		// the turn; Claude Code adds no interrupted row there.
		// The comment of the denial went to the model and is not drawn
		// (Claude Code: `Rejected write to notes.txt`, nothing after).
		if r, ok := toolRenderer(v.name); ok && r.Denied != nil {
			if body := r.Denied(it, v.result, c); body != nil {
				return append(out, fitStrings(body, c.W)...)
			}
		}
	}
	if v.phase == phaseError && !c.O.Detailed {
		// A tool with its own words for a failure (Claude Code's
		// NotebookEdit: "Couldn't edit notebook").
		if r, ok := toolRenderer(v.name); ok && r.Failed != nil {
			if body := r.Failed(it, v.result, c); body != nil {
				return append(out, fitStrings(body, c.W)...)
			}
		}
	}
	out = append(out, fitLines(toolRows(v, c), c.W)...)
	return append(out, fitLines(autoAllowedRows(v, c), c.W)...)
}

// Auto mode decisions of a tool_result ("auto_mode.decision").
const (
	autoAllowed = "allowed"
	autoBlocked = "blocked"
	// autoUnavailable: blocked because the classifier gave no usable
	// answer.
	autoUnavailable = "unavailable"
)

// autoReasonMax is the length Claude Code cuts a block reason to.
const autoReasonMax = 200

// AutoAllowedText is the row under a call the auto mode classifier
// allowed, Claude Code 2.1.337's words.
const AutoAllowedText = "Allowed by auto mode"

// autoAllowedRows is "  ⎿  Allowed by auto mode", dim, after the result
// of a call the auto mode classifier allowed (PERM-28; Claude Code shows
// it for a classifier decision only: not for a call a rule allowed, a
// read-only command or an edit in the working directories, which never
// reach the classifier, and not under the Agent tool). As in Claude
// Code the row belongs to the live view: AutoRows drops it once the
// transcript is drawn again.
func autoAllowedRows(v toolView, c RenderCtx) []sline {
	if v.phase != phaseOK || v.auto.Decision != autoAllowed || v.name == "Agent" || !c.O.Auto.show(v.callID) {
		return nil
	}
	return resultBlock([]sline{{tokSpan(c.O.Theme, theme.Subtle, AutoAllowedText)}}, c)
}

// AutoModeDocsURL is the page Claude Code 2.1.351 names on the row of
// a blocked call that is not a shell command.
const AutoModeDocsURL = "https://code.claude.com/docs/s/claude-code-auto-mode"

// autoBlockedRows renders a call the auto mode classifier blocked, as
// Claude Code 2.1.337 does (PERM-28):
//
//	Did not run 1 call
//	⎿  $ git push --force origin main
//	⎿  Blocked by auto mode · /permissions to review
//	   │ Auto mode: [Git Destructive] Block `git push --force …`: …
//
// all dim; the reason is cut to 200 characters.
//
// A call that is not a shell command keeps its header, with the failed
// call's bullet, and its row ends with the auto mode page (Claude Code
// 2.1.351, signed in: a blocked Write and a blocked Agent call,
// docs/cc-parity/captures/cc-2.1.351/signedin 09, 19):
//
//	● Write(~/vault/note.txt)
//	  ⎿  Blocked by auto mode · /permissions to review · see https://…
//	     │ Auto mode: [Destructive or Unwanted Actions]
func autoBlockedRows(v toolView, c RenderCtx) []sline {
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	bold := sub
	bold.Bold = true
	var out []sline
	if v.name == "Bash" || v.auto.Decision == autoUnavailable {
		out = []sline{{plainSpan("  "), {text: "Did not run ", sp: sub}, {text: "1", sp: bold}, {text: " call", sp: sub}}}
		title, arg := toolTitle(v.name, v.args)
		arg = displayArg(v.name, arg, v.ws)
		what := term.Sanitize(title, term.Inline)
		if arg = strings.TrimSpace(term.Sanitize(arg, term.Inline)); arg != "" {
			what += "(" + arg + ")"
		}
		if v.name == "Bash" && arg != "" {
			what = "$ " + arg
		}
		w := max(c.W-ResultIndent, 1)
		out = append(out, resultBlock([]sline{truncSpans(sline{{text: what, sp: sub}}, w, g.Ellipsis)}, c)...)
	} else {
		hv := v
		hv.phase = phaseError
		out = toolHeader(hv, c)
	}
	if v.auto.Decision == autoUnavailable {
		// Claude Code: "Not run · auto mode's check had no usable answer".
		return append(out, resultBlock([]sline{{{text: "Not run " + g.Sep + " auto mode's check had no usable answer", sp: sub}}}, c)...)
	}
	blockedRow := sline{{text: "Blocked by auto mode " + g.Sep + " /permissions to review", sp: sub}}
	switch {
	case c.O.Auto.isAnswered(v.callID):
		// Answered on the after-turn card (Claude Code 2.1.351).
		blockedRow = sline{{text: "Blocked by auto mode", sp: sub}}
	case v.name != "Bash":
		link := span{text: AutoModeDocsURL, sp: sub}
		if c.O.Hyperlinks {
			link.link = AutoModeDocsURL
		}
		blockedRow = append(blockedRow, span{text: " " + g.Sep + " see ", sp: sub}, link)
	}
	rw0 := max(c.W-ResultIndent, 1)
	out = append(out, resultBlock(wrapSpans(blockedRow, rw0, rw0), c)...)
	reason := strings.TrimSpace(term.Sanitize(v.auto.Reason, term.Inline))
	if reason == "" {
		return out
	}
	bar := []span{plainSpan(strings.Repeat(" ", ResultIndent)), {text: g.Bar, sp: theme.Spec{Faint: true}}, plainSpan(" ")}
	rw := max(c.W-ResultIndent-term.Width(g.Bar)-1, 1)
	if rs := []rune(reason); len(rs) > autoReasonMax {
		reason = string(rs[:autoReasonMax-1]) + g.Ellipsis
	}
	for _, r := range wrapSpans([]span{{text: "Auto mode: " + reason, sp: sub}}, rw, rw) {
		out = append(out, r.prefixed(bar...))
	}
	return out
}

// toolHeader renders "● Title(arg)": wrapped with a 6-column hanging
// indent, cut to two lines ending in "…)"; the detailed view shows all
// of it (see toolHeaderOf).
func toolHeader(v toolView, c RenderCtx) []sline {
	title, arg := toolTitle(v.name, v.args)
	if c.O.Detailed {
		// The detailed view shows a file's path as the call gave it
		// (Claude Code 2.1.358, live: Read and NotebookEdit).
		if r, ok := toolRenderer(v.name); ok && r.ArgDetailed != nil {
			arg = r.ArgDetailed(v.args)
		}
		return toolHeaderOf(v, title, arg, c)
	}
	return toolHeaderOf(v, title, displayArg(v.name, arg, v.ws), c)
}

// toolHeaderOf is toolHeader with the title and the argument given.
func toolHeaderOf(v toolView, title, arg string, c RenderCtx) []sline {
	th, g := c.O.Theme, c.O.Glyphs
	title = term.Sanitize(title, term.Inline)
	// The header keeps two rows: cap a huge argument before sanitising
	// and wrapping it (64 bytes per cell covers any grapheme cluster).
	arg, cut := capBytes(arg, 64*max(c.W, 20))
	if c.O.Detailed {
		// The detailed view keeps the argument's lines (Claude Code
		// 2.1.358, live: a Bash command of several lines).
		arg = expandTabs(term.Sanitize(arg, term.Markdown))
	} else {
		arg = term.Sanitize(arg, term.Inline)
	}
	if cut {
		arg += g.Ellipsis
	}
	spans := []span{{text: title, sp: theme.Spec{Bold: true}}}
	if arg != "" {
		spans = append(spans, plainSpan("("+arg+")"))
	}
	bw := term.Width(g.Bullet) + 1
	hang := max(headerHang, bw)
	if c.O.Detailed {
		// The detailed view shows the whole argument, its later rows
		// under the bracket (Claude Code 2.1.358, live: a Bash command
		// of five rows and a Read path of three start at column 6,
		// `Edit Notebook(` goes on at column 15).
		if h := bw + term.Width(title); h < c.W/2 {
			hang = h
		}
	}
	var lines []sline
	if c.O.Detailed {
		lines = wrapSpansFill(spans, c.W-bw, c.W-hang)
	} else {
		lines = wrapSpans(spans, c.W-bw, c.W-hang)
	}
	if len(lines) > 2 && !c.O.Detailed {
		tail := g.Ellipsis + ")"
		lines = append(lines[:1], append(truncSpans(lines[1], c.W-hang-term.Width(tail), ""), plainSpan(tail)))
	}
	bullet := g.Bullet
	if v.blinks() && !anim.BlinkOn(c.O.Now.Sub(v.started()), c.O.Motion) {
		bullet = strings.Repeat(" ", term.Width(g.Bullet))
	}
	var bsp theme.Spec
	switch v.phase {
	case phaseOK:
		bsp = th.Spec(theme.Success)
	case phaseError, phaseDenied, phaseExpired, phaseInterrupted, phaseNoResult:
		bsp = th.Spec(theme.Error)
	default:
		bsp = th.Spec(theme.Subtle)
	}
	if c.flash && (v.phase == phaseOK || v.phase == phaseError) {
		bsp = th.Spec(theme.TextStrong)
		bsp.Bold = true
	}
	ind := plainSpan(strings.Repeat(" ", hang))
	for i, l := range lines {
		if i == 0 {
			lines[i] = l.prefixed(span{text: bullet, sp: bsp}, plainSpan(" "))
		} else if len(l) > 0 {
			lines[i] = l.prefixed(ind)
		}
	}
	return lines
}

// backgroundHintRows is REND-10's (tui/21) hint to move a command that
// has run for BackgroundHintAfter to the background, on its own dim row
// (Claude Code's ToolProgressHint, 5 columns in). A running group shows
// it under its hint line.
func backgroundHintRows(v toolView, c RenderCtx) []sline {
	if c.O.BackgroundHint == "" || v.name != "Bash" || !v.ticks() || c.O.Now.Sub(v.ts.StartedAt) < BackgroundHintAfter {
		return nil
	}
	sub := c.O.Theme.Spec(theme.Subtle)
	return wrapSpans([]span{{text: "(" + c.O.BackgroundHint + ")", sp: sub}}, c.W-ResultIndent, c.W-ResultIndent)
}

// shellWhereRows names what a running command is for and where it runs
// (the call's description and cwd, from tool.output). The directory
// shows in every view when it is not the session's primary root
// (shell.md); the description only in the detailed view (Claude Code's
// row is the command).
func shellWhereRows(v toolView, c RenderCtx) []sline {
	if v.ts == nil {
		return nil
	}
	var about []string
	if d := strings.TrimSpace(term.Sanitize(v.ts.Description, term.Inline)); d != "" && c.O.Detailed {
		about = append(about, d)
	}
	if d := strings.TrimSpace(term.Sanitize(v.ts.Cwd, term.Inline)); d != "" && (c.O.Detailed || !sameDir(d, c.S.Info().WorkspacePath)) {
		about = append(about, "in "+d)
	}
	if len(about) == 0 {
		return nil
	}
	sub := c.O.Theme.Spec(theme.Subtle)
	return wrapSpans([]span{{text: strings.Join(about, " "+c.O.Glyphs.Sep+" "), sp: sub}}, c.W-ResultIndent, c.W-ResultIndent)
}

// toolRows renders the default "  ⎿  " rows for a call's phase.
func toolRows(v toolView, c RenderCtx) []sline {
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	one := func(spans ...span) []sline { return resultBlock([]sline{spans}, c) }
	switch v.phase {
	case phasePending:
		return one(span{text: "Waiting" + g.Ellipsis, sp: sub})
	case phaseApproval:
		// Claude Code 2.1.341 (live) draws a call waiting for approval as
		// its header alone: `● Write(note.txt)`, `● Update(edit.txt)`.
		return nil
	case phaseRunning:
		// REND-10 live tail (tui/20, tui/21): "Running… (9s · timeout
		// 30s)", then the latest three output lines under "… +N lines"
		// when earlier ones are hidden (all of them in Detailed).
		var meta []string
		if v.ts != nil && !v.ts.StartedAt.IsZero() {
			end := c.O.Now
			if !v.ts.EndedAt.IsZero() {
				end = v.ts.EndedAt
			}
			meta = append(meta, anim.FormatElapsed(max(end.Sub(v.ts.StartedAt), 0)))
		}
		if to := v.timeout(); to > 0 {
			meta = append(meta, "timeout "+formatTimeout(to))
		}
		paren := ""
		if len(meta) > 0 {
			paren = " (" + strings.Join(meta, " "+g.Sep+" ") + ")"
		}
		var lines []string
		if v.ts != nil && v.ts.Tail != "" {
			tail := strings.TrimRight(term.Sanitize(term.AlignTabColumns(v.ts.Tail), term.ToolOutput), "\n")
			if strings.TrimSpace(tail) != "" {
				lines = strings.Split(tail, "\n")
			}
		}
		rows := []sline{{span{text: "Running" + g.Ellipsis + paren, sp: sub}}}
		rows = append(rows, backgroundHintRows(v, c)...)
		rows = append(rows, shellWhereRows(v, c)...)
		if len(lines) == 0 {
			return resultBlock(rows, c)
		}
		if !c.O.Detailed && len(lines) > 3 {
			hidden := len(lines) - 3
			lines = lines[hidden:]
			rows = append(rows, sline{tokSpan(th, theme.Subtle, g.Ellipsis+" +"+plural(hidden, "line"))})
		}
		return resultBlock(append(rows, previewRows(lines, len(lines), theme.Spec{}, c)...), c)
	case phaseOK:
		out, note := v.fullOutput(c)
		out, notes := v.shellNotes(out, c)
		oc := c
		if v.name == "Bash" && c.O.Detailed {
			oc.W = max(c.W-outputMargin, ResultIndent+1)
		}
		body := outputRows(out, false, oc)
		if blocks := v.imageBlocks(c); blocks != nil {
			body = blocks
		}
		if en := v.exitNote(); en != "" && strings.TrimSpace(out) == "" {
			// Claude Code: a quiet command whose exit code is no failure
			// (grep without a match) shows what the code means in place
			// of `(No output)`.
			body = resultBlock([]sline{{tokSpan(c.O.Theme, theme.Subtle, en)}}, c)
		}
		if warn := largeMCPWarning(v.name, out, c); warn != nil {
			txt := outputText(out, c)
			body = resultBlock(append([]sline{warn}, previewRows(strings.Split(txt, "\n"), 3, theme.Spec{}, c)...), c)
		}
		diff := bashEditDiffRows(v, c)
		if diff != nil && strings.TrimSpace(out) == "" && v.exitNote() == "" {
			body = nil // Claude Code: no `(No output)` above the files
		}
		return append(append(append(append(body, note...), timeoutRows(v, c)...), notes...), diff...)
	case phaseError:
		out, note := v.fullOutput(c)
		out, notes := v.shellNotes(out, c)
		if v.exitCode != nil {
			return append(append(append(exitRows(*v.exitCode, out, c), note...), timeoutRows(v, c)...), notes...)
		}
		if v.refused && !c.O.Detailed {
			// The whole refusal, broken at words; of a refusal with
			// advice for the model ("Permission to use Write has been
			// denied because … is running in don't ask mode.
			// IMPORTANT: …") the sentence before the advice.
			if i := strings.Index(out, ". IMPORTANT: "); i >= 0 {
				out = out[:i+1]
			}
			wide := c
			wide.O.Detailed = true
			return append(append(append(outputRows(out, true, wide), note...), timeoutRows(v, c)...), notes...)
		}
		return append(append(append(outputRows(out, true, c), note...), timeoutRows(v, c)...), notes...)
	case phaseDenied:
		if v.stopTurn {
			return interruptedRows(c, false)
		}
		// Claude Code: `Not run · rejected`, without the comment (it
		// went to the model).
		return rejectedRows(c, 1, true)
	case phaseExpired:
		return one(span{text: "Approval expired", sp: sub})
	case phaseInterrupted:
		return interruptedRows(c, v.sendNow)
	default:
		return one(span{text: "(No result)", sp: sub})
	}
}

// imageBlocks are the result rows of an MCP tool whose result holds an
// image, in the detailed view: Claude Code 2.1.358 (live) draws each
// part as a result of its own, `⎿  a picture`, `⎿  [Image]`, `⎿  [Image:
// source: <file>]`. nil otherwise.
func (v *toolView) imageBlocks(c RenderCtx) []sline {
	if !c.O.Detailed || v.result == nil || !strings.HasPrefix(v.name, "mcp__") {
		return nil
	}
	blocks := resultOf(v.result).Blocks
	if len(blocks) < 2 {
		return nil
	}
	var rows []sline
	for _, b := range blocks {
		rows = append(rows, outputRows(b, false, c)...)
	}
	return rows
}

// largeMCPTokens is Claude Code's hl: an MCP result estimated above it
// (four characters a token) carries a warning row.
const largeMCPTokens = 10000

// largeMCPWarning is Claude Code's `⚠ Large MCP response (~12.3k tokens)
// · can fill context quickly` above the result of an MCP tool (nil for
// other tools and smaller results).
func largeMCPWarning(name, out string, c RenderCtx) sline {
	if !strings.HasPrefix(name, "mcp__") {
		return nil
	}
	tokens := (int64(len([]rune(out))) + 2) / 4
	if tokens <= largeMCPTokens {
		return nil
	}
	g := c.O.Glyphs
	return sline{tokSpan(c.O.Theme, theme.Warning, g.Warning+" Large MCP response (~"+anim.FormatTokens(tokens)+" tokens) "+g.Sep+" can fill context quickly")}
}

// rejectedRows is `⎿  Not run · rejected` for the only call of a group
// or a call on its own, else `⎿  2 actions not run · rejected` (Claude
// Code's group row for calls rejected with a comment).
func rejectedRows(c RenderCtx, n int, whole bool) []sline {
	g := c.O.Glyphs
	txt := "Not run"
	if !whole {
		txt = plural(n, "action") + " not run"
	}
	txt += " " + g.Sep + " rejected"
	return resultBlock(wrapSpans([]span{{text: txt, sp: c.O.Theme.Spec(theme.Subtle)}}, c.W-ResultIndent, c.W-ResultIndent), c)
}

// deniedRows is `⎿  Not run · permission denied` for the only call of a
// group, else `⎿  2 actions not run · permission denied`: the calls a
// rule, a mode, a setting or a hook refused without asking (Claude Code
// 2.1.358, live, parity scenario norun).
func deniedRows(c RenderCtx, n int, whole bool) []sline {
	g := c.O.Glyphs
	txt := "Not run"
	if !whole {
		txt = plural(n, "action") + " not run"
	}
	txt += " " + g.Sep + " permission denied"
	return resultBlock(wrapSpans([]span{{text: txt, sp: c.O.Theme.Spec(theme.Subtle)}}, c.W-ResultIndent, c.W-ResultIndent), c)
}

// fullOutput is the output an expanded call shows (REND-07): the whole
// output fetched from the daemon when the result holds only the
// model-visible excerpt, else the result's. note is a dim row about the
// fetch ("Loading the full output…", why it failed, where it was cut).
func (v toolView) fullOutput(c RenderCtx) (out string, note []sline) {
	out = v.output
	if v.name == "Agent" {
		// The notes and the report, without the frame and the trailer
		// the model reads around them.
		if p, ok := handback.Parse(out); ok {
			out = p.Text()
		}
	}
	if !c.O.Detailed || v.result == nil || v.ts == nil {
		return out, nil
	}
	if d := resultOf(v.result); !d.Truncated || d.ArtifactID == "" {
		return out, nil
	}
	g := c.O.Glyphs
	row := func(txt string) []sline {
		return resultBlock([]sline{{tokSpan(c.O.Theme, theme.Subtle, txt)}}, c)
	}
	switch v.ts.FullState {
	case state.FullLoading:
		return out, row("Loading the full output" + g.Ellipsis)
	case state.FullFailed:
		return out, row("Full output unavailable: " + term.Sanitize(v.ts.FullErr, term.Inline))
	case state.FullLoaded:
		if v.ts.FullCut {
			return v.ts.Full, row(g.Ellipsis + " output cut at " + formatBytes(int64(len(v.ts.Full))))
		}
		return v.ts.Full, nil
	}
	return out, nil
}

// formatBytes renders a byte count as "512 B", "64 KiB" or "8 MiB".
func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return itoa(int(n>>20)) + " MiB"
	case n >= 1<<10:
		return itoa(int(n>>10)) + " KiB"
	}
	return itoa(int(n)) + " B"
}

// FullOutputRequest names a truncated output a drawn, expanded call
// wants in full.
type FullOutputRequest struct {
	CallID, ArtifactID string
	Size               int64
}

// outputRows is the default result body: the first three lines (all in
// Detailed mode) and a "… +N lines" row; errors start "Error: ".
func outputRows(out string, isErr bool, c RenderCtx) []sline {
	txt := outputText(out, c)
	if strings.TrimSpace(txt) == "" {
		if isErr {
			return errorRows("(no output)", c)
		}
		return resultBlock([]sline{{tokSpan(c.O.Theme, theme.Subtle, "(No output)")}}, c)
	}
	if isErr {
		return errorRows(txt, c)
	}
	return resultBlock(previewRows(strings.Split(txt, "\n"), 3, theme.Spec{}, c), c)
}

// outputMargin is what the detailed view leaves free beside
// Bash output, but not beside an error (Claude Code 2.1.358, live: 110 cells
// of text at 120 columns, 115 for an error).
const outputMargin = 5

// outputText is a tool's output as text to show. The detailed view has it
// as it is, but for control characters, which are dropped (a carriage
// return overwrites nothing), and tabs, which go to 8-column stops
// (Claude Code 2.1.358, live).
func outputText(out string, c RenderCtx) string {
	if c.O.Detailed {
		out = strings.ReplaceAll(strings.ReplaceAll(out, "\r", ""), "\b", "")
		return strings.TrimRight(expandTabs(term.Sanitize(out, term.Markdown)), "\n ")
	}
	return strings.TrimRight(term.Sanitize(term.AlignTabColumns(out), term.ToolOutput), "\n ")
}

// exitNote is what the exit code of a finished command means when it is
// no failure ("No matches found"), "" otherwise.
func (v toolView) exitNote() string {
	if v.name != "Bash" || v.result == nil {
		return ""
	}
	return strings.TrimSpace(term.Sanitize(resultOf(v.result).Shell.ExitNote, term.Inline))
}

// timeout is the timeout of a call that asked for one: the one that
// applied (the daemon clamps it to the maximum) when known, else the
// requested one. Calls that did not ask show none (tui/20).
func (v toolView) timeout() time.Duration {
	to := timeoutArg(v.args)
	if to <= 0 {
		return 0
	}
	if v.result != nil {
		if ms := resultOf(v.result).Shell.TimeoutMs; ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	if v.ts != nil && v.ts.TimeoutMs > 0 {
		return time.Duration(v.ts.TimeoutMs) * time.Millisecond
	}
	return to
}

// sameDir compares two paths, ignoring a trailing slash.
func sameDir(a, b string) bool {
	return b != "" && strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

// shellBracketNotes are the notes older daemons appended to a command's
// model-visible output; a result that carries the shell data renders them
// as rows instead (shellNotes), as it does Claude Code's notes of newer
// ones ("Shell cwd was reset to …", the <sandbox_violations> block).
var shellBracketNotes = []string{"[cwd reset to ", "[command timed out]", "[sandbox: ", "[not sandboxed: ", "[the requested timeout was reduced"}

// shellNotes renders an Bash result's data as dim rows under the
// result (docs/protocol/shell.md, "Client rendering of shell calls") and
// returns the output without the bracketed notes they replace:
//
//	⎿  Shell cwd was reset to /home/dev/src/calc
//	⎿  Timed out after 2m
func (v toolView) shellNotes(out string, c RenderCtx) (string, []sline) {
	if v.name != "Bash" || v.result == nil {
		return out, nil
	}
	sd := resultOf(v.result).Shell
	if !sd.Present() {
		return out, nil
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	for len(lines) > 0 {
		last := strings.TrimSpace(lines[len(lines)-1])
		if last == "</sandbox_violations>" && len(sd.BlockedHosts) > 0 {
			// Claude Code's block of the sandbox's refusals: the
			// blocked hosts row below says it.
			i := len(lines) - 1
			for i >= 0 && strings.TrimSpace(lines[i]) != "<sandbox_violations>" {
				i--
			}
			if i < 0 {
				break
			}
			lines = lines[:i]
			for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
				lines = lines[:len(lines)-1]
			}
			continue
		}
		note := sd.CwdReset && sd.Cwd != "" && last == "Shell cwd was reset to "+sd.Cwd
		for _, p := range shellBracketNotes {
			if strings.HasPrefix(last, p) && strings.HasSuffix(last, "]") {
				note = true
			}
		}
		if !note {
			break
		}
		lines = lines[:len(lines)-1]
	}
	out = strings.Join(lines, "\n")
	var txt []string
	if sd.TimedOut && !saysTimedOut(lines) {
		// Older results end with "[command timed out]"; newer ones say
		// "Command timed out after 1m 30s" under the exit code, as
		// Claude Code's do, and need no row.
		t := "Timed out"
		if sd.TimeoutMs > 0 {
			t += " after " + formatTimeout(time.Duration(sd.TimeoutMs)*time.Millisecond)
		}
		txt = append(txt, t)
	}
	if sd.TimeoutClamped && sd.TimeoutMs > 0 {
		txt = append(txt, "Timeout reduced to the maximum of "+formatTimeout(time.Duration(sd.TimeoutMs)*time.Millisecond))
	}
	if sd.OutputFile != "" && sd.OutputBytes > 0 {
		txt = append(txt, c.O.Glyphs.Ellipsis+" "+formatBytes(sd.OutputBytes)+", full output in "+sd.OutputFile)
	}
	if sd.SandboxNote != "" {
		txt = append(txt, "Not sandboxed: "+sd.SandboxNote)
	}
	if sd.CwdReset && sd.Cwd != "" {
		txt = append(txt, "Shell cwd was reset to "+sd.Cwd)
	}
	var rows []sline
	for _, t := range txt {
		t = term.Sanitize(t, term.Inline)
		rows = append(rows, resultBlock(wrapSpans([]span{{text: t, sp: c.O.Theme.Spec(theme.Subtle)}}, c.W-ResultIndent, c.W-ResultIndent), c)...)
	}
	// The sites the sandbox blocked, and the question about one or about
	// a path (netprompt.go).
	rows = append(rows, netRows([]netCall{{callID: v.callID, hosts: sd.BlockedHosts}}, c)...)
	return out, rows
}

// saysTimedOut reports that a command's result has the timeout line of
// tools.TimedOutText among its first lines.
func saysTimedOut(lines []string) bool {
	for i, l := range lines {
		if i > 1 {
			break
		}
		if strings.HasPrefix(l, "Command timed out") {
			return true
		}
	}
	return false
}

// timeoutRows is the "  ⎿  (timeout 10m)" row of a finished call that
// set a timeout (tui/20).
func timeoutRows(v toolView, c RenderCtx) []sline {
	to := v.timeout()
	if to <= 0 {
		return nil
	}
	return resultBlock([]sline{{tokSpan(c.O.Theme, theme.Subtle, "(timeout "+formatTimeout(to)+")")}}, c)
}

// exitRows renders a failed command (tui/17): "  ⎿  Error: Exit code 2"
// then its output in the error colour.
func exitRows(code int, out string, c RenderCtx) []sline {
	txt := outputText(out, c)
	if strings.HasPrefix(txt, "Exit code ") {
		return errorRows(txt, c) // the output already says it
	}
	if strings.TrimSpace(txt) == "" {
		return errorRows("Exit code "+itoa(code), c)
	}
	return errorRows("Exit code "+itoa(code)+"\n"+txt, c)
}

// OutputPreview renders tool output the way the default body does
// (connector, first lines, "… +N lines"), for custom tool bodies.
func OutputPreview(output string, isErr bool, c RenderCtx) []string {
	return fitLines(outputRows(output, isErr, c), c.W)
}

// renderOrphanResult renders a tool result whose call is not in the
// mirror. Results with a known call render under it instead.
func renderOrphanResult(it *state.Item, c RenderCtx) []string {
	callID, out, isErr := toolResult(it)
	if callID != "" && c.S != nil && c.S.ToolCallItem(callID) != nil {
		return nil
	}
	return fitLines(outputRows(out, isErr, c), c.W)
}

// fitStrings truncates pre-rendered (styled) lines to w cells.
func fitStrings(ls []string, w int) []string {
	for i, l := range ls {
		if term.Width(l) > w {
			ls[i] = term.TruncateWith(l, w, "") // keeps the resets after the cut
		}
	}
	return ls
}

func (l sline) truncate(w int) string { return truncSpans(l, w, "").render(theme.Spec{}) }

// filePathArg is a file tool's path: Claude Code's "file_path", which the
// tools take since sxh 0.1.35, or the "path" of calls stored before.
func filePathArg(args json.RawMessage) string {
	if p := argString(args, "file_path"); p != "" {
		return p
	}
	return argString(args, "path")
}

// fileTools name a file as their argument.
var fileTools = map[string]bool{"Read": true, "Write": true, "Edit": true, "NotebookEdit": true}

// displayArg shows a file tool's path in the workspace relative to it
// (Claude Code 2.1.341: `Write(note.txt)`, `Rejected write to note.txt`);
// other paths and other tools' arguments are unchanged.
func displayArg(name, arg, ws string) string {
	if !fileTools[name] {
		return arg
	}
	return relToWorkspace(arg, ws)
}

// relToWorkspace is p relative to ws when p is an absolute path inside it.
func relToWorkspace(p, ws string) string {
	if ws == "" || !filepath.IsAbs(p) {
		return p
	}
	r, err := filepath.Rel(ws, p)
	if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return p
	}
	return r
}
