package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

// Prompt caching (docs/cc-parity/prompt-caching.md): the conversation's
// requests, and the requests that fork it, cache as Claude Code 2.1.337
// does; one-prompt helpers (session titles, the goal evaluator, web page
// reading) place no breakpoint, as Claude Code's helpers do not.

// PromptCache is the prompt cache use of a session's conversation
// requests for model: the session's environment (process environment
// overlaid with its settings files' env) and its promptCacheTtl /
// subagentPromptCacheTtl settings, read as Claude Code reads them. A
// subagent uses the subagent lifetime and its definition's
// experimental.cacheTtl.
func (s *Services) PromptCache(ctx context.Context, sess *session.Session, model string) providers.PromptCache {
	if sess == nil {
		return providers.PromptCache{}
	}
	return s.promptCacheFor(ctx, sess, model, session.Kind(sess.Kind) != session.KindSubagent)
}

// promptCacheFor is PromptCache with the lifetime of the main
// conversation (main) or of subagents.
func (s *Services) promptCacheFor(ctx context.Context, sess *session.Session, model string, main bool) providers.PromptCache {
	if sess == nil || sess.ID == "" {
		return providers.PromptCache{}
	}
	lookup := netx.Lookup(netx.Aliased(nil))
	if e := s.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
		lookup = e.Lookup()
	}
	env := providers.CacheEnv{Lookup: lookup}
	if m := s.settingsMod(); m != nil {
		snap := m.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
		env.SettingTTL, _ = snap.String(settings.KeyPromptCacheTTL)
		env.SubagentSettingTTL, _ = snap.String(settings.KeySubagentPromptCacheTTL)
	}
	pc := env.Resolve(providers.CacheQuery{
		Model: model, MainModel: s.mainModel(ctx, sess, model), Main: main,
		AgentTTL: sess.Config[ConfigAgentCacheTTL],
	})
	if pc.On {
		pc.Key = s.rootSession(ctx, sess).ID
	}
	return pc
}

// rootSession is the session of the main conversation sess belongs to:
// sess itself for a primary session, else its root session (sess when a
// parent cannot be read). Its id is the conversation's prompt cache key
// (PromptCache.Key): a subagent shares it, so sibling subagents of one
// definition, whose requests open with the same prefix, are routed to
// the same cache.
func (s *Services) rootSession(ctx context.Context, sess *session.Session) *session.Session {
	cur := sess
	for i := 0; i < 16 && session.Kind(cur.Kind) == session.KindSubagent && cur.ParentSessionID != ""; i++ {
		parent, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), cur.ParentSessionID)
		if err != nil || parent == nil {
			break
		}
		cur = parent
	}
	return cur
}

// mainModel is the model of the main conversation a session belongs to:
// the session's own for a primary session, else its root session's.
func (s *Services) mainModel(ctx context.Context, sess *session.Session, model string) string {
	cur := sess
	for i := 0; i < 16 && cur != nil && session.Kind(cur.Kind) == session.KindSubagent && cur.ParentSessionID != ""; i++ {
		parent, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), cur.ParentSessionID)
		if err != nil {
			return model
		}
		cur = parent
	}
	if cur == nil || cur == sess {
		return model
	}
	if ms, err := s.modelSettingsNoCache(cur); err == nil {
		return ms.Model
	}
	return model
}
