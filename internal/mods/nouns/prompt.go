package nouns

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// promptSubmitInput builds prompt.submit's e for a plugin's
// $.prompt.submit({ text, context?, asUser? }).
func promptSubmitInput(c *host.Call) (host.Value, error) {
	a := arg(c, 0)
	text := ""
	switch v := a.(type) {
	case string:
		text = v
	case *jsrt.Object:
		text = jsrt.StringField(v, "text")
	}
	if text == "" {
		return nil, fmt.Errorf("takes { text, context?, asUser? }")
	}
	asUser := field(a, "asUser") == true
	e := events.PromptSubmit(events.Submit{Text: text, IsMeta: !asUser, Wait: field(a, "wait") == true,
		Origin: events.Origin{Kind: "plugin", Name: c.Mod.Name, AsUser: asUser}})
	if ctx, ok := field(a, "context").([]any); ok {
		e.Set("context", ctx)
	}
	return e, nil
}

func init() {
	host.RegisterNoun(host.NounFunc{N: "prompt", M: []host.Method{
		{Name: "submit", Event: "prompt.submit", Input: promptSubmitInput, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			text, ctx := events.Entered(c.Input)
			asUser := field(field(c.Input, "origin"), "asUser") == true
			if err := b.ModsSubmit(c.Ctx, c.Session.ID, c.Mod.Name, text, asUser, ctx); err != nil {
				return nil, err
			}
			return events.PromptSubmitCore(c.Input), nil
		}},
		{Name: "compose", Event: "prompt.compose", Input: func(c *host.Call) (host.Value, error) {
			a := arg(c, 0)
			model := jsrt.StringField(a, "model")
			e := events.PromptCompose(events.Compose{Model: model, PromptModel: model})
			if o, ok := a.(*jsrt.Object); ok {
				for _, k := range []string{"surfaces", "tools", "outputStyle", "traits"} {
					if v, has := o.Get(k); has {
						e.Set(k, v)
					}
				}
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			_, sys := b.ModsSystem(c.Ctx, c.Session.ID)
			if sys == "" {
				return events.ComposeResult(nil), nil
			}
			_, secs := events.SplitSections(sys)
			return events.ComposeResult(secs), nil
		}},
	}})
}
