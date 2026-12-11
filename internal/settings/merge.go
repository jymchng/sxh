package settings

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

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
	// Value is the merged value: string, bool, int64, float64, []string,
	// map[string]string or json.RawMessage.
	Value any
	// Scope and File say where a scalar or object value comes from (the
	// highest scope that sets it). For lists and maps see Items.
	Scope Scope
	File  string
	// Items are the elements of a list of strings or of a map of
	// strings, each with its origin.
	Items []Item
	// ByScope is the value each scope sets, before merging.
	ByScope map[Scope]any
}

// FileInfo is a scope's file in a snapshot.
type FileInfo struct {
	*File
	// Loaded is false when the file was not consulted; Skipped says why
	// ("untrusted workspace", "invalid").
	Loaded  bool
	Skipped string
	// Untrusted: the file belongs to a workspace nobody has trusted and
	// loads for a session that could not ask (a non-interactive run):
	// its permissions.allow entries are ignored, the rest applies, as in
	// Claude Code's print mode.
	Untrusted bool
	// RulesOff: the file belongs to a workspace trusted only through a
	// folder above it (Request.Inherited): its permissions.allow and
	// permissions.additionalDirectories entries are ignored.
	RulesOff bool
}

// SkippedUntrusted is FileInfo.Skipped of a project file whose folder
// nobody has trusted.
const SkippedUntrusted = "untrusted workspace"

// SkippedInvalid is FileInfo.Skipped of a file with validation errors.
const SkippedInvalid = "invalid"

// SystemValue is a value of the system layer (the daemon's own
// settings), below every settings file.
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
	Files []FileInfo
	// Entries has one entry per key, set or not, in display order.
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
	// Tree is the merged settings as one JSON object.
	Tree map[string]any

	index map[string]*Entry
}

// mergeLayer is one source taking part in a merge.
type mergeLayer struct {
	scope Scope
	file  string
	tree  map[string]any
}

// jsonKey identifies a JSON value for de-duplication.
func jsonKey(v any) string {
	if s, ok := v.(string); ok {
		return "s:" + s
	}
	return "j:" + string(encodeJSON(v))
}

// mergeValue merges src over dst as Claude Code does (lodash mergeWith
// with its customizer): objects merge member by member, arrays are
// concatenated dst-then-src and de-duplicated, anything else is replaced.
func mergeValue(dst, src any) any {
	switch s := src.(type) {
	case map[string]any:
		d, ok := dst.(map[string]any)
		if !ok {
			return cloneJSON(s)
		}
		out := make(map[string]any, len(d)+len(s))
		for k, v := range d {
			out[k] = v
		}
		for k, v := range s {
			if cur, has := out[k]; has {
				out[k] = mergeValue(cur, v)
			} else {
				out[k] = cloneJSON(v)
			}
		}
		return out
	case []any:
		d, ok := dst.([]any)
		if !ok {
			return cloneJSON(s)
		}
		out := make([]any, 0, len(d)+len(s))
		seen := make(map[string]bool, len(d)+len(s))
		for _, list := range [][]any{d, s} {
			for _, it := range list {
				k := jsonKey(it)
				if !seen[k] {
					seen[k] = true
					out = append(out, it)
				}
			}
		}
		return out
	}
	return src
}

// setPath stores a value at a dotted path of a tree, creating the
// objects on the way.
func setPath(tree map[string]any, path []string, v any) {
	cur := tree
	for i, seg := range path {
		if i == len(path)-1 {
			cur[seg] = v
			return
		}
		next, ok := cur[seg].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[seg] = next
		}
		cur = next
	}
}

// untypedValue converts a Go value of the system layer (string, bool,
// int64, []string, map[string]string, json.RawMessage) into a JSON tree
// value.
func untypedValue(v any) any {
	switch t := v.(type) {
	case []string:
		out := make([]any, len(t))
		for i, s := range t {
			out[i] = s
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(t))
		for k, s := range t {
			out[k] = s
		}
		return out
	case int64:
		return json.Number(strconv.FormatInt(t, 10))
	case int:
		return json.Number(strconv.Itoa(t))
	case float64:
		return json.Number(strconv.FormatFloat(t, 'f', -1, 64))
	case json.RawMessage:
		if d, err := decodeJSON(t); err == nil {
			return d
		}
		return nil
	}
	return v
}

// specialMerge computes the value of a key with a merge rule of its own
// from the values the layers set (lowest first). ok is false when no
// layer sets the key; top is the index of the layer the value is
// attributed to.
func specialMerge(k *Key, vals []any, has []bool) (v any, top int, ok bool) {
	top = -1
	for i := range vals {
		if has[i] {
			top = i
		}
	}
	if top < 0 {
		return nil, -1, false
	}
	switch k.Merge {
	case MergeReplace:
		return cloneJSON(vals[top]), top, true
	case MergeShallow:
		out := map[string]any{}
		for i := range vals {
			if m, isObj := vals[i].(map[string]any); has[i] && isObj {
				for name, e := range m {
					out[name] = cloneJSON(e)
				}
			}
		}
		return out, top, true
	case MergeLowest:
		rank := func(v any) int {
			s, _ := v.(string)
			for i, e := range k.Enum {
				if e == s {
					return i
				}
			}
			return len(k.Enum)
		}
		best := -1
		for i := range vals {
			if has[i] && (best < 0 || rank(vals[i]) <= rank(vals[best])) {
				best = i
			}
		}
		return vals[best], best, true
	case MergeAnyTrue, MergeAnyFalse:
		want := k.Merge == MergeAnyTrue
		for i := len(vals) - 1; i >= 0; i-- {
			if b, isBool := vals[i].(bool); has[i] && isBool && b == want {
				return want, i, true
			}
		}
		return vals[top], top, true
	}
	return nil, top, false
}

// Merge combines scope files (highest precedence first) and the system
// layer into a snapshot. home anchors "~/" in file rules.
func Merge(workspace string, trusted bool, files []FileInfo, system []SystemValue, home string) *Snapshot {
	return mergeWith(workspace, trusted, files, system, home, "")
}

func mergeWith(workspace string, trusted bool, files []FileInfo, system []SystemValue, home, globalFile string) *Snapshot {
	compile()
	snap := &Snapshot{Workspace: workspace, Trusted: trusted, Files: files, index: make(map[string]*Entry, len(entryKeys))}
	// Layers, lowest first: the system layer, then the files.
	var layers []mergeLayer
	if len(system) > 0 {
		sys := mergeLayer{scope: ScopeSystem, tree: map[string]any{}}
		for _, sv := range system {
			if sv.Value == nil {
				continue
			}
			if uv := untypedValue(sv.Value); uv != nil {
				setPath(sys.tree, strings.Split(sv.Key, "."), uv)
				sys.file = sv.File
			}
		}
		if len(sys.tree) > 0 {
			layers = append(layers, sys)
		}
	}
	for i := len(files) - 1; i >= 0; i-- {
		f := files[i]
		if f.File != nil && !f.Loaded && f.Skipped == SkippedUntrusted && f.Tree != nil {
			// A folder nobody has trusted yet: its settings wait for the
			// trust dialog, but the variables of Claude Code's short
			// list apply already (review C item 19).
			kept, ignored := untrustedEnv(f.Tree)
			if len(kept) > 0 {
				layers = append(layers, mergeLayer{scope: f.Scope, file: f.Path, tree: map[string]any{KeyEnv: kept}})
			}
			if len(ignored) > 0 {
				snap.Diagnostics = append(snap.Diagnostics, Diagnostic{
					Scope: f.Scope, File: f.Path, Key: KeyEnv, Severity: SeverityWarning, Kind: KindNote, StatusOnly: true,
					Message: "Ignoring " + strings.Join(ignored, ", ") + " in the env block of " + projectFileLabel(f.Scope, f.Scope, f.Path) +
						": this folder is not trusted, so its settings files may set only a short list of variables, each to certain values only, such as DISABLE_TELEMETRY=1.",
				})
			}
			continue
		}
		if f.File == nil || (!f.Loaded && f.Skipped != SkippedInvalid) {
			continue
		}
		snap.Diagnostics = append(snap.Diagnostics, f.Diagnostics...)
		if f.Tree == nil || !f.Loaded {
			continue
		}
		tree := f.Tree
		if f.Untrusted {
			// A folder nobody trusted, in a session that cannot ask:
			// its allow rules do not count (Claude Code's print mode).
			if perms, isObj := tree["permissions"].(map[string]any); isObj {
				if allow, isList := perms["allow"].([]any); isList && len(allow) > 0 {
					tree = cloneJSON(tree).(map[string]any)
					delete(tree["permissions"].(map[string]any), "allow")
					if globalFile == "" {
						globalFile = "~/.sxh.json"
					}
					entries := "entries"
					if len(allow) == 1 {
						entries = "entry"
					}
					snap.Diagnostics = append(snap.Diagnostics, Diagnostic{
						Scope: f.Scope, File: f.Path, Key: KeyAllow, Severity: SeverityWarning, Kind: KindNote,
						Message: "Ignoring " + strconv.Itoa(len(allow)) + " permissions.allow " + entries + " from " +
							projectFileLabel(f.Scope, f.Scope, f.Path) + ": this workspace has not been trusted. Run sxh interactively here once and accept the trust dialog, or set projects[" +
							strconv.Quote(workspace) + "].hasTrustDialogAccepted: true in " + globalFile + ".",
					})
				}
			}
		}
		if f.RulesOff {
			tree = withoutRules(tree, func(n int, what string) {
				snap.Diagnostics = append(snap.Diagnostics, Diagnostic{
					Scope: f.Scope, File: f.Path, Key: KeyAllow, Severity: SeverityWarning, Kind: KindNote,
					Message: "Ignoring " + strconv.Itoa(n) + " " + what + " from " + projectFileLabel(f.Scope, f.Scope, f.Path) +
						": this folder is trusted only through a parent directory. Trust it explicitly (/cd to it and choose \"Yes, trust it and apply them\") for them to apply.",
				})
			})
		}
		layers = append(layers, mergeLayer{scope: f.Scope, file: f.Path, tree: tree})
	}
	merged := map[string]any{}
	for _, l := range layers {
		merged = mergeValue(merged, l.tree).(map[string]any)
	}
	// Keys with a merge rule of their own, and the managed re-assertion.
	special := map[string]int{} // key name -> layer the value is attributed to
	for _, k := range entryKeys {
		if k.Merge == MergeDefault {
			continue
		}
		path := k.path()
		vals, has := make([]any, len(layers)), make([]bool, len(layers))
		for i, l := range layers {
			vals[i], has[i] = lookupPath(l.tree, path)
		}
		if k.Merge == MergePolicy {
			// The managed files (the base file and its drop-ins) merge
			// among themselves; their result replaces the others'.
			var pol any
			for i, l := range layers {
				if l.scope == ScopeManaged && has[i] {
					if pol == nil {
						pol = cloneJSON(vals[i])
					} else {
						pol = mergeValue(pol, vals[i])
					}
					special[k.Name] = i
				}
			}
			if pol != nil {
				setPath(merged, path, pol)
			}
			continue
		}
		if v, top, ok := specialMerge(k, vals, has); ok {
			setPath(merged, path, v)
			special[k.Name] = top
		}
	}
	snap.Tree = merged

	for _, k := range entryKeys {
		path := k.path()
		v, set := lookupPath(merged, path)
		if !set {
			e := unsetEntry(k)
			snap.Entries = append(snap.Entries, e)
			snap.index[k.Name] = e
			continue
		}
		e := &Entry{Key: k, Set: true, Value: typedValue(k.Type, v), ByScope: map[Scope]any{}}
		snap.Entries = append(snap.Entries, e)
		snap.index[k.Name] = e
		top := -1
		for i, l := range layers {
			if lv, has := lookupPath(l.tree, path); has {
				e.ByScope[l.scope] = typedValue(k.Type, lv)
				top = i
			}
		}
		if i, ok := special[k.Name]; ok {
			top = i
		}
		if top >= 0 {
			e.Scope, e.File = layers[top].scope, layers[top].file
		}
		switch k.Type {
		case TypeStringList:
			// Each element belongs to the highest scope that lists it.
			for _, item := range e.Value.([]string) {
				it := Item{Value: item}
				for _, l := range layers {
					if lv, has := lookupPath(l.tree, path); has {
						for _, x := range typedValue(TypeStringList, lv).([]string) {
							if x == item {
								it.Scope, it.File = l.scope, l.file
								break
							}
						}
					}
				}
				e.Items = append(e.Items, it)
			}
		case TypeStringMap:
			m := e.Value.(map[string]string)
			for name, val := range m {
				it := Item{Name: name, Value: val}
				for _, l := range layers {
					if lv, has := lookupPath(l.tree, append(append([]string(nil), path...), name)); has {
						if _, isStr := lv.(string); isStr {
							it.Scope, it.File = l.scope, l.file
						}
					}
				}
				e.Items = append(e.Items, it)
			}
			sort.SliceStable(e.Items, func(i, j int) bool { return e.Items[i].Name < e.Items[j].Name })
		}
	}
	rc := permissions.RuleContext{WorkspaceRoot: workspace, Home: home}
	for _, part := range []struct {
		key    string
		effect permissions.Effect
	}{{KeyDeny, permissions.Deny}, {KeyAsk, permissions.Ask}, {KeyAllow, permissions.Allow}} {
		e := snap.index[part.key]
		if e == nil {
			continue
		}
		for _, it := range e.Items {
			rules, err := permissions.ParseRule(it.Value, part.effect, rc)
			if err != nil {
				snap.Diagnostics = append(snap.Diagnostics, Diagnostic{
					Scope: it.Scope, File: it.File, Key: part.key, Severity: SeverityWarning, Kind: KindValidation,
					Message: `Invalid permission rule "` + it.Value + `" was skipped: ` + strings.TrimPrefix(err.Error(), permissions.ErrBadRule.Error()+": "),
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

// unsetEntries holds the shared entry of each key for the snapshots in
// which no scope sets it (filled by compile).
var unsetEntries = map[string]*Entry{}

func unsetEntry(k *Key) *Entry { return unsetEntries[k.Name] }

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

// Bool returns the effective value of a boolean key and whether any
// scope sets it.
func (s *Snapshot) Bool(key string) (value, set bool) {
	if e := s.Entry(key); e != nil && e.Set {
		if v, ok := e.Value.(bool); ok {
			return v, true
		}
	}
	return false, false
}

// Int returns the effective value of a number key, truncated to an
// integer, and whether any scope sets it.
func (s *Snapshot) Int(key string) (value int, set bool) {
	if e := s.Entry(key); e != nil && e.Set {
		switch v := e.Value.(type) {
		case float64:
			return int(v), true
		case int:
			return v, true
		case int64:
			return int(v), true
		case json.Number:
			if f, err := v.Float64(); err == nil {
				return int(f), true
			}
		}
	}
	return 0, false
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

// AnyBool reports whether any scope sets a bool key to want.
func (s *Snapshot) AnyBool(key string, want bool) bool {
	e := s.Entry(key)
	if e == nil || !e.Set {
		return false
	}
	for _, v := range e.ByScope {
		if b, ok := v.(bool); ok && b == want {
			return true
		}
	}
	return false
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

// Lookup returns the merged JSON value at a dotted path of object
// members ("modelSettings", "sandbox.network"): a string, bool,
// json.Number, []any or map[string]any. The result is shared: do not
// modify it.
func (s *Snapshot) Lookup(path ...string) (any, bool) {
	if s == nil || s.Tree == nil {
		return nil, false
	}
	return lookupPath(s.Tree, path)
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

// ValidationErrors lists the problems of the snapshot's files as Claude
// Code reports them: schema errors and invalid JSON (severity "fatal":
// the file is skipped entirely) and skipped permission rules
// ("warning").
func (s *Snapshot) ValidationErrors() []ValidationError {
	out := []ValidationError{}
	if s == nil {
		return out
	}
	for _, d := range s.Diagnostics {
		if d.Kind != KindValidation {
			continue
		}
		sev := "fatal"
		if d.Severity == SeverityWarning {
			sev = "warning"
		}
		out = append(out, ValidationError{
			File: d.File, Path: d.Key, Message: d.Message, Severity: sev, Suggestion: d.Suggestion, DocLink: d.DocLink,
			Expected: d.Expected, InvalidValue: d.InvalidValue, Line: d.Line, Column: d.Column, Scope: d.Scope,
		})
	}
	return out
}

// withoutRules drops permissions.allow and permissions.additionalDirectories
// from a file's tree (a copy when anything is dropped), telling dropped
// how many entries of each went.
func withoutRules(tree map[string]any, dropped func(n int, what string)) map[string]any {
	perms, ok := tree["permissions"].(map[string]any)
	if !ok {
		return tree
	}
	out, copied := tree, false
	for _, k := range []struct{ key, one, many string }{
		{"allow", "permissions.allow entry", "permissions.allow entries"},
		{"additionalDirectories", "permissions.additionalDirectories entry", "permissions.additionalDirectories entries"},
	} {
		list, isList := perms[k.key].([]any)
		if !isList || len(list) == 0 {
			continue
		}
		if !copied {
			out, copied = cloneJSON(tree).(map[string]any), true
		}
		delete(out["permissions"].(map[string]any), k.key)
		what := k.many
		if len(list) == 1 {
			what = k.one
		}
		dropped(len(list), what)
	}
	return out
}
