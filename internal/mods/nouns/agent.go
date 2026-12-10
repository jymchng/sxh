package nouns

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterNoun(host.NounFunc{N: "agent", M: []host.Method{
		{Name: "list", Event: host.EventSame, Input: noArgs, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			list, err := b.ModsAgents(c.Ctx, c.Session.ID)
			if err != nil {
				return nil, err
			}
			out := make([]any, 0, len(list))
			for _, a := range list {
				o := jsrt.NewObject("id", a.ID, "description", a.Description, "type", a.Type, "status", a.Status)
				if a.ParentID != "" {
					o.Set("parentId", a.ParentID)
				}
				if a.Name != "" {
					o.Set("name", a.Name)
				}
				out = append(out, o)
			}
			return out, nil
		}},
		{Name: "limits", Event: host.EventSame, Input: noArgs, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			n, d, bg := b.ModsAgentLimits(c.Ctx, c.Session.ID)
			return jsrt.NewObject("concurrent", float64(n), "depth", float64(d), "isBackgroundEnabled", bg), nil
		}},
		{Name: "spawn", Event: "agent.spawn", Input: func(c *host.Call) (host.Value, error) {
			a := arg(c, 0)
			prompt := jsrt.StringField(a, "prompt")
			if prompt == "" {
				return nil, fmt.Errorf("takes { prompt, description?, subagentType?, model?, background? }")
			}
			typ := jsrt.StringField(a, "subagentType")
			if typ == "" {
				typ = "general-purpose"
			}
			return events.AgentSpawn(events.Spawn{ToolUseID: fmt.Sprintf("toolu_mod_spawn_%d", askSeq()), Prompt: prompt,
				Description: jsrt.StringField(a, "description"), SubagentType: typ, Model: jsrt.StringField(a, "model"),
				Provider: jsrt.NewObject("plugin", c.Mod.Name, "tier", c.Mod.Tier.String()), ParentAgentID: c.Dispatch.AgentID,
				Background: field(a, "background") == true, Name: jsrt.StringField(a, "name")}), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			e := c.Input
			s := events.Spawn{Prompt: jsrt.StringField(e, "prompt"), Description: jsrt.StringField(e, "description"),
				SubagentType: jsrt.StringField(e, "subagentType"), Model: jsrt.StringField(e, "model"),
				Background: field(e, "background") == true, Name: jsrt.StringField(e, "name")}
			id, report, err := b.ModsSpawn(c.Ctx, c.Session.ID, s)
			if err != nil {
				return nil, err
			}
			r := jsrt.NewObject("model", s.Model, "agentId", id)
			if report != "" {
				r.Set("text", report)
			}
			return r, nil
		}},
	}})
}
