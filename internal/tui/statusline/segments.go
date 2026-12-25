package statusline

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Built-in segments and warnings. Feature gates are referenced by their
// daemonlink.Gate names.
//
// Order of the hints (Claude Code 2.1.337, `XEe`): `esc to interrupt`,
// `ctrl+t to hide tasks`, `? for shortcuts`, the agents hint, and the
// tasks pill's `↓ to manage` last.
func init() {
	RegisterSegment(Segment{Name: "mode", Priority: 10, Render: modeSegment})
	RegisterSegment(Segment{Name: "chord", Priority: 15, Render: func(c Ctx) (string, string) {
		if c.Chord == "" {
			return "", ""
		}
		return c.Theme.Render(theme.Subtle, c.Chord+" …"), ""
	}})
	RegisterSegment(Segment{Name: InterruptSegment, Priority: HintPriority, Render: func(c Ctx) (string, string) {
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
	// Claude Code shows `! for shell mode` alone: no mode, pill or hint.
	RegisterSegment(Segment{Name: "shell", Priority: 5, Exclusive: true, Render: func(c Ctx) (string, string) {
		if c.Input != "shell" {
			return "", ""
		}
		return c.Theme.Render(theme.ShellBorder, "! for shell mode"), ""
	}})
	// `? for shortcuts` is the fallback hint (Claude Code 2.1.337): it
	// shows only when no other key hint does (`esc to interrupt`,
	// `ctrl+t to hide tasks`), there is no background-tasks pill, and the
	// mode is the default one: `⏸ manual mode on · ? for shortcuts`, but
	// `⏵⏵ accept edits on (shift+tab to cycle)` and, too narrow for the
	// cycle hint, `⏵⏵ accept edits on`. A custom status line hides it.
	RegisterSegment(Segment{Name: "shortcuts", Priority: 26, Fallback: true, Render: func(c Ctx) (string, string) {
		if c.Busy || !c.ComposerEmpty || c.Chord != "" {
			return "", ""
		}
		if c.S != nil {
			if !defaultMode(c.S.PermissionMode()) || levelsOn(c) {
				return "", ""
			}
			if st, ok := c.S.Ext(ExtCommand).(*CommandState); ok && st != nil {
				return "", ""
			}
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

// BypassIndicator is the footer's bypassPermissions indicator, Claude
// Code's words (owner decision 2026-12-07: the modes read as Claude
// Code's; "auto on" of 2026-12-05 is withdrawn).
const BypassIndicator = "bypass permissions on"

// defaultMode reports the default (manual) permission mode; "" is a
// session whose mode was never set.
// levelsOn reports a session with a proactivity level (session config
// proactivity_level; feature proactivity_level).
func levelsOn(c Ctx) bool {
	return c.S != nil && c.S.Config("proactivity_level") != ""
}

func defaultMode(mode string) bool {
	return mode == "" || mode == "default" || mode == "manual"
}

// modeSegment shows the permission mode the daemon reports (session config
// "permission_mode"; design §2.1 priority 1, PERM-08) in Claude Code
// 2.1.337's words, glyphs and colours (`<symbol> <indicator> on`):
//
//	default            ⏸ manual mode on    (inactive grey)
//	acceptEdits        ⏵⏵ accept edits on  (autoAccept)
//	plan               ⏸ plan mode on      (planMode)
//	dontAsk            ⏵⏵ don't ask on     (error)
//	auto               ⏵⏵ auto mode on     (warning)
//	bypassPermissions  ⏵⏵ bypass permissions on  (error)
//
// Claude Code always shows the indicator, the default mode included
// (`⏸ manual mode on · ? for shortcuts`, with auto mode disabled too);
// sxh hides it only when the daemon reports no modes at all (a session
// without "permission_mode" on a daemon without the permission_modes
// feature).
//
// The detail is the cycle hint `(shift+tab to cycle)`, which Claude Code
// shows after every mode but the default one. Footer decides whether it
// fits (cycleFits).
func modeSegment(c Ctx) (string, string) {
	if c.S == nil {
		return "", ""
	}
	mode := c.S.PermissionMode()
	if mode == "" && !c.gate("permission_modes") {
		return "", ""
	}
	var glyph, text string
	tok := theme.ModeManual
	switch mode {
	case "", "default", "manual":
		glyph, text = c.Glyphs.Pause, "manual mode on"
	case "acceptEdits":
		glyph, text, tok = c.Glyphs.AcceptEdits, "accept edits on", theme.ModeAcceptEdits
	case "plan":
		glyph, text, tok = c.Glyphs.Pause, "plan mode on", theme.ModePlan
	case "dontAsk":
		glyph, text, tok = c.Glyphs.AcceptEdits, "don't ask on", theme.Error
	case "auto":
		glyph, text, tok = c.Glyphs.AcceptEdits, "auto mode on", theme.ModeAuto
	case "bypassPermissions":
		glyph, text, tok = c.Glyphs.AcceptEdits, BypassIndicator, theme.Error
	default:
		glyph, text = c.Glyphs.Pause, mode+" mode on"
	}
	detail := ""
	// A mod's band or pane holding the keys drops the hint (capture 18).
	// With proactivity levels on (--proactivity), Claude Code 2.1.337
	// draws no cycle hint after the mode (footer `rc === "cycle" && !ed`).
	if k := c.key("app:cycleMode", "shift+tab"); k != "" && !defaultMode(mode) && c.gate("session_configure") && c.Val("mods.focus") == "" && !levelsOn(c) {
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
