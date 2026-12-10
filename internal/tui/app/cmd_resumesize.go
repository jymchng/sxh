package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The size notice of a resumed session (SESS-17): Claude Code 2.1.337's
// g2i, shown before the first turn of a long conversation whose prompt
// cache went cold:
//
//	Resume this conversation?                                  (warning)
//	This conversation has been inactive for 2h 5m and is 152.3k tokens
//	long. Resuming it will cost about $0.57.
//
//	❯ 1. Resume
//	  2. Start a new conversation
//
// Claude Code asks when the cache expired (WLs: the last response is
// older than the cache lifetime) and re-reading the conversation takes
// at least 5% of the subscription's 5-hour limit, and says "Resuming it
// will use about N% of your 5-hour usage limit.". sxh has no
// subscription (SESS-14 is n.a.): it asks from 100,000 tokens (Claude
// Code's CLAUDE_CODE_RESUME_TOKEN_THRESHOLD default, which the variable
// changes) and gives the cost of re-reading from the model's price
// (SESS-27), or no second sentence when the model has no price. Esc
// resumes, as Claude Code's escapeAction for the resume trigger.

const (
	resumeSizeID = "resume-size"
	// resumeTokenThreshold is CLAUDE_CODE_RESUME_TOKEN_THRESHOLD's default.
	resumeTokenThreshold = 100_000
	// resumeCacheTTL is the prompt-cache lifetime assumed when sxh-daemon
	// has not reported one (Claude Code's 5 minutes; 1h when it writes
	// one-hour entries).
	resumeCacheTTL = 5 * time.Minute
)

// resumeSizeState is the session whose size is checked once its context
// report arrives ("" = none).
type resumeSizeState struct{ pending string }

// resumeSizePending marks the viewed session as just resumed.
func (m *Model) resumeSizePending() {
	feature[resumeSizeState](m, "resume_size").pending = m.sid()
}

// resumeInactiveSince is the time of the conversation's last user or
// assistant message (zero when it has none).
func resumeInactiveSince(s *state.Session) time.Time {
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if t := items[i].Type; t == state.ItemAssistant || t == state.ItemUser {
			return items[i].CreatedAt
		}
	}
	return time.Time{}
}

// resumeEnvInt reads a positive integer variable (0 when unset or bad).
func resumeEnvInt(name string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(envx.Get(name)), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// resumeSizeCheck runs when the context report of a just-resumed session
// arrives: it asks when the conversation is long and its cache is cold.
func (m *Model) resumeSizeCheck(p statusline.ContextPressure) tea.Cmd {
	st := feature[resumeSizeState](m, "resume_size")
	if st.pending == "" || st.pending != m.sid() {
		return nil
	}
	st.pending = ""
	if m.dlg.Get(resumeSizeID) != nil || m.s.ActiveTurn() != nil {
		return nil
	}
	threshold := int64(resumeTokenThreshold)
	if _, set := envx.Lookup("CLAUDE_CODE_RESUME_TOKEN_THRESHOLD"); set {
		threshold = resumeEnvInt("CLAUDE_CODE_RESUME_TOKEN_THRESHOLD")
	}
	since := resumeInactiveSince(m.s)
	if p.Tokens < threshold || since.IsZero() {
		return nil
	}
	now := m.clock.Now()
	ttl := resumeCacheTTL
	if pc := state.SessionPromptCache(m.s); pc != nil {
		if pc.WarmAt(now) {
			return nil
		}
		if pc.TTL == "1h" {
			ttl = time.Hour
		}
	}
	if min := resumeEnvInt("CLAUDE_CODE_RESUME_THRESHOLD_MINUTES"); min > 0 {
		ttl = max(ttl, time.Duration(min)*time.Minute)
	}
	idle := now.Sub(since)
	if idle < ttl {
		return nil
	}
	return m.resumeSizeDialog(idle, p.Tokens)
}

// resumeCost is the price of re-reading tokens with the session's model
// ("" when the model has no price): the cache-write price when it has
// one (the conversation is cached again), else the input price.
func (m *Model) resumeCost(tokens int64) string {
	prov, model := state.EffectiveModel(m.s)
	info, ok := state.FindModel(state.ModelCatalog(m.s), prov, model)
	if !ok || info.Pricing == nil {
		return ""
	}
	per := info.Pricing.CacheWritePerMTok
	if per <= 0 {
		per = info.Pricing.InputPerMTok
	}
	if per <= 0 {
		return ""
	}
	return kit.USD(int64(float64(tokens) * per))
}

// ccDuration is Claude Code's hS: rounded to the minute from one minute
// on, without trailing zero units ("45s", "5m", "2h 5m", "3d", "3d 2h",
// "3d 2h 5m").
func ccDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int64(max(d, 0)/time.Second))
	}
	mins := int64((d + 30*time.Second) / time.Minute)
	days, hours, mins := mins/(24*60), mins/60%24, mins%60
	switch {
	case days > 0 && hours == 0 && mins == 0:
		return fmt.Sprintf("%dd", days)
	case days > 0 && mins == 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
	case hours > 0 && mins == 0:
		return fmt.Sprintf("%dh", hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

func (m *Model) resumeSizeDialog(idle time.Duration, tokens int64) tea.Cmd {
	text := "This conversation has been inactive for " + ccDuration(idle) + " and is " + kit.Tokens(tokens) + " tokens long."
	if cost := m.resumeCost(tokens); cost != "" {
		text += " Resuming it will cost about " + theme.Spec{Bold: true}.Render(cost) + "."
	}
	closeCmd := dialogs.Close(resumeSizeID, "")
	return m.Push(&kit.Menu{
		PaneID: resumeSizeID, Heading: "Resume this conversation?", HeadingTok: theme.Warning, RuleTok: theme.Warning,
		Wrapped: func(env dialogs.Env, w int) []string {
			return append(dialogs.Indent(text, max(w-2, 10), 2), "")
		},
		Sel: dialogs.NewSelect([]dialogs.Option{
			{Label: "Resume", Value: "resume"},
			{Label: "Start a new conversation", Value: "new_conversation"},
		}),
		Hint: "enter to confirm · esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			if o.Value == "new_conversation" {
				return tea.Batch(closeCmd, m.newSession())
			}
			return closeCmd
		},
		Cancel: func() tea.Cmd { return closeCmd },
	})
}
