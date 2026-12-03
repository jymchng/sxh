package settings

// Effort persistence and caps (CFG-10, docs/cc-parity/research/effort.md
// §5): the saved defaults effortLevel and modelSettings.<model>.effortLevel,
// and the caps maxEffortLevel and modelSettings.<model>.maxEffortLevel.

// scopesHighFirst lists the scopes of an entry's ByScope, highest
// precedence first (the system layer last).
func scopesHighFirst(e *Entry) []Scope {
	var out []Scope
	for _, sc := range append(append([]Scope(nil), Precedence...), ScopeSystem) {
		if _, ok := e.ByScope[sc]; ok {
			out = append(out, sc)
		}
	}
	return out
}

// Effort sources reported with an effective effort level.
const (
	EffortSourceTurn          = "turn"           // turn.submit {effort} (ultrathink)
	EffortSourceEnv           = "env"            // SXH_EFFORT_LEVEL
	EffortSourceSession       = "session"        // session.configure {effort} (/effort, --effort)
	EffortSourceModelSettings = "model_settings" // modelSettings.<model>.effortLevel
	EffortSourceSettings      = "settings"       // effortLevel
	EffortSourceDefault       = "default"        // the model's default
)

// SavedEffort is the saved effort default for a model: the
// modelSettings.<model>.effortLevel of the highest scope that sets one
// (source model_settings), else effortLevel (source settings). models are
// the names the model goes by (configured name, canonical id).
func (s *Snapshot) SavedEffort(models ...string) (level, source string) {
	if e := s.Entry(KeyModelSettings); e != nil && e.Set {
		for _, sc := range scopesHighFirst(e) {
			ms := ParseModelSettings(e.ByScope[sc])
			for _, m := range models {
				if v := ms[m].EffortLevel; m != "" && v != "" {
					return v, EffortSourceModelSettings
				}
			}
		}
	}
	if v, _ := s.String(KeyEffort); v != "" {
		return v, EffortSourceSettings
	}
	return "", ""
}

// EffortCap is the effort cap for a model: within one scope a model's
// modelSettings maxEffortLevel replaces the top-level maxEffortLevel
// ("max" exempts the model); across scopes the lowest cap wins. "" means
// no cap.
func (s *Snapshot) EffortCap(models ...string) string {
	if s == nil {
		return ""
	}
	top := s.Entry(KeyMaxEffort)
	per := s.Entry(KeyModelSettings)
	scopes := map[Scope]bool{}
	for _, e := range []*Entry{top, per} {
		if e != nil {
			for sc := range e.ByScope {
				scopes[sc] = true
			}
		}
	}
	best := -1
	for sc := range scopes {
		capOf := ""
		if top != nil {
			capOf, _ = top.ByScope[sc].(string)
		}
		if per != nil {
			ms := ParseModelSettings(per.ByScope[sc])
			for _, m := range models {
				if v := ms[m].MaxEffortLevel; m != "" && v != "" {
					capOf = v
					break
				}
			}
		}
		if capOf == "" || capOf == "max" {
			continue // no cap in this scope, or the model is exempt here
		}
		if r := EffortRank(capOf); r >= 0 && (best < 0 || r < best) {
			best = r
		}
	}
	if best < 0 {
		return ""
	}
	return EffortOrder[best]
}

// ClampEffort lowers level to capLevel when it is above it and reports
// whether it did.
func ClampEffort(level, capLevel string) (string, bool) {
	l, c := EffortRank(level), EffortRank(capLevel)
	if l < 0 || c < 0 || l <= c {
		return level, false
	}
	return capLevel, true
}
