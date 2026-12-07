package settings

import (
	"encoding/json"
	"sort"

	"github.com/sxh-io/sxh/internal/permissions"
)

// Item is one element of a merged list or map with its origin.
type Item struct {
	// Name is the entry name of a map key (the variable of env); empty
	// for list elements.
	Name  string
	Value string
	Scope Scope
	File  string
}

// Entry is the effective value of one key.
type Entry struct {
	Key *Key
	// Set is false when no scope sets the key.
	Set bool
	// Value is the merged value: string, bool, int64, []string,
	// map[string]string or json.RawMessage.
	Value any
	// Scope and File say where a scalar or object value comes from (the
	// highest scope that sets it). For lists and maps see Items.
	Scope Scope
	File  string
	// Items are the elements of a list or map key, each with its origin.
	Items []Item
	// ByScope is the value each scope sets, before merging.
	ByScope map[Scope]any
}

// FileInfo is a scope's file in a snapshot.
type FileInfo struct {
	*File
	// Loaded is false when the file was not consulted; Skipped says why
	// ("untrusted workspace").
	Loaded  bool
	Skipped string
}

// SystemValue is a value of the system layer (the daemon configuration
// file), below every settings file.
type SystemValue struct {
	Key   string
	Value any
	File  string
}

// Snapshot is the merged settings of one workspace.
type Snapshot struct {
	Workspace string
	Trusted   bool
	// Files are the scope files, highest precedence first.
	Files       []FileInfo
	Entries     []*Entry
	Diagnostics []Diagnostic
	// Rules are the permission rules of permissions.deny, ask and allow,
	// compiled for this workspace.
	Rules []permissions.PolicyRule
	// Profile is the active profile the snapshot was built with ("" =
	// none).
	Profile string
	// Sources is the setting-sources limit the snapshot was built with
	// ("" = user, project and local all load).
	Sources string

	index map[string]*Entry
}

// Merge combines scope files (highest precedence first) and the system
// layer into a snapshot. home anchors "~/" in file rules.
func Merge(workspace string, trusted bool, files []FileInfo, system []SystemValue, home string) *Snapshot {
	snap := &Snapshot{Workspace: workspace, Trusted: trusted, Files: files, index: map[string]*Entry{}}
	for _, f := range files {
		if f.Loaded {
			snap.Diagnostics = append(snap.Diagnostics, f.Diagnostics...)
		}
	}
	for _, k := range keys {
		e := &Entry{Key: k, ByScope: map[Scope]any{}}
		snap.Entries = append(snap.Entries, e)
		snap.index[k.Name] = e
		type layer struct {
			scope Scope
			file  string
			v     any
		}
		var layers []layer // highest first
		for _, f := range files {
			if !f.Loaded {
				continue
			}
			if v, ok := f.Values[k.Name]; ok {
				layers = append(layers, layer{f.Scope, f.Path, v})
				e.ByScope[f.Scope] = v
			}
		}
		for _, sv := range system {
			if sv.Key == k.Name && sv.Value != nil {
				layers = append(layers, layer{ScopeSystem, sv.File, sv.Value})
				e.ByScope[ScopeSystem] = sv.Value
			}
		}
		if len(layers) == 0 {
			continue
		}
		e.Set = true
		switch k.Type {
		case TypeStringList:
			seen := map[string]bool{}
			list := []string{}
			for _, l := range layers {
				for _, item := range l.v.([]string) {
					if seen[item] {
						continue
					}
					seen[item] = true
					list = append(list, item)
					e.Items = append(e.Items, Item{Value: item, Scope: l.scope, File: l.file})
				}
			}
			e.Value = list
		case TypeStringMap:
			m := map[string]string{}
			for _, l := range layers {
				for name, val := range l.v.(map[string]string) {
					if _, dup := m[name]; dup {
						continue
					}
					m[name] = val
					e.Items = append(e.Items, Item{Name: name, Value: val, Scope: l.scope, File: l.file})
				}
			}
			sort.SliceStable(e.Items, func(i, j int) bool { return e.Items[i].Name < e.Items[j].Name })
			e.Value = m
		default:
			e.Value, e.Scope, e.File = layers[0].v, layers[0].scope, layers[0].file
			if k.Name == KeyHooks {
				// Hooks of every scope run: the effective value lists
				// them all, lowest scope first.
				merged := map[string][]json.RawMessage{}
				for i := len(layers) - 1; i >= 0; i-- {
					var byEvent map[string][]json.RawMessage
					if raw, ok := layers[i].v.(json.RawMessage); ok && json.Unmarshal(raw, &byEvent) == nil {
						for ev, list := range byEvent {
							merged[ev] = append(merged[ev], list...)
						}
					}
				}
				if b, err := json.Marshal(merged); err == nil {
					e.Value = json.RawMessage(b)
				}
			}
		}
	}
	rc := permissions.RuleContext{WorkspaceRoot: workspace, Home: home}
	for _, part := range []struct {
		key    string
		effect permissions.Effect
	}{{KeyDeny, permissions.Deny}, {KeyAsk, permissions.Ask}, {KeyAllow, permissions.Allow}} {
		for _, it := range snap.index[part.key].Items {
			rules, err := permissions.ParseRule(it.Value, part.effect, rc)
			if err != nil {
				snap.Diagnostics = append(snap.Diagnostics, Diagnostic{
					Scope: it.Scope, File: it.File, Key: part.key, Severity: SeverityError,
					Message: err.Error() + " (this entry is ignored)",
				})
				continue
			}
			for _, r := range rules {
				r.ID = RuleID(it.Scope, part.effect, it.Value)
				r.Scope, r.File = string(it.Scope), it.File
				snap.Rules = append(snap.Rules, r)
			}
		}
	}
	return snap
}

// RuleID is the id permission.rules.list reports for a settings rule.
func RuleID(scope Scope, effect permissions.Effect, text string) string {
	return "settings:" + string(scope) + ":" + string(effect) + ":" + text
}

// Entry returns the effective entry of a key (nil for an unknown key).
func (s *Snapshot) Entry(key string) *Entry {
	if s == nil {
		return nil
	}
	return s.index[key]
}

// String returns the effective value of a string or enum key ("" when
// unset) and the scope it comes from.
func (s *Snapshot) String(key string) (string, Scope) {
	if e := s.Entry(key); e != nil && e.Set {
		if v, ok := e.Value.(string); ok {
			return v, e.Scope
		}
	}
	return "", ""
}

// Strings returns the merged value of a list key.
func (s *Snapshot) Strings(key string) []string {
	if e := s.Entry(key); e != nil && e.Set {
		if v, ok := e.Value.([]string); ok {
			return v
		}
	}
	return nil
}

// StringsFrom returns the elements of a list key that come from the
// scopes keep accepts, in merge order, and whether any such scope sets
// the key (an empty list is a value).
func (s *Snapshot) StringsFrom(key string, keep func(Scope) bool) (list []string, set bool) {
	e := s.Entry(key)
	if e == nil || !e.Set {
		return nil, false
	}
	for sc := range e.ByScope {
		set = set || keep(sc)
	}
	if !set {
		return nil, false
	}
	list = []string{}
	for _, it := range e.Items {
		if keep(it.Scope) {
			list = append(list, it.Value)
		}
	}
	return list, true
}

// BoolFrom returns the value of a bool key in the highest scope keep
// accepts, and whether any such scope sets it.
func (s *Snapshot) BoolFrom(key string, keep func(Scope) bool) (value, set bool) {
	e := s.Entry(key)
	if e == nil || !e.Set {
		return false, false
	}
	for _, sc := range append(append([]Scope(nil), Precedence...), ScopeSystem) {
		if !keep(sc) {
			continue
		}
		if v, ok := e.ByScope[sc].(bool); ok {
			return v, true
		}
	}
	return false, false
}

// Map returns the merged value of a map key.
func (s *Snapshot) Map(key string) map[string]string {
	if e := s.Entry(key); e != nil && e.Set {
		if v, ok := e.Value.(map[string]string); ok {
			return v
		}
	}
	return nil
}

// HasErrors reports whether any loaded file has error diagnostics.
func (s *Snapshot) HasErrors() bool {
	for _, d := range s.Diagnostics {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}
