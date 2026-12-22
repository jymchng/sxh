package app

import (
	"encoding/json"
	"path"
	"slices"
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
// stays allowed unless enforceAvailableModels is true. deniedModels
// hides and refuses what it names whatever availableModels says, and
// availableModelsMatch "exact" stops a version prefix from allowing
// longer ids (the daemon refuses the same models in session.configure).
type modelAllow struct {
	set     bool
	entries []string
	denied  []string
	exact   bool
	enforce bool
}

func (m *Model) availableModels() modelAllow {
	var a modelAllow
	list := func(p prefs.Pref) ([]string, bool) {
		raw, ok := m.prefs.Raw(p)
		if !ok {
			return nil, false
		}
		var l []string
		if json.Unmarshal(raw, &l) != nil {
			return nil, false
		}
		return l, true
	}
	a.entries, a.set = list(prefs.AvailableModels)
	a.denied, _ = list(prefs.DeniedModels)
	a.exact = m.prefs.String(prefs.AvailableModelsMatch) == "exact"
	a.enforce = m.prefs.Bool(prefs.EnforceAvailableModels, false)
	return a
}

// families are Claude Code's family aliases.
var families = []string{"opus", "sonnet", "haiku", "fable"}

func (a modelAllow) allows(mi state.ModelInfo) bool {
	for _, e := range a.denied {
		if allowEntry(strings.TrimSpace(e), mi, false) {
			return false
		}
	}
	if !a.set || (mi.Default && !a.enforce) {
		return true
	}
	for _, e := range a.entries {
		if allowEntry(strings.TrimSpace(e), mi, a.exact) {
			return true
		}
	}
	return false
}

func allowEntry(e string, mi state.ModelInfo, exact bool) bool {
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
	if strings.EqualFold(e, mi.Model) || (!exact && strings.HasPrefix(mi.Model, e+"-")) {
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
	if mi, ok := findModelRef(l, name); ok {
		return a.allows(mi)
	}
	for _, e := range a.denied {
		if strings.EqualFold(strings.TrimSpace(e), name) {
			return false
		}
	}
	if !a.set {
		return true
	}
	for _, e := range a.entries {
		if strings.EqualFold(strings.TrimSpace(e), name) {
			return true
		}
	}
	return false
}

// allowsTyped is allowsName for a name typed after /model. The default
// model has no exemption there ("/model opus" is refused when the list
// leaves Opus out; "/model default" is not), and a family alias whose
// newest model is left out goes to sxh-daemon, which gives the newest
// allowed model of the family or refuses it (Claude Code 2.1.354).
func (a modelAllow) allowsTyped(name string, l modelList) bool {
	family := strings.TrimSuffix(strings.ToLower(name), "[1m]")
	if mi, ok := findModelRef(l, name); ok && mi.DefaultOnly {
		// The daemon's list, which also has the entries this client does
		// not read (--settings). Another listed model of the family is
		// one the alias may give.
		for _, o := range l.Models {
			if !o.DefaultOnly && slices.Contains(families, family) && strings.Contains(o.Model, "-"+family+"-") {
				return true
			}
		}
		return false
	}
	strict := a
	strict.enforce = true
	if strict.allowsName(name, l) {
		return true
	}
	for _, f := range families {
		if family != f {
			continue
		}
		for _, e := range a.entries {
			e = strings.ToLower(strings.TrimSpace(e))
			if e == f || strings.Contains(e, f+"-") {
				return true
			}
		}
		return !a.set
	}
	return false
}
