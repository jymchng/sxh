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
// (AskUserQuestion, ExitPlanMode) shows its header and the daemon's
// result; the question item adds nothing while its call is shown, and
// the plan item keeps a decided plan in a rounded box (PLAN-04).

// planPreviewRows is how much of a decided plan the transcript shows
// before ctrl+o expands it.
const planPreviewRows = 12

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
		HiddenUntilDone: true,
	})
	transcript.RegisterTool("ExitPlanMode", transcript.ToolRenderer{Title: "Plan", Body: planCallBody})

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
		Server string `json:"server"`
	}
	_ = json.Unmarshal(in.Payload, &p)
	title := "MCP server “" + p.Server + "” requested input"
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
	lead := "  " + th.Render(theme.Subtle, g.Gutter) + "  "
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
	if in == nil || in.State != state.InteractionAnswered || in.AFKTimeoutMs() > 0 {
		return nil
	}
	th, g := c.O.Theme, c.O.Glyphs
	var ans struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	_ = json.Unmarshal(in.Answer, &ans)
	out := []string{th.Render(theme.Subtle, g.Bullet) + " Answered sxh's questions:"}
	lead := "  " + g.Gutter + "  "
	for _, q := range in.Questions() {
		v, ok := ans.Answers[q.Question]
		if !ok {
			continue
		}
		row := g.Sep + " " + q.Question + " " + g.Right + " " + answerValue(v)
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
	lead := "  " + th.Render(theme.Subtle, g.Gutter) + "  "
	for _, r := range rows {
		for _, l := range term.Wrap(term.Sanitize(r, term.Inline), max(c.W-5, 1)) {
			out = append(out, lead+th.Render(theme.Subtle, l))
			lead = "     "
		}
	}
	return out
}

func renderPlanItem(it *state.Item, c transcript.RenderCtx) []string {
	in := state.InteractionOfItem(c.S, it)
	if in == nil || in.Pending() {
		return nil // the plan pane shows a pending plan
	}
	th, g := c.O.Theme, c.O.Glyphs
	plan, _ := in.Plan()
	if strings.TrimSpace(plan) == "" {
		// "Exit plan mode?" had no plan to keep: the call's line
		// ("Exited plan mode") says it all, as in Claude Code.
		return nil
	}
	var ans struct {
		Approved bool   `json:"approved"`
		NextMode string `json:"next_mode"`
		Feedback string `json:"feedback"`
	}
	_ = json.Unmarshal(in.Answer, &ans)
	var status string
	tok := theme.Subtle
	switch {
	case in.State == state.InteractionAnswered && ans.Approved:
		status = "Plan approved"
		switch ans.NextMode {
		case ModeAcceptEdits:
			status += " " + g.Sep + " accept edits on"
		case ModeAuto:
			status += " " + g.Sep + " auto mode on"
		}
		tok = theme.Success
	case in.State == state.InteractionAnswered:
		status = "Plan rejected"
		if fb := strings.TrimSpace(ans.Feedback); fb != "" {
			status += ": " + fb
		}
	case in.State == state.InteractionExpired:
		status = "Plan approval expired"
	case in.AnsweredBy == "system":
		// Turn cancelled or daemon restart: nobody decided.
		status = "Plan approval cancelled"
		if note := strings.TrimSpace(in.Note); note != "" {
			status += " " + g.Sep + " " + note
		}
	default:
		status = "Plan rejected"
		if note := strings.TrimSpace(in.Note); note != "" && note != "plan rejected" {
			status += " " + g.Sep + " " + note
		}
	}
	// The plan in a rounded box.
	inner := max(c.W-4, 8)
	body := dialogs.PaneMarkdown(th, plan, inner, 0)
	if !c.O.Detailed && len(body) > planPreviewRows {
		more := len(body) - planPreviewRows + 1
		body = append(body[:planPreviewRows-1:planPreviewRows-1], th.Render(theme.Subtle, fmt.Sprintf("%s +%d lines (ctrl+o to expand)", g.Ellipsis, more)))
	}
	rule := th.Render(theme.Rule, g.RoundTL+strings.Repeat(g.BoxH, inner+2)+g.RoundTR)
	out := []string{rule}
	for _, l := range body {
		out = append(out, th.Render(theme.Rule, g.BoxV)+" "+term.PadRight(term.Truncate(l, inner), inner)+" "+th.Render(theme.Rule, g.BoxV))
	}
	out = append(out, th.Render(theme.Rule, g.RoundBL+strings.Repeat(g.BoxH, inner+2)+g.RoundBR))
	return append(out, gutterRow(c, term.Sanitize(status, term.Inline), tok)...)
}

// planCallBody replaces the model-facing ExitPlanMode result ("The
// user approved the plan. Plan mode is off; …") with fixed wording
// (REND-24, side-by-side 2026-12-03 B8). The plan item below keeps the
// plan box and the decision details.
func planCallBody(call, _ *state.Item, c transcript.RenderCtx) []string {
	callID, _, _ := call.ToolCall()
	text := "Exited plan mode"
	if in := planOfCall(c.S, callID); in != nil && in.State == state.InteractionAnswered {
		var ans struct {
			Approved bool `json:"approved"`
		}
		_ = json.Unmarshal(in.Answer, &ans)
		text = "User rejected the plan"
		if ans.Approved {
			text = "User approved the plan"
			if plan, _ := in.Plan(); strings.TrimSpace(plan) == "" {
				text = "Exited plan mode" // Claude Code's line for "Exit plan mode?"
			}
		}
	}
	return gutterRow(c, text, theme.Subtle)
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
