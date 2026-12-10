package nouns

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterNoun(host.NounFunc{N: "mcp", M: []host.Method{
		{Name: "call", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			server, sok := arg(c, 0).(string)
			tool, tok := arg(c, 1).(string)
			if !sok || !tok || server == "" || tool == "" {
				return nil, fmt.Errorf("takes (server, tool, args?)")
			}
			args := arg(c, 2)
			if isUndef(args) {
				args = jsrt.NewObject()
			}
			return jsrt.NewObject("server", server, "tool", tool, "args", args), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			r, err := b.ModsMCPCall(c.Ctx, c.Session.ID, jsrt.StringField(c.Input, "server"), jsrt.StringField(c.Input, "tool"), jsrt.Plain(field(c.Input, "args")))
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

// fromGo turns plain Go data (decoded JSON) into the host's values.
func fromGo(v any) (host.Value, error) {
	b, err := jsrt.ToJSON(v)
	if err != nil {
		return nil, err
	}
	return jsrt.FromJSON(b)
}
