package extmodule

import (
	"context"
	"math"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/hooks"
)

// applySessionHookFields applies what SessionStart and UserPromptSubmit
// hooks may ask of the session (Claude Code 2.1.337): sessionTitle
// renames it (the last non-empty title wins), reloadSkills rereads the
// skills, and a SessionStart hook's initialUserMessage (print mode only)
// is returned to be given to the model before the prompt.
func (m *Module) applySessionHookFields(ctx context.Context, t application.TurnStart, res hooks.Result) []string {
	title, reload := "", false
	var initial []string
	for _, o := range res.Outcomes {
		if o.SessionTitle != "" {
			title = o.SessionTitle
		}
		reload = reload || o.ReloadSkills
		if o.InitialUserMessage != "" {
			initial = append(initial, o.InitialUserMessage)
		}
	}
	if title != "" {
		// Off the session actor, which runs the turn start.
		go func(ctx context.Context) {
			if _, err := m.app.SessionUpdate(ctx, t.SessionID, title, map[string]string{session.MetaNameSource: session.NameSourceUser}); err != nil {
				m.app.Logger().Debug("extensions: hook sessionTitle not applied", "session", t.SessionID, "err", err)
			}
		}(context.WithoutCancel(ctx))
	}
	if reload {
		m.invalidate(t.WorkspacePath)
	}
	if len(initial) > 0 {
		if headless, _, _ := m.headlessOf(ctx, t.SessionID); !headless {
			return nil // interactive sessions ignore it, as Claude Code's
		}
	}
	return initial
}

// cacheTTL is the prompt cache's lifetime Claude Code assumes when it
// tells a SessionStart hook on resume whether the cache likely expired
// (an hour when the session writes to the one-hour cache).
const cacheTTL = 5 * time.Minute

// sessionStartPayload is SessionStart's input. On resume it carries, as
// Claude Code 2.1.337's does (EXT-24), the seconds since the last
// response, the context it holds in tokens, whether the prompt cache
// likely expired and the estimated cost of writing it again.
func (m *Module) sessionStartPayload(ctx context.Context, t application.TurnStart, source string) hooks.Payload {
	p := hooks.Payload{SessionID: t.SessionID, TurnID: t.TurnID, Source: source}
	if source != "resume" {
		return p
	}
	last, ok := m.app.LastResponseUsage(ctx, t.SessionID)
	if !ok {
		return p
	}
	secs := int64(time.Since(last.At).Seconds())
	tokens := last.InputTokens + last.CacheReadTokens + last.CacheCreationTokens + last.OutputTokens
	ttl := cacheTTL
	if last.OneHourCache {
		ttl = time.Hour
	}
	expired := time.Duration(secs)*time.Second >= ttl
	p.SecondsSinceLastResponse, p.ContextTokens, p.PromptCacheLikelyExpired = &secs, &tokens, &expired
	if last.CacheWriteUSDPerMTok > 0 {
		usd := math.Round(float64(tokens)*last.CacheWriteUSDPerMTok/1e6*1e4) / 1e4
		p.EstimatedCacheWriteUSD = &usd
	}
	return p
}
