package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// autoBlockedToast is the notification of a call the auto mode
// classifier blocked, Claude Code 2.1.337's words (PERM-28):
// "bash blocked by auto mode · /permissions · Auto mode: <reason>".
func autoBlockedToast(tool, reason string, g *term.GlyphSet) string {
	t := strings.ToLower(transcript.ToolDisplayName(tool)) + " blocked by auto mode " + g.Sep + " /permissions"
	if reason = strings.TrimSpace(term.Sanitize(reason, term.Inline)); reason != "" {
		t += " " + g.Sep + " Auto mode: " + reason
	}
	return t
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "permission.blocked" {
			return nil
		}
		var p struct {
			Tool       string `json:"tool"`
			Reason     string `json:"reason"`
			Source     string `json:"source"`
			Classifier struct {
				Unavailable bool `json:"unavailable"`
			} `json:"classifier"`
		}
		if ev.Decode(&p) != nil || p.Source != "classifier" || p.Classifier.Unavailable {
			return nil // a call blocked without a verdict has its row only
		}
		// One row, cut at the width, as Claude Code's.
		m.toast(term.Truncate(autoBlockedToast(p.Tool, p.Reason, m.g), max(m.w-2, 20)), 8*time.Second)
		return nil
	})
}
