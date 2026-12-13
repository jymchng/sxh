package dialogs

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The dialog of a Skill call on a skill an MCP server serves (OWN-045),
// Claude Code 2.1.337's (`RQt`, `pQt`, `rTn`, `sTn`), "Claude" read as
// "sxh":
//
//	Use skill "docs:greet"?
//	This skill can direct sxh to run code.
//	Text from the server:
//	  Greets the user.
//	Version sha256:0123456… · Its provider can change it at any time.
//	From the MCP server "docs"
//
//	› 1. Allow once
//	  2. Allow this version of docs:greet (saved in your user settings)
//	  3. Deny
const (
	mcpSkillRunsCode   = "This skill can direct sxh to run code."
	mcpSkillServerText = "Text from the server:"
	mcpSkillNoText     = "The server gives no description of this skill."
	mcpSkillProvider   = "Its provider can change it at any time."
	mcpSkillChanged    = "Skill changed."
	mcpSkillAllowOnce  = "Allow once"
	mcpSkillDeny       = "Deny"
)

// mcpSkillOf returns the MCP skill an approval is about (nil for any
// other approval).
func mcpSkillOf(a *state.Approval) *state.MCPSkillAbout {
	if a == nil || a.About == nil || a.Tool != "Skill" {
		return nil
	}
	return a.About.MCPSkill
}

// mcpSkillOptions are the answers: "Allow once", the daemon's version
// answer (saved in the user settings), "Deny".
func mcpSkillOptions(a *state.Approval) []Option {
	opts := []Option{{Label: mcpSkillAllowOnce, Value: "yes"}}
	for _, g := range a.GrantOptions {
		if g.Scope == "" || g.Scope == "once" || g.ThenMode != "" {
			continue
		}
		label := term.Sanitize(g.Label, term.Inline)
		if label == "" {
			continue
		}
		opts = append(opts, Option{Label: label, Value: "scope:" + g.Scope})
	}
	return append(opts, Option{Label: mcpSkillDeny, Value: "no"})
}

// mcpSkillShortVersion is the version's first 15 characters and "…".
func mcpSkillShortVersion(v string) string {
	r := []rune(v)
	if len(r) > 15 {
		r = r[:15]
	}
	return string(r) + "…"
}

// mcpSkillServerShown is the server as the dialog names it.
func mcpSkillServerShown(server string) string {
	clean := term.Sanitize(server, term.Inline)
	if strings.TrimSpace(server) == "" || clean != server || strings.Contains(server, `"`) {
		return "an MCP server whose name cannot be shown"
	}
	return `the MCP server "` + server + `"`
}

// viewMCPSkill renders the dialog.
func (p *Permission) viewMCPSkill(env Env, a *state.Approval, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	ms := mcpSkillOf(a)
	name := term.Sanitize(ms.Name, term.Inline)
	title := `Use skill "` + name + `"?`
	if term.Width(title) > w-2 {
		title = "Use this skill?"
	}
	if p.o.Agent != "" {
		title += " · from the " + term.Sanitize(p.o.Agent, term.Inline) + " agent"
	}
	out := []string{" " + th.RenderMerged(term.Truncate(title, w-2), theme.Suggestion, theme.TextStrong)}
	first := mcpSkillRunsCode
	if ms.Changed {
		first = mcpSkillChanged + " " + first
	}
	out = append(out, Indent(first, w, 1)...)
	if d := strings.TrimSpace(ms.Description); d != "" {
		out = append(out, Indent(mcpSkillServerText, w, 1)...)
		for _, l := range Indent(term.Sanitize(d, term.Prose), w-2, 1) {
			out = append(out, "  "+th.Render(theme.Subtle, strings.TrimPrefix(l, " ")))
		}
	} else {
		out = append(out, "  "+th.Render(theme.Subtle, mcpSkillNoText))
	}
	out = append(out, Indent("Version "+mcpSkillShortVersion(ms.Version)+" · "+mcpSkillProvider, w, 1)...)
	out = append(out, Indent("From "+mcpSkillServerShown(ms.Server), w, 1)...)
	// The reason when there is one beyond the prompt's own text (plan
	// mode, an ask rule).
	if r := strings.TrimSpace(a.Reason); r != "" && !genericReason(r) && !strings.HasPrefix(r, "Load skill ") && !strings.HasPrefix(r, mcpSkillChanged) {
		out = append(out, "")
		out = append(out, Indent(term.Sanitize(r, term.Inline), w, 1)...)
	}
	out = append(out, "")
	out = append(out, p.sel.View(th, g, w)...)
	if p.notice != "" {
		out = append(out, Indent(th.Render(theme.Warning, p.notice), w, 1)...)
	}
	hint := hintAmend
	switch {
	case !p.o.CanApprove:
		role := p.o.Role
		if role == "" {
			role = "observer"
		}
		hint = "Waiting for an approver · you are attached as " + role
	case env.Session != nil && env.Session.Conn().State != state.ConnConnected:
		hint = "Decisions are disabled while disconnected from sxh-daemon"
	case p.sent:
		hint = "Sending decision…"
	case p.sel.Editing >= 0:
		hint = hintAmending
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: hint}
	if h > 0 && f.Height(len(out)) > h {
		short := []string{out[0], " " + term.Truncate("Version "+mcpSkillShortVersion(ms.Version)+" · From "+mcpSkillServerShown(ms.Server), max1(w-1))}
		out = append(short, p.sel.View(th, g, w)...)
	}
	return f.Render(env, out, w, h)
}
