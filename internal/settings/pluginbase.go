package settings

import (
	"encoding/json"
	"sort"
	"strings"
)

// The plugin base (Claude Code 2.1.337 `store.pluginBase`, set by
// setPluginSettingsBase): the settings an enabled plugin ships in the
// settings.json at its root. It is the lowest layer of the merged
// settings, below the user file (`nFi`: `s=RA(s,store.pluginBase,yj);
// s=RA(s,store.userBase,yj)`, then the sources), so every settings file
// wins over it.
//
// A plugin sets only the keys of PluginBaseKeys, as in Claude Code,
// whose plugin reference reads "Only the agent and subagentStatusLine
// keys are currently supported" (the store keeps a
// pluginAgentSettingProvider and a subagentStatusLinePluginContext for
// them). Any other key of the file is left out with a note: a plugin
// cannot add permission rules, hooks or environment variables this way.

// ScopePlugin is the scope of the plugin base. No settings file has it
// and settings.update cannot write it.
const ScopePlugin Scope = "plugin"

// PluginBaseKeys are the top-level keys a plugin's settings.json may
// set.
var PluginBaseKeys = []string{"agent", "subagentStatusLine"}

// PluginSettings is the settings.json of one enabled plugin.
type PluginSettings struct {
	// Plugin is the plugin's id ("name@marketplace"); Path its
	// settings.json (for messages).
	Plugin string
	Path   string
	// Data is the file's content: a JSON object.
	Data []byte
}

// PluginBaseFunc returns the settings of the plugins enabled for a
// request, lowest first (a later plugin wins over an earlier one). It is
// called for every snapshot request and must be fast (cached).
type PluginBaseFunc func(req Request) []PluginSettings

// SetPluginBase installs the source of the plugin base (nil removes
// it). The plugins module calls it once at start; when the set of
// enabled plugins changes the source returns other contents and the
// next snapshot follows.
func (st *Store) SetPluginBase(f PluginBaseFunc) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pluginBase = f
	st.snaps = map[snapKey]*Snapshot{}
}

// pluginBaseKey identifies a set of plugin settings in the snapshot
// cache.
func pluginBaseKey(ps []PluginSettings) string {
	if len(ps) == 0 {
		return ""
	}
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.Plugin)
		b.WriteByte(0)
		b.WriteString(p.Path)
		b.WriteByte(0)
		b.Write(p.Data)
		b.WriteByte(0)
	}
	return b.String()
}

// pluginFile parses one plugin's settings.json as a layer of the plugin
// base: only the keys of PluginBaseKeys stay.
func pluginFile(p PluginSettings) *File {
	path := p.Path
	if path == "" {
		path = "plugin " + p.Plugin + " (settings.json)"
	}
	f := Parse(ScopePlugin, path, p.Data)
	if f.Rejected || f.Tree == nil {
		return f
	}
	kept := map[string]any{}
	var dropped []string
	for k, v := range f.Tree {
		ok := false
		for _, name := range PluginBaseKeys {
			ok = ok || k == name
		}
		if ok {
			kept[k] = v
		} else {
			dropped = append(dropped, k)
		}
	}
	if len(dropped) == 0 {
		return f
	}
	sort.Strings(dropped)
	data, err := json.Marshal(kept)
	if err != nil {
		return f
	}
	g := Parse(ScopePlugin, path, data)
	g.Diagnostics = append(f.Diagnostics, g.Diagnostics...)
	who := "A plugin"
	if p.Plugin != "" {
		who = "Plugin " + p.Plugin
	}
	g.Diagnostics = append(g.Diagnostics, Diagnostic{
		Scope: ScopePlugin, File: path, Severity: SeverityWarning, Kind: KindNote, StatusOnly: true,
		Message: who + " sets " + strings.Join(dropped, ", ") + " in its settings.json: a plugin's settings may set only " +
			strings.Join(PluginBaseKeys, " and ") + ", so the rest was ignored.",
	})
	return g
}

// pluginFiles returns the layers of the plugin base, highest first (the
// order of Snapshot.Files).
func pluginFiles(ps []PluginSettings) []FileInfo {
	out := make([]FileInfo, 0, len(ps))
	for i := len(ps) - 1; i >= 0; i-- {
		fi := FileInfo{File: pluginFile(ps[i]), Loaded: true}
		if fi.Rejected {
			fi.Loaded, fi.Skipped = false, SkippedInvalid
		}
		out = append(out, fi)
	}
	return out
}
