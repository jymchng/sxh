package statusline

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Built-in segments and warnings. Feature gates are referenced by their
// daemonlink.Gate names.
func init() {
	RegisterSegment(Segment{Name: "mode", Priority: 10, Render: modeSegment})
	RegisterSegment(Segment{Name: "chord", Priority: 15, Render: func(c Ctx) (string, string) {
		if c.Chord == "" {
			return "", ""
		}
		return c.Theme.Render(theme.Subtle, c.Chord+" …"), ""
	}})
	RegisterSegment(Segment{Name: "interrupt", Priority: 20, Render: func(c Ctx) (string, string) {
		if !c.Busy || c.Chord != "" || c.Role == "observer" {
			return "", "" // observers cannot interrupt
		}
		k := c.key("app:escape", "esc")
		if k == "" {
			return "", ""
		}
		verb := "interrupt"
		if v := c.Val(ValInterruptVerb); v != "" {
			verb = v // `esc to stop` in a subagent's view
		}
		return c.Theme.Render(theme.Subtle, k+" to "+verb), ""
	}})
	RegisterSegment(Segment{Name: "shell", Priority: 5, Render: func(c Ctx) (string, string) {
		if c.Input != "shell" {
			return "", ""
		}
		return c.Theme.Render(theme.ShellBorder, "! for shell mode"), ""
	}})
	RegisterSegment(Segment{Name: "shortcuts", Priority: 60, Render: func(c Ctx) (string, string) {
		if c.Busy || !c.ComposerEmpty || c.Chord != "" || c.Input == "shell" {
			return "", ""
		}
		if c.S != nil && c.S.Background().RunningShells()+c.S.Background().ActiveMonitors() > 0 {
			// Claude Code shows no `? for shortcuts` beside the
			// background-tasks pill (its `↓ to manage` is the hint).
			return "", ""
		}
		if _, cycle := modeSegment(c); cycle != "" {
			// Claude Code shows `? for shortcuts` only when no other hint
			// is: `(shift+tab to cycle)` after a mode is one.
			return "", ""
		}
		k := c.key("app:shortcuts", "?")
		if k == "" {
			return "", ""
		}
		return c.Theme.Render(theme.Subtle, k+" for shortcuts"), ""
	}})
	// No model on the footer's right: Claude Code shows none there (owner
	// decision 2026-12-04, plan A2). The model shows in the welcome
	// header and /model.
	RegisterSegment(Segment{Name: "context", Priority: 20, Right: true, Render: contextSegment})

	RegisterWarning(Warning{Name: "connection", Priority: 0, Render: connectionWarning})
	RegisterWarning(Warning{Name: "role", Priority: 10, Render: func(c Ctx) string {
		if c.Role == "observer" {
			return "attached as observer · you can read this session but not send prompts or approve tools"
		}
		return ""
	}})
}

// BypassIndicator is the footer's bypassPermissions indicator: "auto on"
// (owner decision 2026-12-05; Claude Code says "bypass permissions on").
const BypassIndicator = "auto on"

// modeSegment shows the permission mode the daemon reports (session config
// "permission_mode"; design §2.1 priority 1, PERM-08) in Claude Code
// 2.1.336's words (`<symbol> <indicator> on`): acceptEdits "accept edits
// on", plan "plan mode on", dontAsk "don't ask on", auto "auto mode
// on". bypassPermissions reads "auto on" where Claude Code says "bypass
// permissions on" (owner decision 2026-12-05, a deliberate difference). The default (manual)
// mode shows nothing, as in Claude Code without auto mode: the footer
// keeps "? for shortcuts". Bypass has no cycle hint (it leaves the cycle
// only through Shift+Tab when launched with it).
func modeSegment(c Ctx) (string, string) {
	if c.S == nil {
		return "", ""
	}
	mode := c.S.PermissionMode()
	var glyph, text string
	tok := theme.ModeManual
	cycle := true
	switch mode {
	case "", "default", "manual":
		return "", ""
	case "acceptEdits":
		glyph, text, tok = c.Glyphs.AcceptEdits, "accept edits on", theme.ModeAcceptEdits
	case "plan":
		glyph, text, tok = c.Glyphs.Pause, "plan mode on", theme.ModePlan
	case "dontAsk":
		glyph, text = c.Glyphs.Pause, "don't ask on"
	case "bypassPermissions":
		glyph, text, tok, cycle = c.Glyphs.AcceptEdits, BypassIndicator, theme.Error, false
	default:
		glyph, text = c.Glyphs.Pause, mode+" mode on"
	}
	detail := ""
	if k := c.key("app:cycleMode", "shift+tab"); k != "" && cycle && c.gate("session_configure") {
		detail = c.Theme.Render(theme.Subtle, "("+k+" to cycle)")
	}
	return c.Theme.Render(tok, glyph+" "+text), detail
}

// contextSegment shows `ctx N%` only from real usage data: the last call's
// input tokens over the model's context window, both reported by the
// daemon (D19). Today's daemon reports neither, so it stays hidden.
func contextSegment(c Ctx) (string, string) {
	if c.S == nil {
		return "", ""
	}
	u := c.S.Usage()
	win, _ := c.S.Ext("context_window").(int64)
	if !u.Known || u.LastInput <= 0 || win <= 0 {
		return "", ""
	}
	return fmt.Sprintf("ctx %d%%", u.LastInput*100/win), ""
}

func connectionWarning(c Ctx) string {
	if c.S == nil {
		return ""
	}
	conn := c.S.Conn()
	switch conn.State {
	case state.ConnReconnecting:
		msg := "sxh-daemon connection lost"
		if !conn.RetryAt.IsZero() {
			if d := conn.RetryAt.Sub(c.Now); d > 0 {
				msg += " · reconnecting in " + anim.FormatElapsed(d.Round(1e9))
			} else {
				msg += " · reconnecting…"
			}
		}
		return msg
	case state.ConnClosed:
		if conn.Err != "" {
			return "disconnected from sxh-daemon · " + conn.Err
		}
		return "disconnected from sxh-daemon"
	}
	return ""
}
