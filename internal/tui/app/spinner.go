package app

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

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
	// "thinking with high effort": only for an effort the session set, on
	// a model that takes effort (Claude Code's wzn).
	if e := state.Effort(m.s); e != "" {
		if _, _, supports, known := m.effortInfo(); supports || !known {
			r.EffortSuffix = " with " + effortWord(e) + " effort"
		}
	}
	turnID := ""
	start := now
	if t != nil {
		start, turnID = m.turnStart(t), t.ID
		// Claude Code's clock stops while a prompt waits on the user.
		start = start.Add(m.s.PausedBetween(start, now))
		// The turn's output so far: what usage.recorded reported for its
		// finished model calls plus the daemon's estimate of the call
		// streaming now (usage.estimated). Never a client-side guess (D19).
		if t.Usage.Known {
			r.Tokens, r.TokensKnown = t.Usage.Output, true
		}
		if st := m.s.Stream(t.ID); st != nil && st.EstTokens > 0 {
			r.Tokens, r.TokensKnown = r.Tokens+st.EstTokens, true
		}
		// A foreground child's output counts too, as in Claude Code
		// (REND-14; the daemon's figures, subagent.progress).
		if n := m.s.Agents().ForegroundOutput(t.ID); n > 0 {
			r.Tokens, r.TokensKnown = r.Tokens+n, true
		}
		// A compaction during the turn starts the count again.
		if base, ok := tokenBase(m).byTurn[t.ID]; ok {
			r.Tokens = max(r.Tokens-base, 0)
		}
	} else if m.pending != nil {
		start, r.Now = m.pending.at, m.now
		turnID = m.pending.turnID
	}
	r.Verb = anim.SpinnerVerb(turnID, m.plainVerbs(), m.o.SpinnerVerbs)
	if v := m.taskSpinnerVerb(); v != "" && turnID != "" {
		r.Verb = v
	}
	r.Anim = anim.Spinner{Start: start, Motion: m.motion(), Colorful: true}
	if t == nil {
		r.Phase = m.hookPhase(turnID) // SessionStart / UserPromptSubmit hooks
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
		r.Phase = retryPhrase(st.Retry, now)
	default:
		r.Anim.Stallable = t.Status == state.TurnRunning
		r.Anim.ToolRunning = runningTool(m.s, t.ID) != "" // the verb swells, a silence is no stall
		// No "running <tool>" phrase: Claude Code 2.1.339 names what
		// runs on the tool's group row ("● Running the tests · 2s"),
		// not on this row.
		// A response cut at the output limit is being continued: Claude
		// Code's "picking the thought back up (2 of 3)".
		if st != nil && st.Phase == "output_limit_recovery" {
			r.Phase = anim.RecoveryPhrase(st.Attempt, st.Limit)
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
		if r.Phase == "" {
			r.Phase = thoughtFor(st, m.now)
		}
		if !st.LastActivity.IsZero() {
			r.Anim.LastActivity = m.toServer(st.LastActivity)
		}
	}
	if m.plainVerbs() {
		r.Verb, r.Phase = plainLabel(m, t, st, r.Phase)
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

// tokenBaseState is the activity row's token count at the last
// compaction of each running turn (REND-14: the count resets there).
type tokenBaseState struct{ byTurn map[string]int64 }

func tokenBase(m *Model) *tokenBaseState {
	tb := feature[tokenBaseState](m, "partr.tokenbase")
	if tb.byTurn == nil {
		tb.byTurn = map[string]int64{}
	}
	return tb
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "session.compacted":
			if t := m.s.ActiveTurn(); t != nil {
				var out int64
				if t.Usage.Known {
					out = t.Usage.Output
				}
				if st := m.s.Stream(t.ID); st != nil {
					out += st.EstTokens
				}
				tokenBase(m).byTurn[t.ID] = out
			}
		case "turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted":
			var p struct {
				TurnID string `json:"turn_id"`
			}
			if ev.Decode(&p) == nil {
				delete(tokenBase(m).byTurn, p.TurnID)
			}
		}
		return nil
	})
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
// a model call again: "rate limited · retrying in 4s (attempt 2/3)"; the
// delay counts down from the event and is dropped once it has passed.
func retryPhrase(r *state.Retry, now time.Time) string {
	what := retryKinds[r.Kind]
	if what == "" {
		what = "provider error"
	}
	out := what + " · retrying"
	if r.Delay > 0 && !r.At.IsZero() {
		if left := r.At.Add(r.Delay).Sub(now); left >= time.Second {
			out += " in " + anim.FormatElapsed(left.Truncate(time.Second))
		}
	}
	if r.Attempt > 0 && r.Max > 0 {
		out += " (attempt " + strconv.Itoa(r.Attempt) + "/" + strconv.Itoa(r.Max) + ")"
	}
	return out
}

// plainLabel is the activity row's literal label when the setting
// spinnerVerbs is "plain" (REND-14): "Waiting for model" until output
// arrives, "Reasoning" while reasoning streams, "Running <tool>",
// "Responding", "Compacting conversation" and "Reconnecting" in place of
// the whimsical verb. Waiting on a person and retries keep their phrase.
func plainLabel(m *Model, t *state.Turn, st *state.Stream, phase string) (verb, outPhase string) {
	switch {
	case m.s.Conn().State == state.ConnReconnecting:
		return "Reconnecting", ""
	case t.Status == state.TurnWaitingForApproval || t.Status == state.TurnWaitingForInput || (st != nil && st.Retry != nil):
		return anim.PlainVerb.Present, phase
	}
	if c := state.CompactingState(m.s); c != nil && c.Active {
		return "Compacting conversation", ""
	}
	if st != nil && st.Phase == "tool_call" && st.Tool != "" {
		return "Running " + transcript.ToolDisplayName(st.Tool), ""
	}
	if name := runningTool(m.s, t.ID); name != "" {
		return "Running " + transcript.ToolDisplayName(name), ""
	}
	switch {
	case st != nil && st.Thinking != "" && st.ThinkingEnd.IsZero():
		return "Reasoning", ""
	case st != nil && st.Text != "":
		return "Responding", ""
	}
	return "Waiting for model", ""
}

// runningTool names a tool call of the turn that started and has not
// ended ("" when none).
func runningTool(s *state.Session, turnID string) string {
	items := s.Items()
	for i := len(items) - 1; i >= 0 && i >= len(items)-64; i-- {
		it := items[i]
		if it.TurnID != turnID {
			break
		}
		if it.Type != state.ItemToolCall {
			continue
		}
		callID, name, _ := it.ToolCall()
		if ts := s.Tool(callID); ts != nil && !ts.StartedAt.IsZero() && ts.EndedAt.IsZero() {
			return name
		}
	}
	return ""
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

// The completion flash (REND-18) of a tool call starts when its live end
// event arrives; replayed history never flashes (event hooks run for live
// events only).
func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "tool.execution.completed", "tool.execution.failed":
			var p struct {
				CallID string `json:"call_id"`
			}
			if ev.Decode(&p) == nil {
				m.tr.Flash(p.CallID, m.now)
			}
		}
		return nil
	})
}

// thoughtFor is the phrase "thought for 3s" that follows a reasoning burst
// (Claude Code 2.1.339's CDl): it appears 2 s after the burst started (at
// its end if later) and stays 2 s. now is on the local clock, as the
// stream's stamps.
func thoughtFor(st *state.Stream, now time.Time) string {
	if st.Thinking == "" || st.ThinkingStart.IsZero() || st.ThinkingEnd.IsZero() {
		return ""
	}
	took := st.ThinkingEnd.Sub(st.ThinkingStart)
	from := st.ThinkingEnd
	if s := st.ThinkingStart.Add(2 * time.Second); s.After(from) {
		from = s
	}
	if now.Before(from) || !now.Before(from.Add(2*time.Second)) {
		return ""
	}
	secs := max(1, int((took+500*time.Millisecond)/time.Second))
	return "thought for " + strconv.Itoa(secs) + "s"
}
