package app

import (
	"strconv"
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
		// The turn's output so far: what usage.recorded reported for its
		// finished model calls plus the daemon's estimate of the call
		// streaming now (usage.estimated). Never a client-side guess (D19).
		if t.Usage.Known {
			r.Tokens, r.TokensKnown = t.Usage.Output, true
		}
		if st := m.s.Stream(t.ID); st != nil && st.EstTokens > 0 {
			r.Tokens, r.TokensKnown = r.Tokens+st.EstTokens, true
		}
	} else if m.pending != nil {
		start, r.Now = m.pending.at, m.now
		turnID = m.pending.turnID
	}
	r.Verb = anim.VerbFor(turnID, m.o.PlainVerbs).Present
	r.Anim = anim.Spinner{Start: start, Motion: m.motion(), Colorful: true}
	if t == nil {
		return r
	}
	st := m.s.Stream(t.ID)
	switch {
	case t.Status == state.TurnWaitingForApproval:
		r.Phase = "waiting for approval"
		r.Anim.Motion = stillMotion(r.Anim.Motion)
	case t.Status == state.TurnWaitingForInput:
		r.Phase = "waiting for input"
		r.Anim.Motion = stillMotion(r.Anim.Motion)
	case m.s.Conn().State == state.ConnReconnecting:
		r.Phase = "reconnecting"
	case st != nil && st.Retry != nil:
		r.Phase = retryPhrase(st.Retry)
	default:
		r.Anim.Stallable = t.Status == state.TurnRunning
		if st != nil && st.Phase == "tool_call" && st.Tool != "" {
			r.Phase = "running " + transcript.ToolDisplayName(st.Tool)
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

// stillMotion is the motion of a turn that waits on a person: nothing
// spins (REND-14); the elapsed time still counts.
func stillMotion(m anim.Motion) anim.Motion {
	if m == anim.MotionFull {
		return anim.MotionReduced
	}
	return m
}

// retryKinds words a provider error kind for the activity row.
var retryKinds = map[string]string{
	"rate_limit": "rate limited",
	"overloaded": "provider overloaded",
	"timeout":    "request timed out",
	"server":     "provider error",
	"network":    "network error",
}

// retryPhrase is the activity row's phrase while the daemon waits to try
// a model call again: "rate limited · retrying (attempt 2/3)".
func retryPhrase(r *state.Retry) string {
	what := retryKinds[r.Kind]
	if what == "" {
		what = "provider error"
	}
	out := what + " · retrying"
	if r.Attempt > 0 && r.Max > 0 {
		out += " (attempt " + strconv.Itoa(r.Attempt) + "/" + strconv.Itoa(r.Max) + ")"
	}
	return out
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
