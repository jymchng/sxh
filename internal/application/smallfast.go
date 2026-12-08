package application

import (
	"context"
	"net/url"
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
//     Haiku on the Anthropic API itself (api.anthropic.com);
//   - otherwise, as Claude Code with a base URL of another service, the
//     session's model.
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
	if pc, ok := s.cfg.Providers.Registry[provName]; ok {
		base := strings.TrimSpace(pc.BaseURLFrom(lookup))
		if base == "" {
			return firstPartyHaiku
		}
		if u, err := url.Parse(base); err == nil && strings.EqualFold(u.Hostname(), "api.anthropic.com") {
			return firstPartyHaiku
		}
	}
	return model
}
