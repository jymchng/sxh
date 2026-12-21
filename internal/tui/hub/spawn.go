package hub

import (
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The spawn block and the agent colours (Claude Code 2.1.337, AGENT-04,
// AGENT-18): two or more Agent calls in a row show as one block, a row
// per agent; an agent type with a colour (its definition's color, none
// for general-purpose) is drawn bold on that colour.

func init() { transcript.RegisterSpawnRenderer(renderSpawn) }

// agentLabel is Claude Code's name for an Agent call's type: "Agent" for
// general-purpose, the type otherwise.
func agentLabel(typ string) string {
	switch typ {
	case "", "general-purpose":
		return "Agent"
	case webFetchAgentType:
		// Claude Code 2.1.353 (D353-103): the detailed view's
		// `● Fetch(<description>)`.
		return "Fetch"
	}
	return typ
}

// webFetchAgentType is the built-in web-fetch agent's type
// (transcript.WebFetchAgentType).
const webFetchAgentType = transcript.WebFetchAgentType

// paintType draws an agent type in its colour, as Claude Code's
// coloured label (bold, the theme's inverse text on the colour); bold
// in the default colour when it has none.
func paintType(th *theme.Theme, label, color string) string {
	tok, ok := theme.AgentColor(color)
	if !ok {
		return th.RenderMerged(clean(label), theme.TextStrong)
	}
	fg := ansi.Color(ansi.Black)
	if !th.Dark {
		fg = ansi.White
	}
	sp := theme.Spec{FG: fg, BG: th.Spec(tok).FG, Bold: true}
	return sp.Render(clean(label))
}

// spawnRow is one agent of a spawn block.
type spawnRow struct {
	label, desc, color string
	child              *state.Subagent
	running, failed    bool
	async              bool
}

func renderSpawn(calls []*state.Item, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	a := c.S.Agents()
	rows := make([]spawnRow, 0, len(calls))
	var start state.Item
	running, failed, done, allAsync, sameType := false, false, 0, true, true
	for i, it := range calls {
		callID, _, args := it.ToolCall()
		child := a.ForCall(callID)
		r := spawnRow{desc: argStr(args, "description"), child: child}
		typ := argStr(args, "subagent_type")
		if child != nil {
			r.desc = nonEmpty(r.desc, child.Description)
			typ = nonEmpty(typ, child.Type)
			r.color = child.Color
		}
		if r.color == "" && typ != "" && typ != "general-purpose" {
			r.color = a.ColorOf(typ)
		}
		r.label = agentLabel(typ)
		result := c.S.ToolResult(callID)
		r.async = argBool(args, "run_in_background") || (child != nil && child.Background)
		if bg, ok := resultData(result)["background"].(bool); ok {
			r.async = r.async || bg
		}
		t := c.S.Turn(it.TurnID)
		ended := t != nil && (state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted)
		switch {
		case result == nil && !ended:
			r.running = true
			running = true
			if start.CreatedAt.IsZero() || it.CreatedAt.Before(start.CreatedAt) {
				start.CreatedAt = it.CreatedAt
			}
		case result == nil:
			r.failed = true
		default:
			_, _, isErr := result.ToolResult()
			r.failed = isErr
		}
		if r.failed {
			failed = true
		} else if !r.running {
			done++
		}
		allAsync = allAsync && r.async
		if i > 0 && r.label != rows[0].label {
			sameType = false
		}
		rows = append(rows, r)
	}
	kind := "agents"
	if sameType && rows[0].label != "Agent" {
		kind = rows[0].label + " agents"
	}
	sub := func(s string) string { return th.Render(theme.Subtle, s) }
	bold := func(s string) string { return th.RenderMerged(s, theme.TextStrong) }
	tok := theme.Success
	switch {
	case running:
		tok = theme.Subtle
	case failed:
		tok = theme.Error
	case done < len(rows):
		tok = theme.Subtle
	}
	b := g.Bullet
	if running && !anim.BlinkOn(c.O.Now.Sub(start.CreatedAt), c.O.Motion) {
		b = blank(term.Width(g.Bullet))
	}
	var head string
	switch {
	case running:
		head = "Running " + bold(itoa(len(rows))) + " " + kind + g.Ellipsis
		if !allAsync {
			head += " " + sub("(ctrl+o to expand)")
		}
	case allAsync:
		n := itoa(done)
		if done != len(rows) {
			n = itoa(done) + " of " + itoa(len(rows))
		}
		head = bold(n) + " background agents launched " + sub("(↓ to manage)")
	default:
		n := itoa(done)
		if done != len(rows) {
			n = itoa(done) + " of " + itoa(len(rows))
		}
		head = bold(n) + " " + kind + " finished " + sub("(ctrl+o to expand)")
	}
	out := []string{term.TruncateWith(th.Render(tok, b)+" "+head, c.W, g.Ellipsis)}
	for i, r := range rows {
		last := i == len(rows)-1
		branch, pipe := "   "+g.BoxL+" ", "   "+g.BoxV+" "
		if last {
			branch, pipe = "   "+g.BoxBL+" ", "     "
		}
		launched := r.async && !r.running && !r.failed
		var name string
		if sameType {
			name = bold(clean(nonEmpty(r.desc, r.label)))
		} else {
			name = paintType(th, r.label, r.color)
			if r.desc != "" {
				name += " (" + clean(r.desc) + ")"
			}
		}
		if !launched && r.child != nil {
			if r.child.Usage != nil && r.child.Usage.ToolCalls > 0 {
				name += " · " + plural(r.child.Usage.ToolCalls, "tool use")
			}
			if n := agentTokens(r.child); n > 0 {
				name += " · " + anim.FormatTokens(n) + " tokens"
			}
		}
		if r.child != nil && r.child.WorktreeBranch != "" {
			// sxh addition (AGENT-15): the isolated agent's branch.
			name += " · " + clean(r.child.WorktreeBranch)
		}
		if r.running {
			name = sub(name)
		}
		out = append(out, term.TruncateWith(branch+name, c.W, g.Ellipsis))
		if launched {
			continue
		}
		var status string
		switch {
		case r.running && r.child != nil && len(r.child.Attention) > 0:
			at := r.child.Attention[0]
			what := "approval"
			if at.Kind == "interaction" {
				what = "an answer"
			}
			out = append(out, term.TruncateWith(pipe+sub(g.Gutter+"  ")+th.Render(theme.Warning, "Waiting for "+what+": "+clean(nonEmpty(at.Summary, at.Tool))+" (↓ to manage)"), c.W, g.Ellipsis))
			continue
		case r.running && r.child != nil && r.child.LastToolInfo != "":
			status = clean(r.child.LastToolInfo)
		case r.running:
			status = "Initializing" + g.Ellipsis
		case r.failed:
			status = "Failed"
		default:
			status = "Done"
		}
		out = append(out, term.TruncateWith(pipe+sub(g.Gutter+"  "+status), c.W, g.Ellipsis))
	}
	return out
}

func blank(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}
