package application

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// firstPartyHaiku is the model Claude Code 2.1.337's "haiku" alias names
// on the Anthropic API (its model catalog's aliases.haiku.default).
const firstPartyHaiku = "claude-haiku-5-5"

// smallFastModel is the model of Claude Code's helper calls (QP: session
// titles, plan names, WebFetch's reading, agent progress summaries) on
// the provider provName, whose session model is model:
//
//   - an anthropic provider: ANTHROPIC_SMALL_FAST_MODEL, else
//     ANTHROPIC_DEFAULT_HAIKU_MODEL (SXH_ names too), else Claude Code's
//     Haiku, on the Anthropic API and behind an ANTHROPIC_BASE_URL alike
//     (Claude Code 2.1.339 sends its title request to a base URL with
//     claude-haiku-5-5);
//   - another kind of provider: the session's model.
func (s *Services) smallFastModel(ctx context.Context, prov providers.Provider, provName, model string) string {
	if providerKind(prov) != "anthropic" {
		return model
	}
	lookup := netx.LookupFor(ctx)
	for _, k := range []string{"SXH_ANTHROPIC_SMALL_FAST_MODEL", "SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL"} {
		if v, ok := lookup(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return firstPartyHaiku
}
