package plugins

// Hooks modules (Claude Code's mods): a plugin whose hooks/hooks.json
// lists one code file under "modules" runs that file in the mod host
// (internal/mods/host). This file finds them in every plugin source.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
)

// Module sources: where a hooks module was found.
const (
	ModuleInstalled = "installed"  // marketplace or user/project plugins
	ModulePluginDir = "plugin-dir" // --plugin-dir, CLAUDE_CODE_PLUGIN_DIRS
	ModuleDevMods   = "dev-mods"   // <config>/dev-mods/<session-id>/<mod>
	ModuleSkillsDir = "skills-dir" // <config>/skills/<name>, <project>/.claude/skills/<name>
	ModuleBuiltin   = "builtin"
)

// InlineMarketplace is the marketplace of a --plugin-dir or dev-mods
// plugin: its id is "<name>@inline".
const InlineMarketplace = "inline"

// ModuleRef is one hooks module to load.
type ModuleRef struct {
	Plugin  *Plugin
	Name    string
	ID      string // "<name>@inline", "<name>@skills-dir", "<name>@<marketplace>"
	Version string
	Root    string // the plugin folder
	Module  string // absolute path of the module file
	Source  string // Module* above
	// HotReload: the folder is watched and the transcript draws load
	// rows (interactive --plugin-dir, dev-mods, skills folders).
	HotReload bool
}

// HooksModule returns the absolute path of the module p's hooks.json
// lists, "" when it lists none. Exactly one path, relative to
// hooks.json, inside the plugin, with a code suffix.
func HooksModule(p *Plugin) (string, error) {
	var raw []byte
	base := filepath.Join(p.Dir, "hooks")
	h := strings.TrimSpace(string(p.Manifest.Hooks))
	switch {
	case strings.HasPrefix(h, "{"):
		raw, base = []byte(h), p.Dir
	case strings.HasPrefix(h, `"`):
		var rel string
		_ = json.Unmarshal(p.Manifest.Hooks, &rel)
		abs, err := confine(p.Dir, rel)
		if err != nil {
			return "", err
		}
		raw, err = os.ReadFile(abs)
		if err != nil {
			return "", nil
		}
		base = filepath.Dir(abs)
	default:
		b, err := os.ReadFile(filepath.Join(base, "hooks.json"))
		if err != nil {
			return "", nil
		}
		raw = b
	}
	var doc struct {
		Modules json.RawMessage `json:"modules"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Modules) == 0 || string(doc.Modules) == "null" {
		return "", nil
	}
	var list []string
	if err := json.Unmarshal(doc.Modules, &list); err != nil {
		return "", errors.New(`hooks.json "modules" is a list of one path`)
	}
	if len(list) != 1 {
		return "", fmt.Errorf(`hooks.json "modules" lists %d paths; a plugin has one hooks module`, len(list))
	}
	rel := list[0]
	if filepath.IsAbs(rel) || strings.Contains(rel, `\`) {
		return "", fmt.Errorf("the hooks module %q is a path relative to hooks.json", rel)
	}
	abs := filepath.Clean(filepath.Join(base, rel))
	if r, err := filepath.Rel(p.Dir, abs); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("the hooks module %q is outside the plugin's folder", rel)
	}
	switch filepath.Ext(abs) {
	case ".ts", ".tsx", ".jsx", ".js", ".mjs", ".cjs", ".mts", ".cts":
	default:
		return "", fmt.Errorf("the hooks module %q is not a code file (.ts .tsx .jsx .js .mjs .cjs .mts .cts)", rel)
	}
	if st, err := os.Stat(abs); err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("the hooks module %q does not exist", rel)
	}
	return abs, nil
}

// ModuleRefs lists the hooks modules of plugins from one source.
// Plugins without a module are skipped; a broken "modules" entry is a
// problem.
func ModuleRefs(list []*Plugin, source string, hotReload bool) ([]ModuleRef, []Problem) {
	var out []ModuleRef
	var probs []Problem
	for _, p := range list {
		mod, err := HooksModule(p)
		if err != nil {
			probs = append(probs, Problem{Path: p.Dir, Message: p.Name + ": hooks module did not load: " + err.Error()})
			continue
		}
		if mod == "" {
			continue
		}
		id := p.ID()
		switch source {
		case ModulePluginDir, ModuleDevMods:
			id = p.Name + "@" + InlineMarketplace
		case ModuleSkillsDir:
			id = p.Name + "@" + SkillsDirMarketplace
		case ModuleBuiltin:
			id = p.Name + "@builtin"
		default:
			if p.Marketplace == "" {
				id = p.Name + "@" + InlineMarketplace
			}
		}
		out = append(out, ModuleRef{Plugin: p, Name: p.Name, ID: id, Version: p.Version, Root: p.Dir, Module: mod, Source: source, HotReload: hotReload})
	}
	return out, probs
}

// pluginMarkers are the entries whose presence at a folder's top marks it
// as one plugin (Claude Code 2.1.339, observed live: "--plugin-dir <d>
// is one plugin: <entry> at its top marks it"); a file or a folder of
// that name counts. A root plugin.json, settings.json or bin/ does not.
var pluginMarkers = []string{".claude-plugin", "hooks", "skills", "commands", "agents", "output-styles", "monitors", "themes", ".mcp.json", ".lsp.json"}

// PluginFolderMarker names what at dir's top marks it as one plugin
// ("" when nothing does: a --plugin-dir is then a folder of plugins and
// each child loads). A .claude-plugin folder holding a marketplace.json
// and no plugin.json lists plugins and does not mark the folder.
func PluginFolderMarker(dir string) string {
	for _, m := range pluginMarkers {
		if _, err := os.Stat(filepath.Join(dir, m)); err != nil {
			continue
		}
		if m == ".claude-plugin" {
			cp := filepath.Join(dir, m)
			_, mkErr := os.Stat(filepath.Join(cp, "marketplace.json"))
			_, plErr := os.Stat(filepath.Join(cp, ManifestName))
			if mkErr == nil && plErr != nil {
				continue
			}
		}
		return m
	}
	return ""
}

// IsPluginFolder reports whether something at dir's top marks it as one
// plugin (PluginFolderMarker).
func IsPluginFolder(dir string) bool { return PluginFolderMarker(dir) != "" }

// PluginDirPlugins loads a --plugin-dir: one plugin, or a folder of
// plugins.
func PluginDirPlugins(dir, scope string) ([]*Plugin, []Problem) {
	if IsPluginFolder(dir) {
		p, err := Load(dir, scope)
		if err != nil {
			return nil, []Problem{{Path: dir, Message: err.Error()}}
		}
		return []*Plugin{p}, nil
	}
	return Discover(dir, scope)
}

// DevModsDir is the session's dev-mods folder:
// <config>/dev-mods/<session-id>.
func DevModsDir(configDir, sessionID string) string {
	if configDir == "" || sessionID == "" {
		return ""
	}
	return filepath.Join(configDir, "dev-mods", sessionID)
}

// DevMods loads the mods of a session's dev-mods folder.
func DevMods(configDir, sessionID string) ([]ModuleRef, []Problem) {
	dir := DevModsDir(configDir, sessionID)
	if dir == "" {
		return nil, nil
	}
	list, probs := Discover(dir, "session")
	refs, more := ModuleRefs(list, ModuleDevMods, true)
	return refs, append(probs, more...)
}

// EnvPluginDirs reads CLAUDE_CODE_PLUGIN_DIRS (SXH_PLUGIN_DIRS): a path
// list ("~" allowed) from the process environment, or from the env of
// the user's settings (never project settings), each as --plugin-dir.
func EnvPluginDirs(userSettingsEnv map[string]string) []string {
	v, ok := envx.Lookup("CLAUDE_CODE_PLUGIN_DIRS")
	if !ok && userSettingsEnv != nil {
		v, _ = envx.Aliased(envx.Map(userSettingsEnv))("CLAUDE_CODE_PLUGIN_DIRS")
	}
	var out []string
	for _, d := range filepath.SplitList(v) {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if d == "~" || strings.HasPrefix(d, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				d = filepath.Join(home, strings.TrimPrefix(d, "~"))
			}
		}
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		out = append(out, d)
	}
	return out
}

// PluginDirWatch reports CLAUDE_CODE_PLUGIN_DIR_WATCH=1: long-lived
// headless sessions watch their --plugin-dir folders.
func PluginDirWatch() bool {
	v := strings.TrimSpace(envx.Get("CLAUDE_CODE_PLUGIN_DIR_WATCH"))
	return v == "1" || strings.EqualFold(v, "true")
}

// ModuleTier is the tier of a plugin id under the managed settings
// prependPlugins and appendPlugins (entries are names or ids); "user"
// otherwise.
func ModuleTier(ref ModuleRef, prepend, appendList []string) string {
	in := func(list []string) bool {
		for _, e := range list {
			if e == ref.ID || e == ref.Name {
				return true
			}
		}
		return false
	}
	switch {
	case ref.Source == ModuleBuiltin:
		return "builtin"
	case in(prepend):
		return "prepend"
	case in(appendList):
		return "append"
	}
	return "user"
}

// withoutModules drops the "modules" key from a hooks.json, so that the
// classic hooks parser does not read it as an event.
func withoutModules(b []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return b
	}
	if _, ok := m["modules"]; !ok {
		return b
	}
	delete(m, "modules")
	out, err := json.Marshal(m)
	if err != nil {
		return b
	}
	return out
}

// userConfigField is one field of plugin.json userConfig.
type userConfigField struct {
	Type     string          `json:"type"`
	Title    string          `json:"title"`
	Required bool            `json:"required"`
	Default  json.RawMessage `json:"default"`
	Multiple bool            `json:"multiple"`
	Min      *float64        `json:"min"`
	Max      *float64        `json:"max"`
}

// ModuleOptions is the options a mod's register receives: the values
// of its plugin.json userConfig fields (settings pluginConfigs[<plugin>]
// .options), defaults filled in. A value that does not fit, or a
// required field without one, refuses the load:
// "options do not fit plugin.json userConfig: <why>".
func ModuleOptions(p *Plugin, values map[string]any) (map[string]any, error) {
	out := map[string]any{}
	raw, err := os.ReadFile(p.ManifestPath)
	if err != nil {
		return out, nil
	}
	var m struct {
		UserConfig map[string]userConfigField `json:"userConfig"`
	}
	if json.Unmarshal(raw, &m) != nil || len(m.UserConfig) == 0 {
		return out, nil
	}
	keys := make([]string, 0, len(m.UserConfig))
	for k := range m.UserConfig {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Claude Code 2.1.339's words (observed live): "<Title> must be a
	// number (settings.json pluginConfigs["<name>" or "<id>"].options)".
	id := p.ID()
	if p.Marketplace == "" {
		id = p.Name + "@" + InlineMarketplace // a --plugin-dir or dev-mods plugin
	}
	where := fmt.Sprintf("settings.json pluginConfigs[%q or %q].options", p.Name, id)
	for _, k := range keys {
		f := m.UserConfig[k]
		title := f.Title
		if title == "" {
			title = k
		}
		bad := func(format string, a ...any) error {
			return fmt.Errorf("options do not fit plugin.json userConfig: %s "+format+" (%s)", append(append([]any{title}, a...), where)...)
		}
		v, ok := values[k]
		if !ok && len(f.Default) > 0 {
			_ = json.Unmarshal(f.Default, &v)
			ok = v != nil
		}
		if !ok || v == nil {
			if f.Required {
				return nil, bad("is required but not provided")
			}
			continue
		}
		check := func(x any) error {
			switch f.Type {
			case "number":
				n, isNum := x.(float64)
				if !isNum {
					return bad("must be a number")
				}
				if f.Min != nil && n < *f.Min {
					return bad("must be at least %s", strconv.FormatFloat(*f.Min, 'g', -1, 64))
				}
				if f.Max != nil && n > *f.Max {
					return bad("must be at most %s", strconv.FormatFloat(*f.Max, 'g', -1, 64))
				}
			case "boolean":
				if _, isBool := x.(bool); !isBool {
					return bad("must be a boolean")
				}
			case "directory", "file":
				if _, isStr := x.(string); !isStr {
					return bad("must be a path string")
				}
			case "string", "":
				if _, isStr := x.(string); !isStr {
					return bad("must be a string")
				}
			}
			return nil
		}
		if list, isList := v.([]any); isList && f.Multiple {
			for _, x := range list {
				if err := check(x); err != nil {
					return nil, err
				}
			}
		} else if err := check(v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}
