package hub

import (
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The /goal status rows (BG-31), as Claude Code 2.1.337 draws its
// goal_status attachment (docs/cc-parity/goal-deferral.md "Status rows"):
//
//	◯ Goal not yet met… continuing
//	✔ Goal achieved (1m · 3 turns · 953 tokens)
//	⚠ Goal ended by its own stop rule (1m · 2 turns · 40 tokens)
//	  <the evaluator's reason>
//
// and in the detailed transcript (Ctrl+O), without the hint:
//
//	◯ Goal not yet met… continuing
//	  Goal: <condition>
//	  Reason: <the evaluator's reason>
//
// The not-met row is dim as a whole; the achieved row has a green mark,
// plain text and dim statistics. The statistics are the goal's duration
// (largest unit only), its turns and its tokens. The rows stand above the
// turn's `✻ Worked for …` row, a blank row apart.

func init() {
	transcript.RegisterSummaryLead(goalStatusRows)
}

// goalStatusRows renders the goal evaluations of turn t, a blank row
// between two of them.
func goalStatusRows(t *state.Turn, c transcript.RenderCtx) []string {
	if c.S == nil {
		return nil
	}
	marks := c.S.Background().MarksFor(t.ID)
	var out []string
	for i, ev := range marks {
		var rows []string
		switch ev.Kind {
		case state.MarkGoalNotMet:
			if goalEndedAfter(marks[i+1:]) {
				continue // nothing continues: the `Goal cleared (…)` row says why
			}
			rows = goalStatusRow(c, ev, false)
		case state.MarkGoalAchieved:
			if ev.Unfinished {
				rows = goalEndedRow(c, ev, c.O.Glyphs.Warning, "Goal ended by its own stop rule", theme.Warning, false)
			} else {
				rows = goalStatusRow(c, ev, true)
			}
		case state.MarkStopOverridden:
			// A warning of the daemon, as Claude Code 2.1.354's.
			rows = transcript.NoticeRowGlyph(clean(ev.Notice), theme.Warning, c)
		case state.MarkGoalPaused:
			if ev.Notice != "" { // else summaryExtra's line
				rows = transcript.NoticeRow(clean(ev.Notice), c)
			}
		case state.MarkGoalCleared:
			if ev.Notice != "" { // an unrecoverable error cleared the goal
				rows = transcript.NoticeRowGlyph(clean(ev.Notice), theme.Warning, c)
			}
		case state.MarkGoalFailed:
			rows = goalEndedRow(c, ev, c.O.Glyphs.Cross, "Goal couldn't be achieved", theme.Error, true)
		case state.MarkGoalRetry:
			// `∷ Goal still active · <cause> · retrying in N min (k/3) ·
			// send a message to retry now`, a notice row above the
			// summary row (Claude Code 2.1.351, captures
			// cc-2.1.351/r3-tui 20).
			rows = transcript.NoticeRow(clean(ev.Notice), c)
		}
		if len(rows) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, rows...)
	}
	return out
}

// goalContinueRows renders the prompt of a goal continuation turn t:
// nothing when the evaluation before it already drew its row (the usual
// case), else the same `◯ Goal not yet met… continuing` row built from
// the prompt, which names the condition and the evaluator's reason. A
// session opened after the evaluation has no mark of it (marks come from
// live events), only this prompt.
func goalContinueRows(t *state.Turn, text string, c transcript.RenderCtx) []string {
	if c.S != nil && t != nil {
		ts := c.S.Turns()
		i := len(ts) - 1
		for i >= 0 && ts[i].ID != t.ID {
			i--
		}
		b := c.S.Background()
		for j := i - 1; j >= 0; j-- {
			for _, m := range b.MarksFor(ts[j].ID) {
				if m.Kind == state.MarkGoalNotMet {
					return nil
				}
			}
			if k := ts[j].Metadata["trigger"]; k == "goal_start" || k == "goal_continue" {
				break // the goal's previous turn: no evaluation was seen
			}
		}
	}
	cond, reason := t.Metadata["goal_condition"], t.Metadata["goal_reason"]
	if cond == "" {
		cond, reason = goalContinuation(text)
	}
	return goalStatusRow(c, state.Mark{Kind: state.MarkGoalNotMet, Condition: cond, Reason: reason}, false)
}

// goalContinuation splits the continuation prompt of a daemon before
// 2.1.354's texts (`Continue
// toward the goal: <condition>. Evaluator: <reason>` and a note in
// parentheses on the next line) into the condition and the reason.
func goalContinuation(text string) (cond, reason string) {
	body := strings.TrimSpace(text)
	if i := strings.LastIndex(body, "\n(Automatic continuation"); i >= 0 {
		body = body[:i]
	}
	body = strings.TrimPrefix(body, "Continue toward the goal:")
	const mark = ". Evaluator:"
	if i := strings.Index(body, mark); i >= 0 {
		return strings.TrimSpace(body[:i]), strings.TrimSpace(body[i+len(mark):])
	}
	return strings.TrimSpace(body), ""
}

// goalEndedAfter reports whether the daemon cleared the goal right after
// a not-met evaluation (the iteration limit): the next goal mark of the
// turn is a clear with a cause.
func goalEndedAfter(rest []state.Mark) bool {
	for _, m := range rest {
		switch m.Kind {
		case state.MarkGoalCleared:
			return m.Detail != ""
		case state.MarkGoalNotMet, state.MarkGoalAchieved, state.MarkGoalPaused, state.MarkGoalFailed:
			return false
		}
	}
	return false
}

// goalSeg is a run of row text in one style (the terminal's own when
// plain).
type goalSeg struct {
	text  string
	tok   theme.Token
	plain bool
}

func goalStatusRow(c transcript.RenderCtx, ev state.Mark, met bool) []string {
	th, g := c.O.Theme, c.O.Glyphs
	var segs []goalSeg
	if met {
		segs = append(segs, goalSeg{text: g.Check + " ", tok: theme.Success}, goalSeg{text: "Goal achieved", plain: true})
		if stats := goalStats(ev); stats != "" {
			segs = append(segs, goalSeg{text: " (" + stats + ")", tok: theme.Subtle})
		}
	} else {
		segs = append(segs, goalSeg{text: g.RadioOff + " Goal not yet met" + g.Ellipsis + " continuing", tok: theme.Subtle})
	}
	if !c.O.Detailed {
		// Claude Code's fullscreen renderer draws the row without the
		// ` (ctrl+o to expand)` hint of its classic renderer.
		return wrapGoalSegs(th, segs, c.W)
	}
	out := wrapGoalSegs(th, segs, c.W)
	detail := func(label, text string) {
		if text = clean(text); text == "" {
			return
		}
		for _, l := range term.Wrap(label+text, max(c.W-2, 1)) {
			out = append(out, "  "+th.Render(theme.Subtle, l))
		}
	}
	detail("Goal: ", ev.Condition)
	detail("Reason: ", ev.Reason)
	return out
}

// goalEndedRow is Claude Code's row of a goal that ended without its
// work done: `✘ Goal couldn't be achieved (1m · 3 turns)` in the error
// colour for one the evaluator found impossible, `⚠ Goal ended by its own
// stop rule (…)` with a yellow mark for one only its own limit ended
// (2.1.354); the evaluator's reason dim under it, and the condition in
// the detailed transcript. whole: the text has the mark's colour.
func goalEndedRow(c transcript.RenderCtx, ev state.Mark, mark, text string, tok theme.Token, whole bool) []string {
	th := c.O.Theme
	segs := []goalSeg{{text: mark + " ", tok: tok}, {text: text, tok: tok, plain: !whole}}
	if whole {
		segs = []goalSeg{{text: mark + " " + text, tok: tok}}
	}
	if stats := goalStats(ev); stats != "" {
		segs = append(segs, goalSeg{text: " (" + stats + ")", tok: theme.Subtle})
	}
	// No ` (ctrl+o to expand)` hint: Claude Code's fullscreen renderer
	// draws goal rows without it (as goalStatusRows).
	out := wrapGoalSegs(th, segs, c.W)
	detail := func(text string) {
		if text = clean(text); text == "" {
			return
		}
		for _, l := range term.Wrap(text, max(c.W-2, 1)) {
			out = append(out, "  "+th.Render(theme.Subtle, l))
		}
	}
	detail(ev.Reason)
	if c.O.Detailed && ev.Condition != "" {
		detail("Goal: " + ev.Condition)
	}
	return out
}

// goalStats is `1m · 3 turns · 953 tokens`: each part only when known
// (tokens only when the mirror counted every record of the goal).
func goalStats(ev state.Mark) string {
	var parts []string
	if ev.DurationMs > 0 {
		parts = append(parts, statusline.FormatMostSignificant(time.Duration(ev.DurationMs)*time.Millisecond))
	}
	if ev.Turns > 0 {
		parts = append(parts, plural(ev.Turns, "turn"))
	}
	if ev.TokensKnown {
		parts = append(parts, anim.FormatTokens(ev.Tokens)+" tokens")
	}
	return strings.Join(parts, " · ")
}

// wrapGoalSegs renders segs as one row, word-wrapped to w cells when it
// is longer (each wrapped piece keeps the style of its segment).
func wrapGoalSegs(th *theme.Theme, segs []goalSeg, w int) []string {
	render := func(s goalSeg) string {
		if s.plain {
			return s.text
		}
		return th.Render(s.tok, s.text)
	}
	var plain strings.Builder
	for _, s := range segs {
		plain.WriteString(s.text)
	}
	if w < 1 {
		w = 1
	}
	if term.Width(plain.String()) <= w {
		var b strings.Builder
		for _, s := range segs {
			b.WriteString(render(s))
		}
		return []string{b.String()}
	}
	// Map every rune of the plain text to its segment, then walk the
	// wrapped lines over it (wrapping only drops spaces at the breaks).
	orig := []rune(plain.String())
	owner := make([]int, 0, len(orig))
	for i, s := range segs {
		for range []rune(s.text) {
			owner = append(owner, i)
		}
	}
	var out []string
	at := 0
	for _, line := range term.Wrap(plain.String(), w) {
		var b strings.Builder
		run, cur := []rune{}, -1
		flush := func() {
			if len(run) > 0 {
				b.WriteString(render(goalSeg{text: string(run), tok: segs[cur].tok, plain: segs[cur].plain}))
				run = run[:0]
			}
		}
		for _, r := range line {
			for at < len(orig) && orig[at] != r {
				at++
			}
			o := cur
			if at < len(orig) {
				o = owner[at]
				at++
			}
			if o != cur {
				flush()
				cur = o
			}
			run = append(run, r)
		}
		flush()
		out = append(out, b.String())
	}
	return out
}
