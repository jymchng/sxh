package transcript

import (
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Failed turns (REND-17). The daemon's turn error is a Go error chain
// such as
//
//	agent: provider openai exhausted retries: provider openai: rate_limit: 429 …
//
// whose provider part "provider <name>: <kind>: <message>" is the
// providers.Error text. Each kind renders as its own notice, a context
// overflow as Claude Code's "Context limit reached" row, and a failure
// that sending the prompt again may cure names that action.

// providerErr matches the providers.Error text inside a turn error.
var providerErr = regexp.MustCompile(`(?s)provider ([^\s:]+): (auth|rate_limit|timeout|cancelled|bad_request|server|overloaded|network|unknown): (.*)$`)

// contextLimit recognises a provider's context-overflow message.
var contextLimit = regexp.MustCompile(`(?i)context[ _]length|context[ _]window|maximum context|context limit|prompt is too long|too many (total )?tokens|input is too long|reduce the length`)

// FailureKind classifies a failed turn's error text.
type FailureKind string

const (
	FailureContextLimit FailureKind = "context_limit"
	FailureAuth         FailureKind = "auth"
	FailureRateLimit    FailureKind = "rate_limit"
	FailureOverloaded   FailureKind = "overloaded"
	FailureTimeout      FailureKind = "timeout"
	FailureNetwork      FailureKind = "network"
	FailureServer       FailureKind = "server"
	FailureBadRequest   FailureKind = "bad_request"
	FailureOther        FailureKind = ""
)

// Failure is a classified turn error.
type Failure struct {
	Kind     FailureKind
	Provider string
	// Message is the provider's message (the whole error for FailureOther).
	Message string
	// Retries reports that the daemon's retries ran out first.
	Retries bool
}

// ClassifyFailure reads a turn's error text.
func ClassifyFailure(msg string) Failure {
	f := Failure{Message: strings.TrimSpace(msg), Retries: strings.Contains(msg, "exhausted retries")}
	m := providerErr.FindStringSubmatch(msg)
	if m != nil {
		f.Provider, f.Message = m[1], strings.TrimSpace(m[3])
		switch m[2] {
		case "auth":
			f.Kind = FailureAuth
		case "rate_limit":
			f.Kind = FailureRateLimit
		case "overloaded":
			f.Kind = FailureOverloaded
		case "timeout":
			f.Kind = FailureTimeout
		case "network":
			f.Kind = FailureNetwork
		case "server":
			f.Kind = FailureServer
		case "bad_request":
			f.Kind = FailureBadRequest
		}
	}
	if (f.Kind == FailureBadRequest || f.Kind == FailureOther) && contextLimit.MatchString(msg) {
		f.Kind = FailureContextLimit
	}
	return f
}

// Retryable reports whether sending the prompt again may succeed without
// any other change.
func (f Failure) Retryable() bool {
	switch f.Kind {
	case FailureRateLimit, FailureOverloaded, FailureTimeout, FailureNetwork, FailureServer:
		return true
	}
	return false
}

// title is the notice's first line, without the provider's message.
func (f Failure) title() string {
	p := term.Sanitize(f.Provider, term.Inline)
	switch f.Kind {
	case FailureContextLimit:
		return "Context limit reached"
	case FailureAuth:
		return "Authentication failed for provider " + p
	case FailureRateLimit:
		return "Rate limited by provider " + p
	case FailureOverloaded:
		return "Provider " + p + " is overloaded"
	case FailureTimeout:
		return "Provider " + p + " timed out"
	case FailureNetwork:
		return "Could not reach provider " + p
	case FailureServer:
		return "Provider " + p + " failed"
	case FailureBadRequest:
		return "Provider " + p + " rejected the request"
	}
	return ""
}

// hint is the dim line under the notice: what to do next.
func (f Failure) hint(sep string) string {
	switch {
	case f.Kind == FailureContextLimit:
		return "/compact or /clear to continue"
	case f.Kind == FailureAuth:
		return "Check the provider's API key (/doctor), then send the prompt again"
	case f.Retryable() && f.Retries:
		return "Retries ran out " + sep + " press up then enter to send the prompt again"
	case f.Retryable():
		return "Press up then enter to send the prompt again"
	}
	return ""
}

// failureRows renders a failed turn's error: a classified provider
// failure as "  ⎿  <title>: <message>" in the error colour with a dim
// hint row, anything else as "  ⎿  Error: <message>".
func failureRows(msg string, c RenderCtx) []sline {
	f := ClassifyFailure(msg)
	if f.Kind == FailureOther {
		return errorRows(msg, c)
	}
	th, g := c.O.Theme, c.O.Glyphs
	errSp := th.Spec(theme.Error)
	head := f.title()
	var rows []sline
	if f.Kind == FailureContextLimit {
		// Claude Code: "Context limit reached · /compact or /clear to continue".
		spans := []span{{text: head, sp: errSp}, tokSpan(th, theme.Subtle, " "+g.Sep+" "+f.hint(g.Sep)+autoCompactOff(c, g.Sep))}
		rows = wrapSpans(spans, c.W-ResultIndent, c.W-ResultIndent)
		if c.O.Detailed && f.Message != "" {
			detail := strings.Split(strings.TrimRight(term.Sanitize(f.Message, term.ToolOutput), "\n"), "\n")
			rows = append(rows, previewRows(detail, len(detail), th.Spec(theme.Subtle), c)...)
		}
		return resultBlock(rows, c)
	}
	lines := strings.Split(strings.TrimRight(term.Sanitize(f.Message, term.ToolOutput), "\n"), "\n")
	if strings.TrimSpace(lines[0]) == "" {
		lines[0] = head
	} else {
		lines[0] = head + ": " + lines[0]
	}
	rows = previewRows(lines, 4, errSp, c)
	if h := f.hint(g.Sep); h != "" {
		rows = append(rows, wrapSpans([]span{tokSpan(th, theme.Subtle, h)}, c.W-ResultIndent, c.W-ResultIndent)...)
	}
	return resultBlock(rows, c)
}

// Claude Code's API error messages (the daemon's turn error_message,
// providers.DescribeAPIError) and the rows its TUI draws for them
// (2.1.337 bundle: xh, Ph, Ch, Tm; the same strings in 2.1.339).
const (
	apiTextPromptTooLong  = "Prompt is too long"
	apiTextCreditBalance  = "Credit balance is too low"
	apiTextRequestTimeout = "Request timed out"
	apiTextInvalidKey     = "Invalid API key · Fix external API key"
	// apiCreditRow is Claude Code's row for the credit refusal.
	apiCreditRow = "Credit balance too low · Add funds: https://platform.claude.com/spending/billing"
	// apiErrorMaxChars cuts the text outside the detailed transcript
	// (Claude Code's RLt).
	apiErrorMaxChars = 1000
)

// apiErrorRows renders Claude Code's API error message of a failed
// turn as Claude Code draws it:
//
//	⎿  Context limit reached · /compact or /clear to continue
//	⎿  Credit balance too low · Add funds: https://platform.claude.com/spending/billing
//	⎿  Request timed out
//	∷ API Error: Request rejected (429) · …   (glyph red, text red italics)
//
// Texts longer than 1000 characters are cut, with "(ctrl+o to expand)",
// outside the detailed transcript.
func apiErrorRows(text string, c RenderCtx) []sline {
	th, g := c.O.Theme, c.O.Glyphs
	errSp := th.Spec(theme.Error)
	inResult := func(txt string) []sline {
		var rows []sline
		for _, l := range strings.Split(strings.TrimRight(term.Sanitize(txt, term.ToolOutput), "\n"), "\n") {
			rows = append(rows, wrapSpans([]span{{text: l, sp: errSp}}, max(c.W-ResultIndent, 1), max(c.W-ResultIndent, 1))...)
		}
		return resultBlock(rows, c)
	}
	switch {
	case text == apiTextPromptTooLong:
		// Claude Code's Ch: the whole row in the error colour.
		return inResult("Context limit reached " + g.Sep + " /compact or /clear to continue" + autoCompactOff(c, g.Sep))
	case strings.HasPrefix(text, apiTextPromptTooLong+" · "):
		return inResult(text + " · /clear to start fresh")
	case text == apiTextCreditBalance, strings.HasPrefix(text, apiTextCreditBalance+" · "):
		// On api.anthropic.com the text ends with " · Add funds:
		// clau.de/add-funds" (providers.TextCreditAddFunds, 2.1.353).
		return inResult(apiCreditRow)
	case text == apiTextRequestTimeout, text == apiTextInvalidKey, strings.HasPrefix(text, "Not logged in · "):
		return inResult(text)
	}
	txt := strings.TrimSpace(term.Sanitize(text, term.ToolOutput))
	cut := false
	if r := []rune(txt); !c.O.Detailed && len(r) > apiErrorMaxChars {
		txt, cut = string(r[:apiErrorMaxChars])+"…", true
	}
	it := errSp.Merge(theme.Spec{Italic: true})
	glyph := g.Notice
	hang := max(term.Width(glyph)+1, 2)
	// Claude Code's column is the terminal's width less 10.
	w := max(c.W-10, 1)
	var rows []sline
	for _, l := range strings.Split(txt, "\n") {
		rows = append(rows, wrapSpans([]span{{text: l, sp: it}}, w, w)...)
	}
	if cut {
		rows = append(rows, sline{tokSpan(th, theme.Subtle, "(ctrl+o to expand)")})
	}
	for i, r := range rows {
		if i == 0 {
			rows[i] = r.prefixed(span{text: glyph, sp: errSp}, plainSpan(strings.Repeat(" ", hang-term.Width(glyph))))
		} else {
			rows[i] = r.prefixed(plainSpan(strings.Repeat(" ", hang)))
		}
	}
	return rows
}

// autoCompactOff is what Claude Code 2.1.339's context limit row adds
// when the user turned auto-compact off (its Ch and ixa).
func autoCompactOff(c RenderCtx, sep string) string {
	if !c.O.AutoCompactOff {
		return ""
	}
	return " " + sep + " auto-compact is off " + sep + " /config to turn it on"
}

// conversationEnded reports a turn of a conversation the model ended
// with EndConversation (error_api conversation_ended).
func conversationEnded(t *state.Turn) bool {
	return t != nil && t.Metadata["error_api"] == "conversation_ended"
}

// endedBoxRows draws the notice of an ended conversation as Claude Code
// 2.1.358 does (live, captures/cc-2.1.358/flags/end-conversation.txt):
// a rounded box as wide as the transcript, its border in the dark gray
// of the dashed rule (rgb 78,78,78 on the dark theme) and the text in
// the default colour, a blank row above it.
//
//	╭──────────────────────────────────────────────────────────────╮
//	│ Claude ended this conversation. Start a new session (or      │
//	│ /clear) to continue.                                         │
//	╰──────────────────────────────────────────────────────────────╯
func endedBoxRows(text string, c RenderCtx) []sline {
	th, g := c.O.Theme, c.O.Glyphs
	border := th.Spec(theme.RuleDashed)
	tl, tr, bl, br, h, v := "╭", "╮", "╰", "╯", "─", "│"
	if g.ASCII {
		tl, tr, bl, br, h, v = "+", "+", "+", "+", "-", "|"
	}
	inner := max(c.W-4, 1)
	rule := strings.Repeat(h, max(c.W-2, 0))
	out := []sline{{span{text: tl + rule + tr, sp: border}}}
	for _, row := range wrapSpans([]span{{text: strings.TrimSpace(term.Sanitize(text, term.Inline))}}, inner, inner) {
		w := 0
		for _, sp := range row {
			w += term.Width(sp.text)
		}
		line := sline{span{text: v, sp: border}, span{text: " "}}
		line = append(line, row...)
		line = append(line, span{text: strings.Repeat(" ", max(inner-w, 0)+1)}, span{text: v, sp: border})
		out = append(out, line)
	}
	return append(out, sline{span{text: bl + rule + br, sp: border}})
}
