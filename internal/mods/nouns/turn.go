package nouns

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterNoun(host.NounFunc{N: "turn", M: []host.Method{
		{Name: "abort", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			id := jsrt.StringField(arg(c, 0), "turnId")
			if id == "" {
				return nil, fmt.Errorf("takes { turnId }: the id turn.start handed this plugin")
			}
			return jsrt.NewObject("turnId", id), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			if err := b.ModsAbort(c.Ctx, c.Session.ID, jsrt.StringField(c.Input, "turnId")); err != nil {
				return nil, err
			}
			return jsrt.Undefined{}, nil
		}},
	}})
}
