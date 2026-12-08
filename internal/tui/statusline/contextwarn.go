package statusline

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ExtContextPressure is the session's context level as session.context
// last reported it (a ContextPressure).
const ExtContextPressure = "context_pressure"

// ContextPressure is the part of session.context the context warning
// reads (Claude Code 2.1.337's autocompact state and pressure, Pme).
type ContextPressure struct {
	Level           string `json:"level"`
	PercentLeft     int    `json:"percent_left"`
	AutoCompact     bool   `json:"auto_compact"`
	Enforced        bool   `json:"enforced"`
	CompactDisabled bool   `json:"compact_disabled"`
	EffectiveWindow int64  `json:"effective_window"`
	Tokens          int64  `json:"context_tokens"`
}

// ContextWarning is Claude Code's token warning (bundle Tte), shown on
// the notifications row once the context reaches the warning level:
// with auto-compact on, dim, "N% until auto-compact" ("auto-compact
// next" at 0), or "N% context used" when the threshold is not enforced
// (the provider's refusal compacts); with auto-compact off, in the
// error colour, "Context low (N% remaining) · /compact to free up space"
// (without the hint when DISABLE_COMPACT turns /compact off). It is ""
// at the ok level.
func ContextWarning(c Ctx) string {
	if c.S == nil {
		return ""
	}
	p, ok := c.S.Ext(ExtContextPressure).(ContextPressure)
	if !ok || p.Level == "" || p.Level == "ok" {
		return ""
	}
	left := p.PercentLeft
	if !p.Enforced && p.EffectiveWindow > 0 {
		left = max(0, int((float64(p.EffectiveWindow-p.Tokens)/float64(p.EffectiveWindow))*100+0.5))
	}
	if p.AutoCompact {
		text := "auto-compact next"
		switch {
		case !p.Enforced:
			text = fmt.Sprintf("%d%% context used", 100-left)
		case left > 0:
			text = fmt.Sprintf("%d%% until auto-compact", left)
		}
		return c.Theme.Render(theme.Subtle, text)
	}
	text := fmt.Sprintf("Context low (%d%% remaining)", p.PercentLeft)
	if !p.CompactDisabled {
		text += " · /compact to free up space"
	}
	return c.Theme.Render(theme.Error, text)
}
