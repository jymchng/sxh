package hub

// Plan approval panels of agent teams (Claude Code 2.1.337 bundle: `Z_`
// PlanApprovalRequest, `ox` PlanApprovalResponse, the titled box `Tx`
// and the dashed inset `Jh`; the titles are still in 2.1.346).

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// planShownMax is the most of a plan a panel shows (Claude Code's Ran),
// planFeedbackMax the most of a feedback (_be).
const (
	planShownMax    = 40000
	planFeedbackMax = 4000
)

// Texts a teammate's model reads for its lead's answer (the daemon's
// teams.PlanVerdict).
const (
	planApprovedHead = "[Plan Approved]"
	planRejectedHead = "[Plan Rejected]"
	planApprovedNone = "You can now proceed with implementation"
	planRejectedNone = "Please revise your plan"
)

// planMailRows draws one teammate-message block when it is plan
// approval mail; nil otherwise.
//
// The lead's view of a request, the box and its title in the plan
// colour (title bold), the plan as Markdown between dashed rules, the
// path dim:
//
//	╭──────────────────────────────────────────╮
//	│ Plan Approval Request from mate          │
//	│                                          │
//	│ ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌ │
//	│  <the plan>                              │
//	│ ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌ │
//	│                                          │
//	│ Plan file: /…/plans/<name>.md            │
//	╰──────────────────────────────────────────╯
//
// with a dim `Request ID: <id>` under it in the detailed view. The
// teammate's view of the answer is `✔ Plan approved by team-lead` in a
// success box (`Feedback: …` between dashed rules when there is one,
// then `You can now proceed with implementation. Your plan mode
// restrictions have been lifted.`), or `✘ Plan rejected by team-lead` in
// an error box with the dim `Please revise your plan based on the
// feedback and call ExitPlanMode again.` Claude Code draws these from
// the mailbox frame; sxh's daemon hands the teammate the text its model
// reads ("[Plan Approved] …"), and the panel is drawn from that.
func planMailRows(body, sender string, c transcript.RenderCtx) []string {
	th := c.O.Theme
	sender = nonEmpty(clean(sender), "unknown")
	if strings.HasPrefix(body, "{") {
		var p struct {
			Type         string `json:"type"`
			From         string `json:"from"`
			PlanFilePath string `json:"planFilePath"`
			PlanContent  string `json:"planContent"`
			RequestID    string `json:"requestId"`
			Approved     *bool  `json:"approved"`
			Feedback     string `json:"feedback"`
		}
		if json.Unmarshal([]byte(body), &p) != nil {
			return nil
		}
		switch p.Type {
		case "plan_approval_request":
			inner := max(c.W-4, 1)
			plan := cutTail(p.PlanContent, planShownMax, " [truncated for display]")
			var rows []string
			rows = append(rows, dashedInset(transcript.MarkdownLines(plan, max(inner-2, 1), c.W, c.O), inner, c)...)
			rows = append(rows, "")
			for _, l := range term.Wrap("Plan file: "+clean(p.PlanFilePath), inner) {
				rows = append(rows, th.Render(theme.Subtle, l))
			}
			out := titledBox(theme.ModePlan, "Plan Approval Request from "+sender, rows, c)
			if c.O.Detailed && p.RequestID != "" {
				out = append(out, "  "+th.Render(theme.Subtle, term.Truncate("Request ID: "+clean(p.RequestID), max(c.W-2, 1))))
			}
			return out
		case "plan_approval_response":
			return planVerdictRows(p.Approved != nil && *p.Approved, p.Feedback, sender, c)
		}
		return nil
	}
	switch {
	case strings.HasPrefix(body, planApprovedHead):
		fb := strings.TrimSpace(strings.TrimPrefix(body, planApprovedHead))
		if fb == planApprovedNone {
			fb = ""
		}
		return planVerdictRows(true, fb, sender, c)
	case strings.HasPrefix(body, planRejectedHead):
		fb := strings.TrimSpace(strings.TrimPrefix(body, planRejectedHead))
		if fb == planRejectedNone {
			fb = ""
		}
		return planVerdictRows(false, fb, sender, c)
	}
	return nil
}

// planVerdictRows is the panel of a lead's answer to a plan.
func planVerdictRows(approved bool, feedback, sender string, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	inner := max(c.W-4, 1)
	var rows []string
	if fb := cutTail(strings.TrimSpace(term.Sanitize(feedback, term.Prose)), planFeedbackMax, " [truncated for display]"); fb != "" {
		var lines []string
		for _, para := range strings.Split("Feedback: "+fb, "\n") {
			lines = append(lines, term.Wrap(para, max(inner-2, 1))...)
		}
		rows = append(dashedInset(lines, inner, c), "")
	}
	tok, title, tail, dim := theme.Success, g.Check+" Plan approved by "+sender,
		"You can now proceed with implementation. Your plan mode restrictions have been lifted.", false
	if !approved {
		tok, title, tail, dim = theme.Error, g.Cross+" Plan rejected by "+sender,
			"Please revise your plan based on the feedback and call ExitPlanMode again.", true
	}
	for _, l := range term.Wrap(tail, inner) {
		if dim {
			l = th.Render(theme.Subtle, l)
		}
		rows = append(rows, l)
	}
	return titledBox(tok, title, rows, c)
}

// titledBox is Claude Code's titled panel: a round box in a colour, one
// column of padding, the title bold in that colour, a blank row, the
// body. It spans the width.
func titledBox(tok theme.Token, title string, body []string, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	inner := max(c.W-4, 1)
	sp := th.Spec(tok)
	sp.Bold = true
	edge := func(l, r string) string { return th.Render(tok, l+strings.Repeat(g.BoxH, inner+2)+r) }
	side := th.Render(tok, g.BoxV)
	row := func(l string) string { return side + " " + term.PadRight(term.Truncate(l, inner), inner) + " " + side }
	out := []string{edge(g.RoundTL, g.RoundTR)}
	for _, l := range term.Wrap(clean(title), inner) {
		out = append(out, row(sp.Render(l)))
	}
	out = append(out, row(""))
	for _, l := range body {
		out = append(out, row(l))
	}
	return append(out, edge(g.RoundBL, g.RoundBR))
}

// dashedInset is Claude Code's inset: the lines one column in, between
// two dashed rules w cells wide.
func dashedInset(lines []string, w int, c transcript.RenderCtx) []string {
	rule := c.O.Theme.Render(theme.RuleDashed, strings.Repeat(c.O.Glyphs.Dashed, w))
	out := []string{rule}
	for _, l := range lines {
		out = append(out, " "+l)
	}
	return append(out, rule)
}

// cutTail cuts s at n characters and appends tail when it was longer.
func cutTail(s string, n int, tail string) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimRight(string(r[:n]), " \t\n") + tail
}
