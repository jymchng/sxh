package nouns

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// $.settings: what the settings files, --settings and managed policy
// hold; read only.
func init() {
	host.RegisterNoun(host.NounFunc{N: "settings", M: []host.Method{
		{Name: "read", Event: host.EventSame, Input: settingsInput, Call: settingsRead, Wrap: settingsKeyWrap},
	}})
}

// settingsKeyWrap: a read of one key is the read of the object,
// projected; it raises no event of its own.
const settingsKeyWrap = `(call) => function read(args) {
  if (args && typeof args === 'object' && typeof args.key === 'string') {
    const key = args.key;
    return call({}).then((all) => (all && Object.prototype.hasOwnProperty.call(all, key) ? all[key] : undefined));
  }
  return call(args);
}`

var settingsSources = map[string]bool{"user": true, "project": true, "local": true, "flag": true, "policy": true}

func settingsInput(c *host.Call) (host.Value, error) {
	a := c.Arg(0)
	e := jsrt.NewObject()
	if src := jsrt.StringField(a, "source"); src != "" {
		if !settingsSources[src] {
			return nil, fmt.Errorf("%q is no settings source: user, project, local, flag or policy", src)
		}
		e.Set("source", src)
	}
	layers, err := Layers(c.Ctx, c.Session.ID, c.Session.ConfigDir, cwdOf(c))
	if err != nil {
		return nil, err
	}
	e.Set("layers", layers)
	return e, nil
}

// Layers are the settings sources of a session, lowest precedence first
// ([{ source, settings }]): the bound engine's, or the files.
func Layers(ctx context.Context, sessionID, configDir, cwd string) ([]any, error) {
	if eng := engineOf(); eng != nil && sessionID != "" {
		list, err := eng.SettingsLayers(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		out := make([]any, len(list))
		for i, l := range list {
			out[i] = l
		}
		return out, nil
	}
	read := func(p string) host.Value {
		b, err := os.ReadFile(p)
		if err != nil {
			return jsrt.NewObject()
		}
		v, err := jsrt.FromJSON(b)
		if err != nil {
			return jsrt.NewObject()
		}
		return v
	}
	var out []any
	if configDir != "" {
		out = append(out, jsrt.NewObject("source", "user", "settings", read(filepath.Join(configDir, "settings.json"))))
	}
	if cwd != "" {
		out = append(out, jsrt.NewObject("source", "project", "settings", read(filepath.Join(cwd, ".claude", "settings.json"))))
		out = append(out, jsrt.NewObject("source", "local", "settings", read(filepath.Join(cwd, ".claude", "settings.local.json"))))
	}
	return out, nil
}

func settingsRead(c *host.Call) (host.Value, error) {
	layers, _ := jsrt.Field(c.Input, "layers")
	list, _ := layers.([]any)
	if src := jsrt.StringField(c.Input, "source"); src != "" {
		for _, l := range list {
			if jsrt.StringField(l, "source") == src {
				s, _ := jsrt.Field(l, "settings")
				out := jsrt.Clone(s)
				// Several managed tiers: the policy read also holds them
				// (Claude Code 2.1.341).
				if o, ok := out.(*jsrt.Object); ok {
					for _, k := range []string{"managedTiers", "administratorPolicy"} {
						if v, ok := jsrt.Field(l, k); ok {
							o.Set(k, jsrt.Clone(v))
						}
					}
				}
				return out, nil
			}
		}
		return jsrt.NewObject(), nil
	}
	return Merge(list), nil
}

// Merge is the engine's merge of settings layers: a scalar from the last
// source that has it, lists joined (without repeats), objects merged.
func Merge(layers []any) host.Value {
	out := jsrt.NewObject()
	for _, l := range layers {
		s, _ := jsrt.Field(l, "settings")
		if o, ok := s.(*jsrt.Object); ok {
			mergeInto(out, o)
		}
	}
	return out
}

func mergeInto(dst, src *jsrt.Object) {
	for _, k := range src.Keys {
		v := src.Values[k]
		cur, has := dst.Get(k)
		switch x := v.(type) {
		case *jsrt.Object:
			if co, ok := cur.(*jsrt.Object); ok && has {
				mergeInto(co, x)
				continue
			}
			n := jsrt.NewObject()
			mergeInto(n, x)
			dst.Set(k, n)
		case []any:
			if cl, ok := cur.([]any); ok && has {
				seen := map[string]bool{}
				var joined []any
				for _, e := range append(append([]any(nil), cl...), x...) {
					b, _ := json.Marshal(e)
					if !seen[string(b)] {
						seen[string(b)] = true
						joined = append(joined, e)
					}
				}
				dst.Set(k, joined)
				continue
			}
			dst.Set(k, jsrt.Clone(x))
		default:
			dst.Set(k, v)
		}
	}
}
