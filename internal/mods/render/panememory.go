package render

import (
	"encoding/json"
	"sort"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// PaneMemory remembers the pane ids a person opened from a plugin, across
// sessions, until they close the pane by hand: an unasked open of such
// an id is seated from PaneAsked columns instead of PaneUnasked.
type PaneMemory interface {
	Asked(plugin, id string) bool
	SetAsked(plugin, id string, asked bool)
}

// PluginPanesKey is the global state file's key for the record, as in
// Claude Code's ~/.claude.json: {"pluginPanes": {"asked": {"<plugin>":
// ["<id>", ...]}}}.
const PluginPanesKey = "pluginPanes"

// GlobalPaneMemory keeps the record in the layout's global state file
// (~/.sxh.json, the counterpart of ~/.claude.json).
type GlobalPaneMemory struct{ Home sxhhome.Layout }

type pluginPanes struct {
	Asked map[string][]string `json:"asked,omitempty"`
	// rest keeps the keys of pluginPanes sxh does not know.
	rest map[string]json.RawMessage
}

func readPluginPanes(g *sxhhome.Global) pluginPanes {
	var p pluginPanes
	raw, ok := g.Extra[PluginPanesKey]
	if !ok {
		return p
	}
	_ = json.Unmarshal(raw, &p.rest)
	if a, ok := p.rest["asked"]; ok {
		_ = json.Unmarshal(a, &p.Asked)
		delete(p.rest, "asked")
	}
	return p
}

func writePluginPanes(g *sxhhome.Global, p pluginPanes) {
	out := map[string]any{}
	for k, v := range p.rest {
		out[k] = v
	}
	if len(p.Asked) > 0 {
		out["asked"] = p.Asked
	}
	if g.Extra == nil {
		g.Extra = map[string]json.RawMessage{}
	}
	if len(out) == 0 {
		delete(g.Extra, PluginPanesKey)
		return
	}
	b, _ := json.Marshal(out)
	g.Extra[PluginPanesKey] = b
}

// Asked reports whether the person opened id from plugin before.
func (m GlobalPaneMemory) Asked(plugin, id string) bool {
	if !m.Home.Valid() {
		return false
	}
	g, err := m.Home.ReadGlobal()
	if err != nil {
		return false
	}
	for _, x := range readPluginPanes(g).Asked[plugin] {
		if x == id {
			return true
		}
	}
	return false
}

// SetAsked records (asked) or forgets the person's open of id.
func (m GlobalPaneMemory) SetAsked(plugin, id string, asked bool) {
	if !m.Home.Valid() || m.Asked(plugin, id) == asked {
		return
	}
	_ = m.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		p := readPluginPanes(g)
		ids := p.Asked[plugin][:0:0]
		for _, x := range p.Asked[plugin] {
			if x != id {
				ids = append(ids, x)
			}
		}
		if asked {
			ids = append(ids, id)
			sort.Strings(ids)
		}
		if p.Asked == nil {
			p.Asked = map[string][]string{}
		}
		if len(ids) == 0 {
			delete(p.Asked, plugin)
		} else {
			p.Asked[plugin] = ids
		}
		writePluginPanes(g, p)
		return nil
	})
}
