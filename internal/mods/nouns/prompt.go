package nouns

import (
	"fmt"
	"sync"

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
	host.RegisterNoun(host.NounFunc{N: "prompt", M: append(promptBoxMethods[:len(promptBoxMethods):len(promptBoxMethods)], []host.Method{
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
		// $.prompt.media: the engine's own read of a submission's media.
		{Name: "media", Call: promptMedia},
		// $.prompt.suggest: the event prompt.suggest, then the client's box.
		{Name: "suggest", Input: promptSuggestInput, Call: promptSuggest},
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
	}...)})
}

// emptyBox is the box where the session draws none.
func emptyBox() *jsrt.Object { return jsrt.NewObject("text", "", "cursor", float64(0)) }

// promptObject reads a { … } argument.
func promptObject(c *host.Call, usage string) (*jsrt.Object, error) {
	o, ok := arg(c, 0).(*jsrt.Object)
	if !ok {
		return nil, fmt.Errorf("takes %s", usage)
	}
	return o, nil
}

// promptBoxMethods are $.prompt.read, fill and paint (the client draws
// the box: mods.client_call).
var promptBoxMethods = []host.Method{
	// $.prompt.read: the box as it stands; never rejects.
	{Name: "read", Event: "prompt.read", Input: noArgs, Call: func(c *host.Call) (host.Value, error) {
		boxShown.Store(boxKey(c), true)
		v, err := clientAnswer(c, "prompt.read", emptyBox())
		if err != nil {
			return emptyBox(), nil
		}
		return v, nil
	}},
	// $.prompt.fill: the event prompt.fill, then the client writes.
	{Name: "fill", Event: "prompt.fill", Input: func(c *host.Call) (host.Value, error) {
		o, err := promptObject(c, "{ text, mode?, decorations?, cursor? }")
		if err != nil {
			return nil, err
		}
		if _, ok := field(o, "text").(string); !ok {
			return nil, fmt.Errorf("takes { text, mode?, decorations?, cursor? }")
		}
		mode := jsrt.StringField(o, "mode")
		switch mode {
		case "":
			mode = "replace"
		case "replace", "append", "insert":
		default:
			return nil, fmt.Errorf("mode is one of replace, append, insert")
		}
		if cur, has := o.Get("cursor"); has && !isUndef(cur) {
			if f, ok := cur.(float64); !ok || f != float64(int64(f)) {
				return nil, fmt.Errorf("cursor is not an integer")
			}
		}
		e := jsrt.NewObject("text", jsrt.StringField(o, "text"), "mode", mode)
		for _, k := range []string{"decorations", "cursor"} {
			if v, has := o.Get(k); has && !isUndef(v) {
				e.Set(k, v)
			}
		}
		return e, nil
	}, Call: func(c *host.Call) (host.Value, error) {
		none := jsrt.NewObject("isFilled", false, "refusal", "no_composer", "text", "", "cursor", float64(0))
		v, err := clientAnswer(c, "prompt.fill", none)
		if o, ok := v.(*jsrt.Object); ok && err == nil && !shownBox(c) {
			o = o.Clone()
			o.Set("text", "") // the box is shown only to a plugin that reads it
			v = o
		}
		return v, err
	}},
	// $.prompt.paint: this plugin's decorations over the draft.
	{Name: "paint", Event: "prompt.paint", Input: func(c *host.Call) (host.Value, error) {
		o, err := promptObject(c, "{ text?, decorations }")
		if err != nil {
			return nil, err
		}
		decs, ok := field(o, "decorations").([]any)
		if !ok {
			return nil, fmt.Errorf("takes { text?, decorations }")
		}
		e := jsrt.NewObject("decorations", decs)
		if t, has := o.Get("text"); has && !isUndef(t) {
			s, isStr := t.(string)
			if !isStr {
				return nil, fmt.Errorf("text is not a string")
			}
			e.Set("text", s)
		} else if len(decs) > 0 {
			return nil, fmt.Errorf("text may be left out only with an empty decorations list")
		}
		return e, nil
	}, Call: func(c *host.Call) (host.Value, error) {
		none := jsrt.NewObject("isPainted", false, "text", "", "cursor", float64(0))
		if !shownBox(c) {
			// A plugin that never read the box paints over "": its
			// first paint misses the draft, and it is shown from then.
			boxShown.Store(boxKey(c), true)
			return none, nil
		}
		return clientAnswer(c, "prompt.paint", none)
	}},
}

// boxShown holds the plugins of a session the prompt box is shown to:
// Claude Code 2.1.341 shows the draft only to a plugin that called
// $.prompt.read; to any other, fill and paint answer text "" and a
// first paint is not painted (live).
var boxShown sync.Map // boxKey -> true

func boxKey(c *host.Call) string { return c.Session.ID + "\x00" + c.Mod.Name }

func shownBox(c *host.Call) bool { _, ok := boxShown.Load(boxKey(c)); return ok }
