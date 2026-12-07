package dialogs

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The question pane's idle timer: Claude Code's askUserQuestionTimeout
// (2.1.337, hook Lq and the AskUserQuestion dialog; TOOL-80, TOOL-81).
// With QuestionOptions.AFKTimeout set, a pane nobody touches for that
// long continues by itself: it answers with what was selected so far and
// marks the answer afk_timeout_ms, and the model is told the user may be
// away. Any key starts the idle time again. During the last
// DefaultAFKCountdown the pane shows, right-aligned under its hint,
//
//	auto-continue in 12s · any key to stay
//
// The row is kept (blank) while the countdown is not showing, as in
// Claude Code, so the pane does not move when it starts. Without
// AFKTimeout (the default) a question waits until it is answered.

// DefaultAFKCountdown is how long before the idle timeout the countdown
// shows (Claude Code: 20 s, at most the timeout).
const DefaultAFKCountdown = 20 * time.Second

// AFKTimeouts are the values of askUserQuestionTimeout (Claude Code's
// enum); "never" and "" mean no timeout.
var AFKTimeouts = map[string]time.Duration{"60s": time.Minute, "5m": 5 * time.Minute, "10m": 10 * time.Minute}

// AFKTimeoutValues lists the setting's values in the order /config shows
// them (Claude Code's).
var AFKTimeoutValues = []string{"never", "60s", "5m", "10m"}

// afkOn reports whether the idle timer runs: a timeout is set and this
// client can answer right now.
func (p *QuestionPane) afkOn(env Env) bool { return p.o.AFKTimeout > 0 && !p.disabled(env) }

// afkCountdown is the countdown window (never longer than the timeout).
func (p *QuestionPane) afkCountdown() time.Duration {
	z := p.o.AFKCountdown
	if z <= 0 {
		z = DefaultAFKCountdown
	}
	return min(z, p.o.AFKTimeout)
}

func ceilSeconds(d time.Duration) int { return int((d + time.Second - 1) / time.Second) }

// afkRemaining is the whole seconds left and whether the countdown is
// showing (Claude Code: the full timeout until the window starts, then
// the seconds left, shown once they are within the window).
func (p *QuestionPane) afkRemaining(now time.Time) (secs int, show bool) {
	u, z := p.o.AFKTimeout, p.afkCountdown()
	idle := max(now.Sub(p.idleFrom), 0)
	secs = ceilSeconds(u)
	if idle >= u-z {
		secs = max(ceilSeconds(u-idle), 0)
	}
	return secs, time.Duration(secs)*time.Second <= z
}

// Activity records that the user did something at now (any key, a paste,
// the mouse): the idle time starts again.
func (p *QuestionPane) Activity(now time.Time) {
	if now.After(p.idleFrom) {
		p.idleFrom = now
	}
	p.afkFired = false
}

// IdleDeadline is when the pane next changes by itself: the countdown
// starts, loses a second, or runs out (zero when the timer is off).
func (p *QuestionPane) IdleDeadline(env Env) time.Time {
	if !p.afkOn(env) || p.afkFired {
		return time.Time{}
	}
	u, z := p.o.AFKTimeout, p.afkCountdown()
	left := u - max(env.Now.Sub(p.idleFrom), 0)
	switch {
	case left > z:
		return p.idleFrom.Add(u - z)
	case left <= 0:
		return env.Now
	}
	// The moment the seconds shown go down by one.
	return p.idleFrom.Add(u - time.Duration(ceilSeconds(left)-1)*time.Second)
}

// IdleTick runs the timer at env.Now. focused is true when the terminal
// is known to have the focus: as in Claude Code, the idle time does not
// run then (a terminal that never reports focus counts from the last
// key). When the idle time has run out the pane answers with what was
// selected so far (QuestionAnswerIntent with AFKTimeoutMs).
func (p *QuestionPane) IdleTick(env Env, focused bool) tea.Cmd {
	if p.o.AFKTimeout <= 0 {
		return nil
	}
	if !p.afkOn(env) || focused {
		// Not counting: the idle time starts when it counts again.
		if !p.sent {
			p.idleFrom = env.Now
		}
		return nil
	}
	if p.afkFired || env.Now.Sub(p.idleFrom) < p.o.AFKTimeout {
		return nil
	}
	p.afkFired = true
	ans := map[string]any{}
	var notes map[string]any
	for i, q := range p.qs {
		if p.done[i] {
			if v := p.answer(i); v != nil {
				ans[q.Question] = v
			}
		}
		if a := p.annotation(i); a != nil {
			if notes == nil {
				notes = map[string]any{}
			}
			notes[q.Question] = a
		}
	}
	p.sent, p.noting = true, false
	return intent(QuestionAnswerIntent{InteractionID: p.iid, Answers: ans, Annotations: notes, AFKTimeoutMs: p.o.AFKTimeout.Milliseconds()})
}

// afkRow is the countdown row under the hint: blank until the countdown
// shows. ok is false when the pane has no timer (no row).
func (p *QuestionPane) afkRow(env Env, w int) (row string, ok bool) {
	if p.o.AFKTimeout <= 0 || !p.o.CanAnswer {
		return "", false
	}
	if !p.afkOn(env) || p.afkFired {
		return "", true
	}
	secs, show := p.afkRemaining(env.Now)
	if !show {
		return "", true
	}
	text := term.Truncate("auto-continue in "+strconv.Itoa(secs)+"s "+env.Glyphs.Sep+" any key to stay", w)
	return strings.Repeat(" ", max(w-term.Width(text), 0)) + env.Theme.Render(theme.Subtle, text), true
}

// AFKNotice is the transcript line of a question that continued by
// itself (Claude Code: `No response after 15s · continued with the
// answers selected so far`, or `… continued without an answer`).
func AFKNotice(ms int64, answered bool, g *term.GlyphSet) string {
	how := "continued without an answer"
	if answered {
		how = "continued with the answers selected so far"
	}
	return "No response after " + AFKDuration(ms) + " " + g.Sep + " " + how
}

// AFKDuration words an idle timeout as Claude Code does: 15s, 1m, 5m,
// 1m 30s.
func AFKDuration(ms int64) string {
	s := (ms + 500) / 1000
	switch {
	case s < 60:
		return strconv.FormatInt(s, 10) + "s"
	case s%60 == 0:
		return strconv.FormatInt(s/60, 10) + "m"
	}
	return strconv.FormatInt(s/60, 10) + "m " + strconv.FormatInt(s%60, 10) + "s"
}

// QuestionAFKTimeoutMs is the afk_timeout_ms of a question's answer (0:
// a human answered).
func QuestionAFKTimeoutMs(in *state.Interaction) int64 {
	if in == nil || in.State != state.InteractionAnswered {
		return 0
	}
	return in.AFKTimeoutMs()
}
