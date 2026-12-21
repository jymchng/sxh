package dialogs

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The question that confirms a sign-in Claude started (Claude Code
// 2.1.353, D353-98; live at 120 columns,
// docs/cc-parity/captures/cc-2.1.353/mcp-signin-confirm). After the
// browser step of a sign-in started with a server's authenticate tool,
// Claude Code shows a permission card while the session is idle, with
// No selected:
//
//	 Tool use
//	 osrv — Finish Signing In Tool: (MCP)
//	╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//	 server: "http://127.0.0.1:18931"
//	╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//	 About the osrv — Finish Signing In Tool:
//	 │ Finishes signing in to osrv.
//
//	 │ Finish signing in to osrv? Choose Yes only if you just …
//
//	 Do you want to proceed?
//	   1. Yes
//	 ❯ 2. No
//
//	 esc to cancel
//
// sxh-daemon sends the question as an elicitation that belongs to the
// authenticate tool (internal/extensions/module/mcp_authtool.go): its
// message is the paragraph and its schema's title the server's origin.
// Yes accepts, No declines, Escape cancels (a No for the daemon). The
// colours are those of sxh's card for an MCP tool (permission.go); the
// capture is plain text.

// SignInConfirm reports whether an elicitation's payload is that
// question: purpose sign_in_confirm (docs/protocol/interactions.md), or,
// from a daemon that does not send the purpose, an empty form that
// belongs to the server's authenticate tool, which only sxh-daemon asks
// for (a server waiting for a sign-in sends no request).
func SignInConfirm(purpose, mode, tool string, fields int) bool {
	if mode == "url" || fields != 0 {
		return false
	}
	if purpose != "" {
		return purpose == PurposeSignInConfirm
	}
	return strings.HasPrefix(tool, "mcp__") && strings.HasSuffix(tool, "__authenticate")
}

// PurposeSignInConfirm is the payload's purpose of the question.
const PurposeSignInConfirm = "sign_in_confirm"

// SignInDone and SignInNotDone are the transcript's notice rows once
// the question is answered.
func SignInDone(server string) string { return "Signed in to " + server + "." }

func SignInNotDone(server string) string {
	return "The sign-in to " + server + " didn't finish. Run /mcp to sign in."
}

// signInOrigin is the title of the question's schema.
func signInOrigin(schema json.RawMessage) string {
	var s struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(schema, &s)
	return s.Title
}

func (p *ElicitationPane) viewSignInConfirm(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	server := term.Sanitize(p.server, term.Inline)
	name := server + " — Finish Signing In"
	it := theme.Spec{Italic: true}
	about := th.Spec(theme.Subtle).Merge(it)
	bar := " " + theme.Spec{Faint: true}.Render(g.Bar) + " "
	origin, _ := json.Marshal(term.Sanitize(p.origin, term.Inline))
	rows := []string{
		" " + th.RenderMerged("Tool use", theme.Suggestion, theme.TextStrong),
		" " + theme.Spec{Bold: true}.Render(term.Truncate(name+" Tool:", max1(w-8))) + th.Render(theme.Subtle, " (MCP)"),
		Dashed(env, w),
		" " + term.Truncate("server: "+string(origin), max1(w-2)),
		Dashed(env, w),
		" " + it.Render("About the ") + theme.Spec{Italic: true, Bold: true}.Render(term.Truncate(name, max1(w-18))) + it.Render(" Tool:"),
		bar + about.Render(term.Truncate("Finishes signing in to "+server+".", max1(w-3))),
		"",
	}
	for _, wl := range term.Wrap(strings.TrimSpace(term.Sanitize(p.message, term.Inline)), max1(w-3)) {
		rows = append(rows, bar+about.Render(wl))
	}
	rows = append(rows, "", " Do you want to proceed?")
	for i, label := range []string{"Yes", "No"} {
		text := string(rune('1'+i)) + ". " + label
		if p.cursor == p.accept()+i && p.o.CanAnswer {
			rows = append(rows, " "+th.Render(theme.Suggestion, g.Prompt+" "+text))
		} else {
			rows = append(rows, "   "+text)
		}
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: term.Truncate(p.hint(env), w-1)}
	return f.Render(env, rows, w, h)
}
