package nouns

import (
	"context"
	"errors"
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// $.config: the rows of /config, listing and changing them.
func init() {
	host.RegisterNoun(host.NounFunc{N: "config", M: []host.Method{
		{Name: "list", Event: host.EventSame, Input: noArgs, Call: configList},
		{Name: "set", Call: configSet},
	}})
}

// DescribeRows runs config.describe over rows (ConfigRow each): a hidden
// row is left out, a relabelled one carries the new label. raise is the
// dispatch to use (a mod's call, or the engine's own).
func DescribeRows(rows []host.Value, raise func(host.Event) (host.Value, error)) []any {
	out := []any{}
	for _, row := range rows {
		r, ok := row.(*jsrt.Object)
		if !ok {
			continue
		}
		e := jsrt.NewObject("key", jsrt.StringField(r, "key"), "label", jsrt.StringField(r, "label"))
		if d, ok := r.Get("description"); ok {
			e.Set("description", d)
		}
		e.Set("isHidden", false)
		prov, _ := r.Get("provider")
		if prov == nil {
			prov = host.EngineOrigin.Value()
		}
		e.Set("provider", prov)
		res, err := raise(host.Event{Name: "config.describe", Input: e, Core: func(_ context.Context, e host.Value) (host.Value, error) {
			o := jsrt.NewObject("label", jsrt.StringField(e, "label"))
			if d, ok := jsrt.Field(e, "description"); ok {
				o.Set("description", d)
			}
			hidden, _ := jsrt.Field(e, "isHidden")
			o.Set("isHidden", hidden == true)
			return o, nil
		}})
		r = r.Clone()
		if err == nil {
			if h, _ := jsrt.Field(res, "isHidden"); h == true {
				continue
			}
			if l := jsrt.StringField(res, "label"); l != "" {
				r.Set("label", l)
			}
			if d, ok := jsrt.Field(res, "description"); ok {
				r.Set("description", d)
			}
		}
		out = append(out, r)
	}
	return out
}

func configRows(c *host.Call) ([]host.Value, error) {
	eng := engineOf()
	if eng == nil {
		return nil, errNoEngine
	}
	return eng.ConfigRows(c.Ctx, sessionOf(c))
}

func configList(c *host.Call) (host.Value, error) {
	rows, err := configRows(c)
	if err != nil {
		return nil, err
	}
	return DescribeRows(rows, c.Raise), nil
}

// configSet is $.config.set: the engine event config.set with origin
// { kind: 'plugin', name }; it resolves { value } or { deny }.
func configSet(c *host.Call) (host.Value, error) {
	a := c.Arg(0)
	key := jsrt.StringField(a, "key")
	value, has := jsrt.Field(a, "value")
	if key == "" || !has {
		return nil, errors.New("takes { key, value }")
	}
	rows, err := configRows(c)
	if err != nil {
		return nil, err
	}
	var row host.Value
	for _, r := range rows {
		if jsrt.StringField(r, "key") == key {
			row = r
		}
	}
	if row == nil {
		return nil, fmt.Errorf("no /config row has the key %q", key)
	}
	return SetRow(c.Ctx, sessionOf(c), row, value, jsrt.NewObject("kind", "plugin", "name", c.Mod.Name), c.Raise)
}

// SetRow raises config.set for one row and writes what the hooks let
// through.
func SetRow(ctx context.Context, sessionID string, row, value host.Value, origin *jsrt.Object, raise func(host.Event) (host.Value, error)) (host.Value, error) {
	key := jsrt.StringField(row, "key")
	prev, _ := jsrt.Field(row, "value")
	prov, _ := jsrt.Field(row, "provider")
	if prov == nil {
		prov = host.EngineOrigin.Value()
	}
	e := jsrt.NewObject("key", key, "value", value, "previous", prev, "provider", prov, "origin", origin)
	return raise(host.Event{Name: "config.set", Input: e, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		v, _ := jsrt.Field(e, "value")
		if locked, _ := jsrt.Field(row, "isLocked"); locked == true {
			return jsrt.NewObject("deny", "a trusted source owns this row"), nil
		}
		if why := fits(row, v); why != "" {
			return jsrt.NewObject("deny", why), nil
		}
		eng := engineOf()
		if eng == nil {
			return nil, errNoEngine
		}
		if err := eng.SetConfig(ctx, sessionID, jsrt.StringField(origin, "name"), key, v); err != nil {
			var r *host.Refusal
			if errors.As(err, &r) {
				return jsrt.NewObject("deny", r.Reason), nil
			}
			return nil, err
		}
		return jsrt.NewObject("value", v), nil
	}})
}

// fits checks a value against a row's kind; "" when it fits.
func fits(row, v host.Value) string {
	switch jsrt.StringField(row, "kind") {
	case "boolean":
		if _, ok := v.(bool); !ok {
			return "the row takes true or false"
		}
	case "number":
		if _, ok := v.(float64); !ok {
			return "the row takes a number"
		}
	case "choice":
		s, ok := v.(string)
		opts, _ := jsrt.Field(row, "options")
		list, _ := opts.([]any)
		if !ok {
			return "the row takes one of its options"
		}
		for _, o := range list {
			if o == s {
				return ""
			}
		}
		if len(list) > 0 {
			return fmt.Sprintf("%q is not one of the row's options", s)
		}
	case "text":
		if _, ok := v.(string); !ok {
			return "the row takes a text"
		}
	}
	return ""
}
