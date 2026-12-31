package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Transcript forms of questions and plans. The tool call
// (AskUserQuestion, ExitPlanMode) draws Claude Code's rows for its
// decision; the question and plan items add nothing while their call is
// shown (PLAN-04).

func init() {
	transcript.RegisterTool("AskUserQuestion", transcript.ToolRenderer{
		Title: "Question",
		Arg: func(args json.RawMessage) string {
			var in struct {
				Questions []state.Question `json:"questions"`
			}
			if json.Unmarshal(args, &in) != nil || len(in.Questions) == 0 {
				return ""
			}
			q := in.Questions[0]
			s := q.Header
			if s == "" {
				s = q.Question
			}
			if n := len(in.Questions); n > 1 {
				s += fmt.Sprintf(" +%d", n-1)
			}
			return s
		},
		Body:            questionCallBody,
		Whole:           questionCallAnswered,
		WholeAlways:     true,
		HiddenUntilDone: true,
	})
	transcript.RegisterTool("ExitPlanMode", transcript.ToolRenderer{Title: "Plan", Whole: planCallRows, WholeAlways: true, HiddenUntilDone: true})

	transcript.RegisterItemRenderer(state.ItemQuestion, renderQuestionItem)
	transcript.RegisterItemRenderer(state.ItemPlan, renderPlanItem)
	transcript.RegisterItemRenderer(state.ItemElicitation, renderElicitationItem)
}

// renderElicitationItem shows how an MCP server's request for input was
// resolved (the pane shows a pending one): `● MCP server “x” requested
// input` with the outcome under it.
func renderElicitationItem(it *state.Item, c transcript.RenderCtx) []string {
	in := state.InteractionOfItem(c.S, it)
	if in == nil || in.Pending() {
		return nil
	}
	th, g := c.O.Theme, c.O.Glyphs
	var p struct {
		Server  string `json:"server"`
		Purpose string `json:"purpose"`
	}
	_ = json.Unmarshal(in.Payload, &p)
	title := "MCP server “" + p.Server + "” requested input"
	if p.Purpose == "sign_in" {
		// The sign-in prompt at a tool call (D349-03): its title.
		title = `Sign in to "` + p.Server + `"`
	}
	out := []string{th.Render(theme.Subtle, g.Bullet) + " " + th.Render(theme.TextStrong, term.Truncate(term.Sanitize(title, term.Inline), max(c.W-2, 1)))}
	var ans struct {
		Action  string                     `json:"action"`
		Content map[string]json.RawMessage `json:"content"`
	}
	_ = json.Unmarshal(in.Answer, &ans)
	switch {
	case in.State == state.InteractionAnswered && ans.Action == dialogs.ElicitAccept:
		line := "Accepted"
		if vals := dialogs.ElicitationSummary(in.Payload, ans.Content); vals != "" {
			line += " " + g.Sep + " " + vals
		}
		return append(out, gutterRow(c, term.Sanitize(line, term.Inline), theme.Text)...)
	case in.State == state.InteractionAnswered:
		return append(out, gutterRow(c, "Declined", theme.Subtle)...)
	case in.State == state.InteractionExpired:
		return append(out, gutterRow(c, "Nobody answered in time", theme.Subtle)...)
	case in.AnsweredBy == "system" && in.Note != "":
		return append(out, gutterRow(c, "Cancelled "+g.Sep+" "+term.Sanitize(in.Note, term.Inline), theme.Subtle)...)
	}
	return append(out, gutterRow(c, "Cancelled", theme.Subtle)...)
}

// callShown reports whether the interaction's tool call is in the mirror
// (its header and result already tell the story).
func callShown(s *state.Session, in *state.Interaction) bool {
	return s != nil && in.CallID != "" && s.ToolCallItem(in.CallID) != nil
}

func gutterRow(c transcript.RenderCtx, text string, tok theme.Token) []string {
	th, g := c.O.Theme, c.O.Glyphs
	lead := "  " + th.Render(theme.Subtle, g.Gutter) + " " + transcript.Gap(g)
	var out []string
	for i, l := range term.Wrap(text, max(c.W-5, 1)) {
		if i > 0 {
			lead = "     "
		}
		out = append(out, lead+th.Render(tok, l))
	}
	return out
}

func renderQuestionItem(it *state.Item, c transcript.RenderCtx) []string {
	in := state.InteractionOfItem(c.S, it)
	if in == nil || callShown(c.S, in) {
		return nil
	}
	th, g := c.O.Theme, c.O.Glyphs
	qs := in.Questions()
	title := "Question"
	if len(qs) > 0 {
		title += ": " + qs[0].Question
	}
	out := []string{th.Render(theme.Subtle, g.Bullet) + " " + th.Render(theme.TextStrong, term.Truncate(term.Sanitize(title, term.Inline), max(c.W-2, 1)))}
	switch in.State {
	case state.InteractionPending:
		return append(out, gutterRow(c, "Waiting for an answer"+g.Ellipsis, theme.Subtle)...)
	case state.InteractionExpired:
		return append(out, gutterRow(c, "Nobody answered in time", theme.Subtle)...)
	case state.InteractionCancelled:
		if in.AnsweredBy == "system" && in.Note != "" {
			return append(out, gutterRow(c, "Cancelled "+g.Sep+" "+term.Sanitize(in.Note, term.Inline), theme.Subtle)...)
		}
		return append(out, gutterRow(c, "Declined", theme.Subtle)...)
	}
	if in.AFKTimeoutMs() > 0 {
		return append(out, afkRows(in, c)...)
	}
	var ans struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	_ = json.Unmarshal(in.Answer, &ans)
	for _, q := range qs {
		line := g.Bullet + " " + q.Question + " " + g.Right + " " + answerValue(ans.Answers[q.Question])
		out = append(out, gutterRow(c, term.Sanitize(line, term.Inline), theme.Text)...)
	}
	return out
}

// questionCallBody replaces the model-facing result of a question that
// continued by itself (TOOL-81) with Claude Code's rows; any other
// result keeps the default preview.
func questionCallBody(call, _ *state.Item, c transcript.RenderCtx) []string {
	callID, _, _ := call.ToolCall()
	in := interactionOfCall(c.S, callID, state.ItemQuestion)
	if in == nil || in.AFKTimeoutMs() == 0 {
		return nil
	}
	return afkRows(in, c)
}

// questionCallAnswered is an answered question as Claude Code 2.1.339
// shows it, all dim under a dim bullet:
//
//	● Answered sxh's questions:
//	  ⎿  · Which file name? → delta.txt
//	     · Which color? → purple
//
// Questions left unanswered are not listed.
func questionCallAnswered(call, _ *state.Item, c transcript.RenderCtx) []string {
	callID, _, _ := call.ToolCall()
	in := interactionOfCall(c.S, callID, state.ItemQuestion)
	if in != nil && in.State == state.InteractionCancelled && in.AnsweredBy != "system" {
		return questionCallDeclined(in, c)
	}
	if in == nil || in.State != state.InteractionAnswered || in.AFKTimeoutMs() > 0 {
		return nil
	}
	th, g := c.O.Theme, c.O.Glyphs
	var ans struct {
		Answers     map[string]json.RawMessage `json:"answers"`
		Annotations map[string]struct {
			Notes string `json:"notes"`
		} `json:"annotations"`
	}
	_ = json.Unmarshal(in.Answer, &ans)
	out := []string{th.Render(theme.Subtle, g.Bullet) + " Answered sxh's questions:"}
	if len(ans.Answers) == 0 {
		return []string{} // nothing to show (2.1.358, live)
	}
	lead := "  " + g.Gutter + " " + transcript.Gap(g)
	for _, q := range in.Questions() {
		v, ok := ans.Answers[q.Question]
		if !ok {
			continue
		}
		row := g.Sep + " " + q.Question + " " + g.Right + " " + answerValue(v)
		if n := ans.Annotations[q.Question].Notes; n != "" {
			row += " " + g.Sep + " note: " + n
		}
		// An answer of several lines (pasted) keeps them, each line
		// under the first (Claude Code 2.1.349, live).
		for _, line := range strings.Split(row, "\n") {
			for _, l := range term.Wrap(term.Sanitize(line, term.Inline), max(c.W-5, 1)) {
				out = append(out, th.Render(theme.Subtle, lead+l))
				lead = "     "
			}
		}
	}
	return out
}

// questionCallDeclined is a question the user closed with Esc, as
// Claude Code 2.1.358 shows it (live, OWN-122): each question with its
// options, dim under a dim bullet, and no interrupted row:
//
//	● Declined to answer sxh's questions:
//	  ⎿  · Which colour do you want? (Red / Blue)
//
// sxh showed `● Question(Colour)` over `⎿  Interrupted · What should sxh
// do instead?`.
func questionCallDeclined(in *state.Interaction, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	out := []string{th.Render(theme.Subtle, g.Bullet) + " Declined to answer sxh's questions:"}
	lead := "  " + g.Gutter + " " + transcript.Gap(g)
	for _, q := range in.Questions() {
		var labels []string
		for _, o := range q.Options {
			labels = append(labels, o.Label)
		}
		row := g.Sep + " " + q.Question + " (" + strings.Join(labels, " / ") + ")"
		for _, l := range term.Wrap(term.Sanitize(row, term.Inline), max(c.W-5, 1)) {
			out = append(out, th.Render(theme.Subtle, lead+l))
			lead = "     "
		}
	}
	return out
}

// afkRows are the rows of a question nobody answered in time, as Claude
// Code shows them (2.1.337, live 2026-12-07): the answers selected so
// far (`· Question → Answer`), or every question with its options
// (`· Question (A / B)`), then `● No response after 15s · continued with
// the answers selected so far` (or `… continued without an answer`).
func afkRows(in *state.Interaction, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	var ans struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	_ = json.Unmarshal(in.Answer, &ans)
	var rows []string
	for _, q := range in.Questions() {
		if v, ok := ans.Answers[q.Question]; ok {
			rows = append(rows, g.Sep+" "+q.Question+" "+g.Right+" "+answerValue(v))
		}
	}
	answered := len(rows) > 0
	if !answered {
		for _, q := range in.Questions() {
			var labels []string
			for _, o := range q.Options {
				labels = append(labels, o.Label)
			}
			rows = append(rows, g.Sep+" "+q.Question+" ("+strings.Join(labels, " / ")+")")
		}
	}
	rows = append(rows, g.Bullet+" "+dialogs.AFKNotice(in.AFKTimeoutMs(), answered, g))
	var out []string
	lead := "  " + th.Render(theme.Subtle, g.Gutter) + " " + transcript.Gap(g)
	for _, r := range rows {
		for _, l := range term.Wrap(term.Sanitize(r, term.Inline), max(c.W-5, 1)) {
			out = append(out, lead+th.Render(theme.Subtle, l))
			lead = "     "
		}
	}
	return out
}

// renderPlanItem draws a decided plan whose ExitPlanMode call is not in
// the mirror (the call's own rows show it otherwise: planCallRows).
func renderPlanItem(it *state.Item, c transcript.RenderCtx) []string {
	in := state.InteractionOfItem(c.S, it)
	if in == nil || in.Pending() || callShown(c.S, in) {
		return nil // the plan pane shows a pending plan
	}
	return planRows(in, c)
}

// planCallRows replaces the ExitPlanMode call and its model-facing
// result ("User has approved your plan. …") with Claude Code's rows
// (REND-24); a call that raised no plan and failed ("You are not in
// plan mode. …") shows its error alone.
func planCallRows(call, result *state.Item, c transcript.RenderCtx) []string {
	callID, _, _ := call.ToolCall()
	in := planOfCall(c.S, callID)
	if in == nil {
		if rows := planSubmittedRows(result, c); rows != nil || result == nil || c.O.Detailed {
			return rows
		}
		// Claude Code 2.1.358 (live): a call outside plan mode has no
		// row of its own; its error hangs under the row before it,
		// whole, on as many rows as it takes.
		if r := result.ResultInfo(); r.IsError && strings.TrimSpace(r.Shown) != "" {
			return transcript.ErrorResultRows(r.Shown, c)
		}
		return nil
	}
	if in.Pending() {
		return nil
	}
	return planRows(in, c)
}

// planSubmittedRows is the ExitPlanMode result of a teammate whose plan
// went to its team lead (Claude Code 2.1.337 `dw`,
// awaitingLeaderApproval; the strings are still in 2.1.346), drawn from
// the tool_result item's `plan_submitted`:
//
//	● Plan submitted for team lead approval    (the bullet in the plan colour)
//	  ⎿  Plan file: ~/…/plan.md                                        (dim)
//	     Waiting for team lead approval…                               (dim)
//
// The lead's answer arrives later as a message of its own
// (hub.teammateMailRows). nil when the result is not such a submission.
func planSubmittedRows(result *state.Item, c transcript.RenderCtx) []string {
	if result == nil {
		return nil
	}
	var r struct {
		Submitted *struct {
			PlanPath string `json:"plan_path"`
		} `json:"plan_submitted"`
	}
	if json.Unmarshal(result.Content, &r) != nil || r.Submitted == nil {
		return nil
	}
	data := r.Submitted
	th, g := c.O.Theme, c.O.Glyphs
	out := []string{th.Render(theme.ModePlan, g.Bullet) + " Plan submitted for team lead approval"}
	lead := "  " + g.Gutter + " " + transcript.Gap(g)
	var rows []string
	if path := data.PlanPath; path != "" {
		rows = term.Wrap("Plan file: "+term.Sanitize(term.HomeRel(path, c.O.Home), term.Inline), max(c.W-5, 1))
	}
	rows = append(rows, "Waiting for team lead approval"+g.Ellipsis)
	for _, l := range rows {
		out = append(out, th.Render(theme.Subtle, lead+l))
		lead = "     "
	}
	return out
}

// planRows is a decided plan as Claude Code 2.1.341 draws the
// ExitPlanMode result (live captures cc-2.1.341/plan-rows; "Claude" reads
// "sxh", as in the plan pane's `Here is sxh's plan:`):
//
//	● Approved sxh's plan                      (the bullet in the plan colour)
//	  ⎿  Plan saved to: ~/…/plan.md · /plan to edit                    (dim)
//	     <the plan, as Markdown>
//
//	● Exited plan mode                          (approved, there was no plan)
//
//	  ⎿  Rejected sxh's plan:                                          (dim)
//	     ╭──────────────╮                    (a round box in the plan colour,
//	     │ <the plan>   │                     as wide as its widest line and
//	     ╰──────────────╯                     at least as wide as the row above)
//
// A plan nobody decided (the turn was cancelled, the daemon restarted,
// the approval expired) reads `Interrupted · no decision saved on sxh's
// plan:` over the same box; a rejected or undecided call that had no
// plan shows `No plan found` in the box. The reviewer's feedback went to
// the model and is not drawn, as in Claude Code.
func planRows(in *state.Interaction, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	plan, path := in.Plan()
	plan = strings.TrimRight(plan, "\n ")
	var ans struct {
		Approved bool `json:"approved"`
	}
	_ = json.Unmarshal(in.Answer, &ans)
	inner := max(c.W-5, 1)
	if in.State == state.InteractionAnswered && ans.Approved {
		bullet := th.Render(theme.ModePlan, g.Bullet) + " "
		if strings.TrimSpace(plan) == "" {
			return []string{bullet + "Exited plan mode"} // Claude Code's line for "Exit plan mode?"
		}
		out := []string{bullet + "Approved sxh's plan"}
		lead := "  " + g.Gutter + " " + transcript.Gap(g)
		if path != "" {
			saved := "Plan saved to: " + term.Sanitize(term.HomeRel(path, c.O.Home), term.Inline) + " " + g.Sep + " /plan to edit"
			for _, l := range term.Wrap(saved, inner) {
				out = append(out, th.Render(theme.Subtle, lead+l))
				lead = "     "
			}
		}
		for _, l := range transcript.MarkdownLines(plan, inner, c.W, c.O) {
			out = append(out, lead+l)
			lead = "     "
		}
		return out
	}
	title := "Rejected sxh's plan:"
	if in.State != state.InteractionAnswered {
		title = "Interrupted " + g.Sep + " no decision saved on sxh's plan:"
	}
	if strings.TrimSpace(plan) == "" {
		plan = "No plan found"
	}
	out := []string{th.Render(theme.Subtle, "  "+g.Gutter+" "+transcript.Gap(g)+term.Truncate(title, inner))}
	// The box: border and one column of padding on each side.
	body := transcript.MarkdownLines(plan, max(inner-4, 1), c.W, c.O)
	bw := term.Width(title) - 4
	for _, l := range body {
		bw = max(bw, term.Width(l))
	}
	bw = max(min(bw, inner-4), 1)
	edge := func(l, r string) string {
		return "     " + th.Render(theme.ModePlan, l+strings.Repeat(g.BoxH, bw+2)+r)
	}
	side := th.Render(theme.ModePlan, g.BoxV)
	out = append(out, edge(g.RoundTL, g.RoundTR))
	for _, l := range body {
		out = append(out, "     "+side+" "+term.PadRight(term.Truncate(l, bw), bw)+" "+side)
	}
	return append(out, edge(g.RoundBL, g.RoundBR))
}

// planOfCall is the plan interaction raised by an ExitPlanMode call.
func planOfCall(s *state.Session, callID string) *state.Interaction {
	return interactionOfCall(s, callID, state.ItemPlan)
}

// interactionOfCall is the interaction (item type typ) raised by a tool
// call.
func interactionOfCall(s *state.Session, callID, typ string) *state.Interaction {
	if s == nil || callID == "" {
		return nil
	}
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if it := items[i]; it.Type == typ {
			if in := state.InteractionOfItem(s, it); in != nil && in.CallID == callID {
				return in
			}
		}
	}
	return nil
}
