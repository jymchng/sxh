package app

import (
	"encoding/json"
	"path"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// availableModels (CONF-133) restricts the models /model offers and
// accepts, as Claude Code 2.1.337's setting of that name (docs/cc-parity/
// source-notes/configuration-2.1.337.md §8.6): unset allows every model;
// an empty list allows only the default model (the Default row); an
// entry allows a model by its id, an alias, provider/model, provider/*
// (sxh: every model of a provider), a family alias (opus, sonnet, haiku,
// fable: every id of that family) or a version prefix (ids that extend
// it: claude-opus-5 allows claude-opus-5-5). The daemon's default model
// stays allowed.
type modelAllow struct {
	set     bool
	entries []string
}

func (m *Model) availableModels() modelAllow {
	raw, ok := m.prefs.Raw(prefs.AvailableModels)
	if !ok {
		return modelAllow{}
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		return modelAllow{}
	}
	return modelAllow{set: true, entries: list}
}

// families are Claude Code's family aliases.
var families = []string{"opus", "sonnet", "haiku", "fable"}

func (a modelAllow) allows(mi state.ModelInfo) bool {
	if !a.set || mi.Default {
		return true
	}
	for _, e := range a.entries {
		if allowEntry(strings.TrimSpace(e), mi) {
			return true
		}
	}
	return false
}

func allowEntry(e string, mi state.ModelInfo) bool {
	if e == "" {
		return false
	}
	if p, rest, ok := strings.Cut(e, "/"); ok && p == mi.Provider {
		if rest == "" || rest == "*" {
			return true
		}
		e = rest
	}
	if ok, _ := path.Match(e, mi.Model); ok {
		return true
	}
	if strings.EqualFold(e, mi.Model) || strings.HasPrefix(mi.Model, e+"-") {
		return true
	}
	for _, al := range mi.Aliases {
		if strings.EqualFold(al, e) {
			return true
		}
	}
	for _, f := range families {
		if strings.EqualFold(e, f) && strings.Contains(mi.Model, "-"+f+"-") {
			return true
		}
	}
	return false
}

// allowsName says whether a /model name is allowed: the model it names
// in the list, or, for a name no list has, the name itself.
func (a modelAllow) allowsName(name string, l modelList) bool {
	if !a.set {
		return true
	}
	if mi, ok := findModelRef(l, name); ok {
		return a.allows(mi)
	}
	for _, e := range a.entries {
		if strings.EqualFold(strings.TrimSpace(e), name) {
			return true
		}
	}
	return false
}
