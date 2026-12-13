package transcript

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Hook rows (EXT-01): the daemon's system items about hooks, drawn as
// Claude Code 2.1.337 draws its hook attachments and its
// stop_hook_summary (bundle: Ja, Wo, rh's "stop_hook_summary" case):
//
//	∷ PostToolUse:Bash hook error                      (red, italic)
//	  Failed with non-blocking status code: boom       (dim)
//	∷ Ran 2 stop hooks
//	  Stop hook error: [check.sh]: tests fail
//
// The detailed transcript (ctrl+o) uses Claude Code's longer headlines
// ("… hook failed", "… hook reported a problem") and the whole reason.

func init() { RegisterItemOverride(state.ItemSystem, renderHookRow) }

// hookRow is the content of a hook row item.
type hookRow struct {
	Subtype       string   `json:"subtype"`
	HookName      string   `json:"hook_name"`
	HookEvent     string   `json:"hook_event"`
	Command       string   `json:"command"`
	Content       string   `json:"content"`
	Message       string   `json:"message"`
	BlockingError string   `json:"blocking_error"`
	Stderr        string   `json:"stderr"`
	Stdout        string   `json:"stdout"`
	ExitCode      int      `json:"exit_code"`
	TimeoutMs     int64    `json:"timeout_ms"`
	HookCount     int      `json:"hook_count"`
	HookErrors    []string `json:"hook_errors"`
	HookContext   []string `json:"hook_additional_context"`
	Prevented     bool     `json:"prevented_continuation"`
	StopReason    string   `json:"stop_reason"`
	ToolUseID     string   `json:"tool_use_id"`
	// Async marks the row of a background (`async: true`) hook that
	// failed: Claude Code 2.1.346 shows it with the longer headline
	// in the ordinary transcript too (captures/cc-2.1.346/hooks-p1,
	// tui-async-notices.txt).
	Async bool `json:"async"`
}

// Texts of Claude Code 2.1.337.
const (
	hookNonBlockingPrefix = "Failed with non-blocking status code: "
	hookExit127           = "Exit 127, likely a missing program: The check may not have run. See /hooks."
	hookTimeoutAdvice     = `Its output was discarded. Raise the hook's "timeout" to allow more time.`
	hookRowMaxLines       = 5
	hookRowMaxChars       = 200
)

// hookTone is the tone of a line row.
type hookTone int

const (
	hookDim hookTone = iota
	hookGold
	hookRed
)

func renderHookRow(it *state.Item, c RenderCtx) ([]string, bool) {
	var r hookRow
	if json.Unmarshal(it.Content, &r) != nil {
		return nil, false
	}
	switch r.Subtype {
	case "hook_non_blocking_error":
		reason := hookFailureText(r.Stderr, r.Stdout, c.O.Detailed)
		if r.ExitCode == 127 && r.HookEvent == "PreToolUse" {
			reason = strings.TrimSpace(reason + "\n" + hookExit127)
		}
		if c.O.Detailed || r.Async {
			return hookHeadline(r.HookName+" hook failed", hookRed, strings.TrimPrefix(strings.TrimSpace(reason), hookNonBlockingPrefix), c), true
		}
		return hookLine(hookRed, r.HookName+" hook error", hookSubLines(reason, hookRowMaxLines), c), true
	case "hook_blocking_error":
		reason := strings.TrimSpace(r.BlockingError)
		if c.O.Detailed || r.Async {
			return hookHeadline(r.HookName+" hook reported a problem", hookRed, reason, c), true
		}
		return hookLine(hookRed, r.HookName+" hook returned blocking error", hookSubLines(reason, hookRowMaxLines), c), true
	case "hook_stopped_continuation":
		return hookHeadline(r.HookName+" hook stopped Claude", hookGold, r.Message, c), true
	case "hook_cancelled":
		head := r.HookName + " hook"
		if r.Command != "" {
			head += " [" + r.Command + "]"
		}
		head += " timed out"
		if r.TimeoutMs > 0 {
			head += " after " + hookTimeout(r.TimeoutMs)
		}
		return hookHeadline(head, hookRed, hookTimeoutAdvice, c), true
	case "hook_system_message":
		txt := term.Sanitize(r.HookName+" says: "+r.Content, term.ToolOutput)
		var rows []sline
		for _, l := range strings.Split(strings.TrimRight(txt, "\n"), "\n") {
			rows = append(rows, wrapSpans([]span{tokSpan(c.O.Theme, theme.Subtle, l)}, max(c.W-ResultIndent, 1), max(c.W-ResultIndent, 1))...)
		}
		return fitLines(resultBlock(rows, c), c.W), true
	case "hook_success":
		// A hook that ran and succeeded: Claude Code draws nothing, but
		// its detailed transcript counts the PostToolUse
		// hooks of a call under it: "⎿  1 PostToolUse hook ran".
		return hookRanRows(it, r, c), true
	case "async_hook_response":
		// Claude Code shows it in its detailed transcript only.
		if !c.O.Detailed {
			return nil, true
		}
		dim := c.O.Theme.Spec(theme.Subtle)
		bold := dim
		bold.Bold = true
		row := sline{{text: "Async hook ", sp: dim}, {text: term.Sanitize(r.HookEvent, term.Inline), sp: bold}, {text: " completed", sp: dim}}
		return fitLines(resultBlock([]sline{row}, c), c.W), true
	case "stop_hook_summary":
		if len(r.HookErrors) == 0 && len(r.HookContext) == 0 && !r.Prevented {
			return nil, true
		}
		var lines []string
		if r.Prevented && r.StopReason != "" {
			lines = append(lines, r.StopReason)
		}
		for _, e := range r.HookErrors {
			lines = append(lines, "Stop hook error: "+e)
		}
		for _, e := range r.HookContext {
			lines = append(lines, "Stop hook feedback: "+e)
		}
		tone := hookDim
		switch {
		case len(r.HookErrors) > 0:
			tone = hookRed
		case r.Prevented || len(r.HookContext) > 0:
			tone = hookGold
		}
		text := "Ran " + strconv.Itoa(r.HookCount) + " stop hooks"
		if r.HookCount == 1 {
			text = "Ran 1 stop hook"
		}
		return hookLine(tone, text, hookSubLines(strings.Join(lines, "\n"), hookRowMaxLines), c), true
	}
	return nil, false
}

// hookLine is Claude Code's line row: the notice glyph and the text in
// italics (the error colour for a red row, the warning colour on the
// glyph of a gold one, dim otherwise), then dim sub lines under the text.
func hookLine(tone hookTone, text string, sub []string, c RenderCtx) []string {
	th := c.O.Theme
	dim := th.Spec(theme.Subtle)
	gsp, tsp := dim, dim
	switch tone {
	case hookRed:
		gsp, tsp = th.Spec(theme.Error), th.Spec(theme.Error)
	case hookGold:
		gsp = th.Spec(theme.Warning)
	}
	gsp.Italic, tsp.Italic = true, true
	g := c.O.Glyphs.Notice
	hang := term.Width(g) + 1
	w := max(c.W-hang, 1)
	rows := wrapSpans([]span{{text: term.Sanitize(text, term.Inline), sp: tsp}}, w, w)
	for _, l := range sub {
		rows = append(rows, wrapSpans([]span{{text: term.Sanitize(l, term.Inline), sp: dim}}, w, w)...)
	}
	for i, r := range rows {
		if i == 0 {
			rows[i] = r.prefixed(span{text: g + " ", sp: gsp})
		} else if len(r) > 0 {
			rows[i] = r.prefixed(plainSpan(strings.Repeat(" ", hang)))
		}
	}
	return fitLines(rows, c.W)
}

// hookHeadline is Claude Code's older hook row (Wo): the glyph in the
// row's colour, the headline in italics (in the error colour for an
// error, dim otherwise) and the whole reason dim under it.
func hookHeadline(head string, tone hookTone, reason string, c RenderCtx) []string {
	var sub []string
	for _, l := range strings.Split(strings.TrimSpace(reason), "\n") {
		if l = strings.TrimRight(l, " \t\r"); l != "" {
			sub = append(sub, l)
		}
	}
	return hookLine(tone, head, sub, c)
}

// hookSubLines is Claude Code's vr: the non-empty lines trimmed, each
// cut at 200 characters, at most n of them and "… +N more lines".
func hookSubLines(text string, n int) []string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	out := make([]string, 0, n+1)
	for i, l := range lines {
		if i == n {
			break
		}
		if r := []rune(l); len(r) > hookRowMaxChars {
			l = string(r[:hookRowMaxChars]) + "…"
		}
		out = append(out, l)
	}
	if more := len(lines) - len(out); more > 0 {
		word := "lines"
		if more == 1 {
			word = "line"
		}
		out = append(out, "… +"+strconv.Itoa(more)+" more "+word)
	}
	return out
}

var (
	hookTraceTail = regexp.MustCompile(`^(?:\S+|(?:/|[A-Za-z]:\\).*):\d+$|^Traceback \(most recent call last\):$|^File ".*", line \d+$`)
	hookErrorLine = regexp.MustCompile(`^[\w.]*(?:Error|Exception)(?: \[\w+\])?(?::|\s*$)`)
)

// hookFailureText is Claude Code's Du: the hook's stderr (else its
// stdout) without an "Expected schema:" tail; outside the detailed
// transcript a trailing stack position gives way to the error line and
// the text is cut at 200 characters.
func hookFailureText(stderr, stdout string, detailed bool) string {
	txt := stderr
	if strings.TrimSpace(txt) == "" {
		txt = stdout
	}
	if strings.TrimSpace(txt) == "" {
		return ""
	}
	if i := strings.Index(txt, "\n\nExpected schema:"); i >= 0 {
		txt = txt[:i]
	}
	txt = strings.TrimSpace(txt)
	if detailed {
		return txt
	}
	t := strings.TrimSpace(term.Sanitize(txt, term.ToolOutput))
	if i := strings.LastIndex(t, ": "); i >= 0 {
		tail := strings.TrimSpace(t[i+1:])
		if hookTraceTail.MatchString(tail) {
			lines := strings.Split(txt, "\n")
			for j := len(lines) - 1; j >= 0; j-- {
				if hookErrorLine.MatchString(lines[j]) {
					t = strings.TrimSuffix(t, tail) + strings.TrimSpace(lines[j])
					break
				}
			}
		}
	}
	if r := []rune(t); len(r) > hookRowMaxChars {
		t = string(r[:hookRowMaxChars]) + "…"
	}
	return t
}

// hookTimeout words a timeout as Claude Code does: "500ms", "5s",
// "1m 30s".
func hookTimeout(ms int64) string {
	if ms < 1000 {
		return strconv.FormatInt(ms, 10) + "ms"
	}
	s := ms / 1000
	switch {
	case s < 60:
		return strconv.FormatInt(s, 10) + "s"
	case s%60 == 0:
		return strconv.FormatInt(s/60, 10) + "m"
	}
	return strconv.FormatInt(s/60, 10) + "m " + strconv.FormatInt(s%60, 10) + "s"
}

// hookRanSubtypes are the rows of one hook run of a tool call.
var hookRanSubtypes = map[string]bool{"hook_success": true, "hook_non_blocking_error": true, "hook_blocking_error": true}

// hookRanRows is Claude Code 2.1.339's "N PostToolUse hooks ran" (event
// name bold), dim, under a call in the detailed transcript: drawn by the
// first row of the call's hooks of that event, counting them all.
func hookRanRows(it *state.Item, r hookRow, c RenderCtx) []string {
	// Only PostToolUse: Claude Code 2.1.346 (live, captures
	// cc-2.1.346/tool-groups) draws no row for the PreToolUse hooks of a
	// call, whatever their number.
	if !c.O.Detailed || r.ToolUseID == "" || r.HookEvent != "PostToolUse" || c.S == nil {
		return nil
	}
	n, first := 0, ""
	for _, o := range c.S.Items() {
		if o.Type != state.ItemSystem || o.TurnID != it.TurnID {
			continue
		}
		var x hookRow
		if json.Unmarshal(o.Content, &x) != nil || !hookRanSubtypes[x.Subtype] || x.ToolUseID != r.ToolUseID || x.HookEvent != r.HookEvent {
			continue
		}
		if first == "" && x.Subtype == "hook_success" {
			first = o.ID
		}
		n++
	}
	if first != it.ID {
		return nil
	}
	return fitLines(resultBlock([]sline{hookRanLine(n, r.HookEvent, c)}, c), c.W)
}

func hookRanLine(n int, event string, c RenderCtx) sline {
	dim := c.O.Theme.Spec(theme.Subtle)
	bold := dim
	bold.Bold = true
	noun := " hooks ran"
	if n == 1 {
		noun = " hook ran"
	}
	return sline{{text: strconv.Itoa(n) + " ", sp: dim}, {text: event, sp: bold}, {text: noun, sp: dim}}
}

// hookRanRow reports a block drawn as "⎿  N … hooks ran": it hangs under
// its call without a blank row.
func hookRanRow(it *state.Item) bool {
	if it == nil || it.Type != state.ItemSystem {
		return false
	}
	var r hookRow
	return json.Unmarshal(it.Content, &r) == nil && r.Subtype == "hook_success"
}
