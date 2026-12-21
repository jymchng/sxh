package nouns

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterNoun(host.NounFunc{N: "mcp", M: []host.Method{
		{Name: "call", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			// Claude Code 2.1.353 (live, captures mods-mcp-call): a
			// server or a tool that is no string, or args that are no
			// object, is refused by the host's check, worded in full;
			// an empty name goes on to "no connected MCP tool".
			server, sok := arg(c, 0).(string)
			tool, tok := arg(c, 1).(string)
			args := arg(c, 2)
			if isUndef(args) {
				args = jsrt.NewObject()
			}
			if _, aok := args.(*jsrt.Object); !sok || !tok || !aok {
				return nil, &host.Failed{Text: c.Mod.Name + ": mcp.call: takes { server, tool, args? } (host check)"}
			}
			e := jsrt.NewObject("server", server, "tool", tool, "args", args)
			// { asApp: true } (Claude Code 2.1.353) also reaches a tool
			// its server keeps from the model for an app. Only the
			// boolean true does: any other value ("yes", 1, null) is
			// read as left out, with no refusal (live).
			if o := arg(c, 3); !isUndef(o) {
				if on, ok := field(o, "asApp").(bool); ok && on {
					e.Set("asApp", true)
				}
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			asApp, _ := field(c.Input, "asApp").(bool)
			r, err := b.ModsMCPCall(c.Ctx, c.Session.ID, jsrt.StringField(c.Input, "server"), jsrt.StringField(c.Input, "tool"), jsrt.Plain(field(c.Input, "args")),
				events.MCPCallOptions{AsApp: asApp, Hooked: mcpResultHooked(c)})
			if err != nil {
				return nil, err
			}
			return fromGo(r)
		}},
		{Name: "connect", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			server, ok := arg(c, 0).(string)
			if !ok || server == "" {
				return nil, fmt.Errorf("takes a server name")
			}
			return jsrt.NewObject("server", server), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			r, err := b.ModsMCPConnect(c.Ctx, c.Session.ID, jsrt.StringField(c.Input, "server"))
			if err != nil {
				return nil, err
			}
			return fromGo(r)
		}},
	}})
}

// mcpResultHooked reports whether a loaded hook may redact an MCP
// result (Claude Code 2.1.353's McpToolResult).
func mcpResultHooked(c *host.Call) bool {
	h := c.Host()
	if h == nil {
		return true // while mods load
	}
	for _, ev := range []string{"mcp.call", "session.append", "tool.call", "tool.run"} {
		if h.Hooked(ev) {
			return true
		}
	}
	return false
}

// fromGo turns plain Go data (decoded JSON) into the host's values.
func fromGo(v any) (host.Value, error) {
	b, err := jsrt.ToJSON(v)
	if err != nil {
		return nil, err
	}
	return jsrt.FromJSON(b)
}
