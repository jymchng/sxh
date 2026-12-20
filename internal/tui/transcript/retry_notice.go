package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// RetryGlyph starts the notice of a retry grant (Claude Code 2.1.337's
// permission_retry system message: "∷", dim).
const RetryGlyph = "∷"

// retryCallMax is where Claude Code cuts a call in the notice.
const retryCallMax = 200

// RetryGrant is the grant of blocked calls approved in /permissions, as
// the daemon keeps it on the item (permission.blocked.retry).
type RetryGrant struct {
	Calls        []string `json:"calls"`
	AtNextPrompt bool     `json:"at_next_prompt"`
	// Record: the /permissions record after the notice, drawn as any
	// command record ("❯ /permissions").
	Record bool `json:"record,omitempty"`
	// Hidden: the grant held for the model's next prompt; no row.
	Hidden bool `json:"hidden,omitempty"`
	// Drawn: on the user item of a retry turn, whose grant the notice
	// and the record before it show; no row.
	Drawn bool `json:"drawn,omitempty"`
	// Notice: an after-turn card answer that is not a one-run retry; the
	// row is "∷ <Notice>", all dim italic (Claude Code 2.1.351's
	// informational row: "Allowed for this session.", "Saved a rule for
	// this project.").
	Notice string `json:"notice,omitempty"`
}

// retryNoticeWords are the two parts of the notice around the calls,
// the words sxh-daemon records for the grant (tools.RetryNotice; a test
// keeps the two alike: a client links no daemon package).
func retryNoticeWords(n int, atNextPrompt bool) (lead, tail string) {
	lead = "Told sxh it may retry"
	if atNextPrompt {
		lead = "At your next prompt, sxh will be told it may retry"
	}
	tail = "Auto mode checks them again; this adds no rule."
	if n == 1 {
		tail = "Auto mode checks it again; this adds no rule."
	}
	return lead, tail
}

// RetryNotice draws the grant as Claude Code 2.1.341 does (live,
// captures/cc-2.1.341/retry-notice), a transcript row that stays where
// /permissions closed, its words fixed when it was written:
//
//	∷ Told Claude it may retry <calls, bold>. Auto mode checks it again; this adds no rule.
//
// in italics, the glyph and the second sentence dim (sxh names itself).
func RetryNotice(g RetryGrant, c RenderCtx) []string {
	th := c.O.Theme
	if n := strings.TrimSpace(term.Sanitize(g.Notice, term.Inline)); n != "" {
		dim := th.Spec(theme.Subtle)
		dim.Italic = true
		ls := wrapSpans([]span{{text: n, sp: dim}}, c.W-2, c.W-2)
		for i, l := range ls {
			if i == 0 {
				ls[i] = l.prefixed(tokSpan(th, theme.Subtle, RetryGlyph+" "))
			} else if len(l) > 0 {
				ls[i] = l.prefixed(plainSpan("  "))
			}
		}
		return fitLines(ls, c.W)
	}
	calls := make([]string, 0, len(g.Calls))
	for _, call := range g.Calls {
		call = strings.Join(strings.Fields(term.Sanitize(call, term.Inline)), " ")
		if r := []rune(call); len(r) > retryCallMax {
			call = string(r[:retryCallMax-1]) + c.O.Glyphs.Ellipsis
		}
		if call != "" {
			calls = append(calls, call)
		}
	}
	if len(calls) == 0 {
		return nil
	}
	lead, tail := retryNoticeWords(len(calls), g.AtNextPrompt)
	italic, bold, dim := theme.Spec{Italic: true}, theme.Spec{Italic: true, Bold: true}, th.Spec(theme.Subtle)
	dim.Italic = true
	ls := wrapSpans([]span{
		{text: lead + " ", sp: italic}, {text: strings.Join(calls, ", "), sp: bold}, {text: ". " + tail, sp: dim},
	}, c.W-2, c.W-2)
	for i, l := range ls {
		if i == 0 {
			ls[i] = l.prefixed(tokSpan(th, theme.Subtle, RetryGlyph+" "))
		} else if len(l) > 0 {
			ls[i] = l.prefixed(plainSpan("  "))
		}
	}
	return fitLines(ls, c.W)
}

// retryOfUser reads the grant off the user item of a turn a retry
// started (source "system", trigger "permission_retry").
func retryOfUser(it *state.Item) (RetryGrant, bool) {
	var ct struct {
		Source  string      `json:"source"`
		Trigger string      `json:"trigger"`
		Retry   *RetryGrant `json:"retry"`
	}
	if json.Unmarshal(it.Content, &ct) != nil || ct.Source != "system" || ct.Trigger != "permission_retry" || ct.Retry == nil {
		return RetryGrant{}, false
	}
	return *ct.Retry, true
}
