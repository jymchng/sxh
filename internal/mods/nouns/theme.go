package nouns

import (
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/render"
)

// $.theme: the session's one theme. The terminal draws none: set answers
// { isDrawn: false, reason } with Claude Code's reason, and the theme
// stands for a surface that could draw it.
func init() {
	host.RegisterNoun(host.NounFunc{N: "theme", M: []host.Method{
		{Name: "set", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			a := c.Arg(0)
			if _, ok := a.(*jsrt.Object); !ok {
				return nil, &host.Refusal{Reason: "theme.set takes { backdrop?, overrideColorScheme?, colors?, sound?, style? }"}
			}
			return a, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			s := session(c)
			if s == nil {
				return jsrt.NewObject("isDrawn", false, "reason", render.ThemeNotDrawn), nil
			}
			return s.SetTheme(c.Mod.Name, c.Input)
		}},
		{Name: "clear", Event: host.EventSame, Input: func(*host.Call) (host.Value, error) { return jsrt.NewObject(), nil },
			Call: func(c *host.Call) (host.Value, error) {
				s := session(c)
				if s == nil {
					return jsrt.NewObject("isDrawn", false, "reason", render.ThemeNoneCleared), nil
				}
				return s.ClearTheme(), nil
			}},
	}})
}
