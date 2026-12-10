package application

// agent.offer (docs/mods/api-surface.md; d.ts AgentOfferInput): fires
// when the engine offers an agent type to the model, in the agent
// listing and again at dispatch; next(e) resolves {isOffered: true}. A
// type a hook does not offer is left out of the listing, and a call that
// names it is answered as for an unknown type.

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/jsrt"
	modev "github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// offerSource is a definition's source as Claude Code names it.
func offerSource(d agents.Definition) string {
	switch d.Source {
	case agents.SourceBuiltin, "":
		return "built-in"
	case agents.SourceUser:
		return "userSettings"
	case agents.SourceProject:
		return "projectSettings"
	case agents.SourceManaged:
		return "policySettings"
	case agents.SourceFlag:
		return "flagSettings"
	}
	return d.Source
}

// offerProvider is who provides a type: the engine for a built-in, the
// plugin of a namespaced plugin agent ("plugin:agent").
func offerProvider(d agents.Definition) *jsrt.Object {
	if d.Source == agents.SourceBuiltin || d.Source == "" {
		return modev.Provider("", "")
	}
	if plugin, _, ok := strings.Cut(d.Name, ":"); ok {
		return modev.Provider(plugin, "")
	}
	return modev.Provider("", "")
}

// modsOffered reports whether the mods offer an agent type to the
// session's model (true when no mod hooks agent.offer).
func (s *Services) modsOffered(ctx context.Context, sessionID string, d agents.Definition) bool {
	r, agentID := s.modsHooked(ctx, sessionID, "agent.offer")
	if r == nil {
		return true
	}
	res, err := r.h.Dispatch(ctx, host.Event{Name: "agent.offer", AgentID: agentID,
		Input: modev.AgentOffer(d.Name, d.Description, offerSource(d), offerProvider(d), ""),
		Core: func(context.Context, host.Value) (host.Value, error) {
			return jsrt.NewObject("isOffered", true), nil
		}})
	if err != nil {
		return true
	}
	return modev.Offered(res)
}

// modsOfferFilter keeps the agent types the mods offer.
func (s *Services) modsOfferFilter(ctx context.Context, sessionID string, defs []agents.Definition) []agents.Definition {
	if r, _ := s.modsHooked(ctx, sessionID, "agent.offer"); r == nil {
		return defs
	}
	out := make([]agents.Definition, 0, len(defs))
	for _, d := range defs {
		if s.modsOffered(ctx, sessionID, d) {
			out = append(out, d)
		}
	}
	return out
}
