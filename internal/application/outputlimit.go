package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// EnvMaxOutputTokens is Claude Code's variable of the output limit; its
// sxh name is SXH_MAX_OUTPUT_TOKENS (envx), which wins when both are set.
const EnvMaxOutputTokens = "CLAUDE_CODE_MAX_OUTPUT_TOKENS"

// catalogProvider is the part of the usage module that holds the model
// catalog (looked up by name so the areas stay independent).
type catalogProvider interface{ Catalog() *providers.Catalog }

// outputLimit resolves the max_tokens of a session's model calls
// (Claude Code 2.1.337's getMaxOutputTokens, providers.ModelOutputLimit):
// the model's default output limit (Claude Code's table for Claude
// models, else the limit the model catalog states, else 32000), or
// CLAUDE_CODE_MAX_OUTPUT_TOKENS / SXH_MAX_OUTPUT_TOKENS (the session's
// settings env, then the daemon's) capped at the model's upper limit.
// assumed reports a model whose limit nothing states.
func (s *Services) outputLimit(sess *session.Session, provider, model string) (maxTokens int, assumed bool) {
	ctx := context.Background()
	served := 0
	if cp, ok := s.Module("usage").(catalogProvider); ok {
		if cat := cp.Catalog(); cat != nil {
			if info, known, _ := cat.Resolve(ctx, provider, model); known {
				served = info.MaxOutput
			}
		}
	}
	lookup := netx.Aliased(nil)
	if e := s.SessionNetEnv(ctx, sess); e != nil && e.Key() != "" && e.Lookup() != nil {
		lookup = netx.Aliased(e.Lookup())
	}
	env, _ := lookup(EnvMaxOutputTokens)
	lim := providers.ModelOutputLimit(model, served)
	// Claude Code's axi: an assumed limit no variable replaces.
	return lim.MaxTokens(env), lim.Assumed && lim.MaxTokens(env) == lim.Default
}

// modelDisplay is the catalog's display name of a model it knows ("" for
// any other), for the 404 row of a failed turn (Claude Code's Jne).
func (s *Services) modelDisplay(provider, model string) string {
	cp, ok := s.Module("usage").(catalogProvider)
	if !ok {
		return ""
	}
	cat := cp.Catalog()
	if cat == nil {
		return ""
	}
	info, known, _ := cat.Resolve(context.Background(), provider, model)
	if !known || info.Display == info.ID {
		return ""
	}
	return info.Display
}
