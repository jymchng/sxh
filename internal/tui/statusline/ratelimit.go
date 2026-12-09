package statusline

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The provider rate-limit warning (SESS-26): Claude Code 2.1.337's Ei
// "You've used N% of your <limit> · resets <time>" (or "Approaching
// <limit>"), shown while a window of the session's provider is past a
// warning threshold (75% or 95%) and has not reset.

func init() {
	RegisterWarning(Warning{Name: "rate_limit", Priority: 40, Render: func(c Ctx) string {
		if c.S == nil {
			return ""
		}
		text := RateLimitWarning(state.SessionRateLimits(c.S, c.Now), c.Now)
		if text == "" {
			return ""
		}
		return c.Theme.Render(theme.Warning, text)
	}})
}

// RateLimitWarning is the text for the fullest warning window ("" when
// none warns).
func RateLimitWarning(ls []state.RateLimit, now time.Time) string {
	var w *state.RateLimit
	for i := range ls {
		l := &ls[i]
		if !l.Warning {
			continue
		}
		if w == nil || l.UsedPercentage > w.UsedPercentage {
			w = l
		}
	}
	if w == nil {
		return ""
	}
	label := w.Label
	if label == "" {
		label = strings.ReplaceAll(w.Name, "_", " ") + " limit"
	}
	pct := int(math.Floor(min(w.UsedPercentage, 100)))
	parts := []string{fmt.Sprintf("You've used %d%% of your %s", pct, label)}
	if pct <= 0 {
		parts[0] = "Approaching " + label
	}
	if w.ResetsAt != nil {
		parts = append(parts, "resets "+ResetTime(time.Unix(*w.ResetsAt, 0), now, true))
	}
	return strings.Join(parts, " · ")
}

// ResetTime is Claude Code's tj: "3pm" or "3:30pm" within a day, else
// "Dec 10, 3pm" (with the year when it differs), followed by the time
// zone in parentheses when withZone is set.
func ResetTime(at, now time.Time, withZone bool) string {
	at = at.In(now.Location())
	var out string
	clock := func(t time.Time) string {
		if t.Minute() == 0 {
			return strings.ToLower(t.Format("3PM"))
		}
		return strings.ToLower(t.Format("3:04PM"))
	}
	if at.Sub(now) > 24*time.Hour {
		out = at.Format("Jan 2")
		if at.Year() != now.Year() {
			out += ", " + at.Format("2006")
		}
		out += ", " + clock(at)
	} else {
		out = clock(at)
	}
	if withZone {
		zone := now.Location().String()
		if zone == "Local" || zone == "" {
			zone, _ = at.Zone()
		}
		out += " (" + zone + ")"
	}
	return out
}
