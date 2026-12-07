package app

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The auto mode notifications, as Claude Code 2.1.337 builds them: the
// tool's name and "Auto mode: <reason>" are each cut to 40 cells; blocks
// that follow one another within 8 seconds (or while the notice still
// shows) fold into a count.
const (
	autoToastCut  = 40
	autoToastFold = 8 * time.Second
	autoToastFor  = 8 * time.Second
	// autoNotRunWhy is what follows "Agent's bash not run".
	autoNotRunWhy = "auto mode's check had no usable answer"
)

// autoToasts counts the notifications that fold.
type autoToasts struct {
	blocked, notRun autoFold
}

type autoFold struct {
	count int
	last  time.Time
	until time.Time
}

// next counts one more notice at now and returns the count to show.
func (f *autoFold) next(now time.Time) int {
	if now.Before(f.until) || now.Sub(f.last) < autoToastFold {
		f.count++
	} else {
		f.count = 1
	}
	f.last, f.until = now, now.Add(autoToastFor)
	return f.count
}

// autoBlockedToast is the notification of a call the auto mode
// classifier blocked (PERM-28): the lead `bash blocked by auto mode` (or
// `N recent blocks by auto mode`), in the error colour, and the dim
// ` · /permissions · Auto mode: <reason>`.
func autoBlockedToast(tool, reason string, n int, g *term.GlyphSet) (lead, rest string) {
	lead = term.TruncateWith(strings.ToLower(transcript.ToolDisplayName(tool)), autoToastCut, "…") + " blocked by auto mode"
	if n > 1 {
		lead = strconv.Itoa(n) + " recent blocks by auto mode"
	}
	rest = " " + g.Sep + " /permissions"
	if reason = strings.TrimSpace(term.Sanitize(reason, term.Inline)); reason != "" {
		rest += " " + g.Sep + " " + term.TruncateWith("Auto mode: "+reason, autoToastCut, "…")
	}
	return lead, rest
}

// autoNotRunToast is the notification of a subagent's call that did not
// run because the classifier gave no verdict: `Agent's bash not run`
// (or `N agent actions not run`), in the warning colour, and the dim
// ` · auto mode's check had no usable answer`.
func autoNotRunToast(tool string, n int, g *term.GlyphSet) (lead, rest string) {
	lead = "Agent's " + term.TruncateWith(strings.ToLower(transcript.ToolDisplayName(tool)), autoToastCut, "…") + " not run"
	if n > 1 {
		lead = strconv.Itoa(n) + " agent actions not run"
	}
	return lead, " " + g.Sep + " " + autoNotRunWhy
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type == "tool.execution.completed" {
			// The call ran while this client watched: its "Allowed by
			// auto mode" row may show (transcript.AutoRows).
			var p struct {
				CallID string `json:"call_id"`
			}
			if ev.Decode(&p) == nil {
				m.autoRows.Live(p.CallID)
			}
			return nil
		}
		// A call of this session (permission.blocked) or of one of its
		// subagents (subagent.blocked).
		child := ev.Type == "subagent.blocked"
		if ev.Type != "permission.blocked" && !child {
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
		if ev.Decode(&p) != nil || p.Source != "classifier" {
			return nil
		}
		ft := autoFolds(m)
		if p.Classifier.Unavailable {
			if !child {
				return nil // a call of this session blocked without a verdict has its row only
			}
			lead, rest := autoNotRunToast(p.Tool, ft.notRun.next(m.now), m.g)
			m.toasts.ShowLead(lead, theme.Warning, rest, m.now, autoToastFor)
			return nil
		}
		lead, rest := autoBlockedToast(p.Tool, p.Reason, ft.blocked.next(m.now), m.g)
		m.toasts.ShowLead(lead, theme.Error, rest, m.now, autoToastFor)
		return nil
	})
}

// autoFolds returns the model's fold counters.
func autoFolds(m *Model) *autoToasts {
	if m.autoToasts == nil {
		m.autoToasts = &autoToasts{}
	}
	return m.autoToasts
}
