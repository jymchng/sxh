package app

import (
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// spinner assembles the activity row's inputs from the mirror. All times
// are converted to the daemon's clock (stream activity is stamped with the
// local receive time).
func (m *Model) spinner() statusline.SpinnerRow {
	t := m.s.ActiveTurn()
	now := m.serverNow()
	r := statusline.SpinnerRow{Theme: m.th, Glyphs: m.g, Now: now}
	turnID := ""
	start := now
	if t != nil {
		start, turnID = m.turnStart(t), t.ID
		if t.Usage.Known {
			r.Tokens, r.TokensKnown = t.Usage.Output, true
		}
	} else if m.pending != nil {
		start, r.Now = m.pending.at, m.now
		turnID = m.pending.turnID
	}
	r.Verb = anim.VerbFor(turnID, m.o.PlainVerbs).Present
	r.Anim = anim.Spinner{Start: start, Motion: m.motion(), Colorful: true}
	if t == nil {
		r.Phase = m.hookPhase(turnID) // SessionStart / UserPromptSubmit hooks
		return r
	}
	st := m.s.Stream(t.ID)
	switch {
	case t.Status == state.TurnWaitingForApproval:
		r.Phase = "waiting for approval"
	case t.Status == state.TurnWaitingForInput:
		r.Phase = "waiting for input"
	default:
		r.Anim.Stallable = t.Status == state.TurnRunning
		if st != nil && st.Phase == "tool_call" && st.Tool != "" {
			r.Phase = "running " + transcript.ToolDisplayName(st.Tool)
		}
		// Hooks running for this turn (EXT-01): "<status>… n/m".
		if hp := m.hookPhase(t.ID); hp != "" {
			r.Phase = hp
		}
	}
	if st != nil {
		if st.Thinking != "" && st.ThinkingEnd.IsZero() && !st.ThinkingStart.IsZero() && r.Phase == "" {
			r.Anim.ThinkingFrom = m.toServer(st.ThinkingStart)
		}
		if !st.LastActivity.IsZero() {
			r.Anim.LastActivity = m.toServer(st.LastActivity)
		}
	}
	// A durable item of the turn (a tool call, a result) is activity too.
	items := m.s.Items()
	for i := len(items) - 1; i >= 0 && i >= len(items)-64; i-- {
		if it := items[i]; it.TurnID == t.ID {
			if it.CreatedAt.After(r.Anim.LastActivity) {
				r.Anim.LastActivity = it.CreatedAt
			}
			break
		}
	}
	if r.Anim.LastActivity.IsZero() || r.Anim.LastActivity.Before(start) {
		// No stream activity yet: the silence counts from the turn start.
		r.Anim.LastActivity = start
	}
	return r
}

// toServer converts a local receive time to the daemon's clock.
func (m *Model) toServer(t time.Time) time.Time {
	if !m.skewKnown || m.skew < 0 {
		return t
	}
	return t.Add(-m.skew)
}

// motion is the effective motion: animations freeze while the terminal
// is unfocused (design §4.1, TERM-18).
func (m *Model) motion() anim.Motion {
	if m.frozen() {
		return anim.MotionOff
	}
	return m.o.Motion
}
