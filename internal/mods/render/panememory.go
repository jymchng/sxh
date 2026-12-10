package render

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// PaneMemory remembers the pane ids a person opened from a plugin, across
// sessions, until they close the pane by hand: an unasked open of such
// an id is seated from PaneAsked columns instead of PaneUnasked.
type PaneMemory interface {
	Asked(plugin, id string) bool
	SetAsked(plugin, id string, asked bool)
}

// PluginPanesKey is the global state file's key for the record, as
// Claude Code writes it in ~/.claude.json (live-captures §2.4):
// {"pluginPanes": {"asked": [{"plugin": "tool-calls", "id": "tool-calls"}]}}.
const PluginPanesKey = "pluginPanes"

// GlobalPaneMemory keeps the record in the layout's global state file
// (~/.sxh.json, the counterpart of ~/.claude.json).
type GlobalPaneMemory struct{ Home sxhhome.Layout }

// PaneRef is one entry of pluginPanes.asked.
type PaneRef struct {
	Plugin string `json:"plugin"`
	ID     string `json:"id"`
}

type pluginPanes struct {
	Asked []PaneRef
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
	asked := p.Asked
	if asked == nil {
		asked = []PaneRef{}
	}
	out["asked"] = asked
	if g.Extra == nil {
		g.Extra = map[string]json.RawMessage{}
	}
	b, _ := json.Marshal(out)
	g.Extra[PluginPanesKey] = b
}

func (p pluginPanes) has(plugin, id string) bool {
	for _, x := range p.Asked {
		if x.Plugin == plugin && x.ID == id {
			return true
		}
	}
	return false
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
	return readPluginPanes(g).has(plugin, id)
}

// SetAsked records (asked) or forgets the person's open of id.
func (m GlobalPaneMemory) SetAsked(plugin, id string, asked bool) {
	if !m.Home.Valid() || m.Asked(plugin, id) == asked {
		return
	}
	_ = m.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		p := readPluginPanes(g)
		keep := make([]PaneRef, 0, len(p.Asked)+1)
		for _, x := range p.Asked {
			if x.Plugin != plugin || x.ID != id {
				keep = append(keep, x)
			}
		}
		if asked {
			keep = append(keep, PaneRef{Plugin: plugin, ID: id})
		}
		p.Asked = keep
		writePluginPanes(g, p)
		return nil
	})
}
