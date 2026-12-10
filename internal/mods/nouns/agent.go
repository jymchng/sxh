package nouns

import (
	"encoding/json"
	"fmt"
	"sync"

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
		// $.agent.call: the event agent.call, then the tool as that
		// agent's own call (its tools, rules, hooks and dialog; tool.judge
		// names this plugin as next.origin).
		{Name: "call", Event: "agent.call", Input: func(c *host.Call) (host.Value, error) {
			a := arg(c, 0)
			tool := jsrt.StringField(a, "tool")
			if tool == "" {
				return nil, fmt.Errorf("takes { tool, input?, agentId? }")
			}
			in, _ := jsrt.Field(a, "input")
			if in == nil || isUndef(in) {
				in = jsrt.NewObject()
			}
			e := jsrt.NewObject("tool", tool, "input", in, "tool_use_id", fmt.Sprintf("toolu_mod_call_%d", askSeq()))
			if id := jsrt.StringField(a, "agentId"); id != "" {
				e.Set("agentId", id)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			e := c.Input
			if jsrt.StringField(e, "tool") == "Workflow" {
				return jsrt.NewObject("deny", "Workflow cannot be called by a plugin"), nil
			}
			in, _ := jsrt.Field(e, "input")
			ctx := host.WithCaller(c.Ctx, host.Origin{Plugin: c.Mod.Name, Tier: c.Mod.Tier})
			res, err := b.ModsAgentCall(ctx, c.Session.ID, jsrt.StringField(e, "agentId"), jsrt.StringField(e, "tool"), jsrt.StringField(e, "tool_use_id"), in)
			if err != nil {
				return nil, err
			}
			return res.Value(), nil
		}},
		// $.agent.register: a plugin's agent type, <plugin>:<name>, from
		// the next turn on; dispose() takes it out again.
		{Name: "register", Event: "agent.register", Wrap: disposeAgentWrap, Input: func(c *host.Call) (host.Value, error) {
			a, ok := arg(c, 0).(*jsrt.Object)
			if tok := jsrt.StringField(a, "__sxhDispose"); ok && tok != "" {
				if f, had := agentDisposers.LoadAndDelete(tok); had {
					f.(func())()
				}
				return nil, fmt.Errorf("%s", disposedMark)
			}
			if !ok || jsrt.StringField(a, "name") == "" {
				return nil, fmt.Errorf("takes { name, description, prompt, ... }")
			}
			for _, k := range []string{"description", "prompt"} {
				if jsrt.StringField(a, k) == "" {
					return nil, fmt.Errorf("the spec has no %s", k)
				}
			}
			return a, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			spec := map[string]any{}
			raw, err := jsrt.ToJSON(c.Input)
			if err == nil {
				_ = json.Unmarshal(raw, &spec)
			}
			name, dispose, err := b.ModsAgentRegister(c.Ctx, c.Session.ID, c.Mod.Name, spec)
			if err != nil {
				return nil, err
			}
			tok := fmt.Sprintf("agent_%d", askSeq())
			agentDisposers.Store(tok, dispose)
			return jsrt.NewObject("agent", name, "__token", tok), nil
		}},
	}})
}

// agentDisposers are the dispose functions of registered agent types,
// by token.
var agentDisposers sync.Map

// disposeAgentWrap gives $.agent.register's answer its dispose().
const disposeAgentWrap = `(call) => function register(spec) {
  return call(spec).then((r) => {
    const token = r.__token;
    const out = Object.assign({}, r);
    delete out.__token;
    out.dispose = () => call({ __sxhDispose: token }).then(() => undefined, (err) => {
      if (String(err && err.message).endsWith('__sxh_disposed')) return undefined;
      throw err;
    });
    return Object.freeze(out);
  });
}`
