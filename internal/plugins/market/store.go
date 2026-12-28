package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/plugins"
)

// Scopes of an install and of a settings declaration.
const (
	ScopeUser    = "user"
	ScopeProject = "project"
	ScopeLocal   = "local"
	ScopeManaged = "managed"
)

// ValidScope reports a scope a command may write.
func ValidScope(s string) bool { return s == ScopeUser || s == ScopeProject || s == ScopeLocal }

// Settings keys.
const (
	KeyEnabledPlugins = "enabledPlugins"
	KeyExtraKnown     = "extraKnownMarketplaces"
	// keyExtraKnownAlias is read exactly as KeyExtraKnown.
	keyExtraKnownAlias  = "additionalMarketplaces"
	KeyStrictKnown      = "strictKnownMarketplaces"
	KeyBlocked          = "blockedMarketplaces"
	keyStrictKnownAlias = "allowedMarketplaces"
)

// Settings is the access to the settings files the operations need. It
// is bound to one project folder (the project and local scopes).
type Settings interface {
	// Record returns the entries of a record key (enabledPlugins,
	// extraKnownMarketplaces) as one scope's file has them.
	Record(scope, key string) map[string]json.RawMessage
	// SetEntry writes one entry of a record key in a scope's file; a nil
	// value removes it.
	SetEntry(scope, key, entry string, value any) error
	// ManagedList returns a managed-only list key
	// (strictKnownMarketplaces, blockedMarketplaces) and whether the
	// managed settings set it.
	ManagedList(key string) ([]json.RawMessage, bool)
}

// Known is one entry of known_marketplaces.json.
type Known struct {
	Source          Source `json:"source"`
	InstallLocation string `json:"installLocation"`
	LastUpdated     string `json:"lastUpdated"`
	// AutoUpdate refreshes the marketplace and its plugins at start-up
	// (off unless set; Claude Code turns it on only for its own
	// marketplaces, which sxh does not add). See autoupdate.go.
	AutoUpdate *bool `json:"autoUpdate,omitempty"`
}

// Install is one record of installed_plugins.json: a plugin installed
// in one scope.
type Install struct {
	Scope        string `json:"scope"`
	InstallPath  string `json:"installPath"`
	Version      string `json:"version"`
	InstalledAt  string `json:"installedAt"`
	LastUpdated  string `json:"lastUpdated"`
	GitCommitSha string `json:"gitCommitSha,omitempty"`
	// ProjectPath is the project of a project or local install.
	ProjectPath string `json:"projectPath,omitempty"`
	// AutoInstalled marks a plugin installed as another plugin's
	// dependency; `plugin prune` removes it once nothing needs it.
	// Claude Code 2.1.358 writes it as "auto" (live); the earlier
	// "autoInstalled" of sxh is still read.
	AutoInstalled bool `json:"auto,omitempty"`
}

// UnmarshalJSON also reads the "autoInstalled" member sxh wrote before.
func (in *Install) UnmarshalJSON(b []byte) error {
	type plain Install
	var v struct {
		plain
		Legacy bool `json:"autoInstalled"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*in = Install(v.plain)
	in.AutoInstalled = in.AutoInstalled || v.Legacy
	return nil
}

// installedFile is installed_plugins.json (version 2).
type installedFile struct {
	Version int                  `json:"version"`
	Plugins map[string][]Install `json:"plugins"`
}

// Market runs the marketplace and plugin operations over one plugins
// directory (<user dir>/plugins).
type Market struct {
	// Dir is the plugins directory.
	Dir string
	// Settings reads and writes the settings files.
	Settings Settings
	// Project is the project folder of project and local installs.
	Project string
	// Now is the clock (time.Now when nil).
	Now func() time.Time
	// Fetch fetches git repositories and URLs (the git binary and HTTP
	// when nil).
	Fetch Fetcher
	// SSHConfigured reports whether SSH to GitHub authenticates (the
	// `ssh -T git@github.com` check when nil): it picks the first
	// transport of a GitHub marketplace clone (github.go).
	SSHConfigured func(ctx context.Context) bool
	// Progress, when set, receives Claude Code's progress lines of a
	// marketplace fetch ("Cloning via SSH: …").
	Progress func(text string)
	// Secrets is the credential store of the plugins' sensitive options
	// (nil: the saved secrets are left alone). Uninstalling a plugin and
	// removing its marketplace delete its saved options and secrets.
	Secrets plugins.SecretStore
	// Unloaded are the ids this load serves as off whatever settings
	// say: both ids of a redirect whose new id could not be fetched
	// (redirects.go).
	Unloaded map[string]bool
	// ManagedHooksOnly is set for a session where only managed plugins'
	// hooks may run (allowManagedHooksOnly, safe mode, bare mode, a
	// disableAllHooks set outside the managed settings): there a
	// redirected plugin that managed enabledPlugins enables keeps its
	// old id (redirects.go, Stays).
	ManagedHooksOnly bool
}

// Options is the store of the plugins' saved options (nil without
// settings).
func (m *Market) Options() *plugins.OptionStore {
	if m.Settings == nil {
		return nil
	}
	return &plugins.OptionStore{Settings: m.Settings, Secrets: m.Secrets}
}

// deleteOptions removes a plugin's saved options and secrets; false
// when some may be left.
func (m *Market) deleteOptions(id string) bool {
	if o := m.Options(); o != nil {
		return o.Delete(context.Background(), id) == nil
	}
	return true
}

func (m *Market) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Market) stamp() string { return m.now().UTC().Format("2006-01-02T15:04:05.000Z") }

// Paths of the plugins directory.
func (m *Market) knownPath() string       { return filepath.Join(m.Dir, "known_marketplaces.json") }
func (m *Market) installedPath() string   { return filepath.Join(m.Dir, "installed_plugins.json") }
func (m *Market) marketplacesDir() string { return filepath.Join(m.Dir, "marketplaces") }
func (m *Market) cacheDir() string        { return filepath.Join(m.Dir, "cache") }

// DataDir is a plugin's persistent data directory
// (${CLAUDE_PLUGIN_DATA}): plugins/data/<id>, the id with every
// character outside [A-Za-z0-9_-] as "-".
func (m *Market) DataDir(id string) string {
	b := []byte(id)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			b[i] = '-'
		}
	}
	return filepath.Join(m.Dir, "data", string(b))
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %v", path, err)
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// KnownMarketplaces reads known_marketplaces.json.
func (m *Market) KnownMarketplaces() (map[string]Known, error) {
	out := map[string]Known{}
	if err := readJSON(m.knownPath(), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// KnownNames lists the marketplace names, sorted.
func KnownNames(known map[string]Known) []string {
	names := make([]string, 0, len(known))
	for n := range known {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (m *Market) saveKnown(known map[string]Known) error { return writeJSON(m.knownPath(), known) }

// Installed reads installed_plugins.json: the installs by plugin id.
func (m *Market) Installed() (map[string][]Install, error) {
	f := installedFile{Version: 2, Plugins: map[string][]Install{}}
	if err := readJSON(m.installedPath(), &f); err != nil {
		return nil, err
	}
	if f.Plugins == nil {
		f.Plugins = map[string][]Install{}
	}
	return f.Plugins, nil
}

func (m *Market) saveInstalled(p map[string][]Install) error {
	return writeJSON(m.installedPath(), installedFile{Version: 2, Plugins: p})
}

// SplitID splits "name@marketplace" ("" marketplace for a bare name).
func SplitID(id string) (name, marketplace string) {
	if i := strings.LastIndex(id, "@"); i > 0 {
		return id[:i], id[i+1:]
	}
	return id, ""
}

// boolEntry reads an enabledPlugins entry: true, or a list (Claude
// Code's older form, which also turns the plugin on).
func boolEntry(raw json.RawMessage) (value, ok bool) {
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b, true
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return true, true
	}
	return false, false
}

// enabledIn reports the enabledPlugins entry of an id in one scope.
func (m *Market) enabledIn(scope, id string) (value, set bool) {
	if m.Settings == nil {
		return false, false
	}
	raw, ok := m.Settings.Record(scope, KeyEnabledPlugins)[id]
	if !ok {
		return false, false
	}
	return boolEntry(raw)
}

// SkillsDir is the marketplace name of the plugins loaded from a skills
// directory: they are on unless settings turn them off.
const SkillsDir = "skills-dir"

// Enabled reports whether settings turn a plugin on for the project:
// the managed settings first, then local, project and user (Claude
// Code's precedence). A plugin no settings name is off, except one of
// a skills directory.
func (m *Market) Enabled(id string) bool {
	if m.Unloaded[id] && !m.stays(id) {
		return false
	}
	// A redirected id follows the managed pluginRedirects (redirects.go).
	if v, decided := m.redirectedEnabled(id); decided {
		return v
	}
	for _, scope := range []string{ScopeManaged, ScopeLocal, ScopeProject, ScopeUser} {
		if v, set := m.enabledIn(scope, id); set {
			return v
		}
	}
	_, mk := SplitID(id)
	return mk == SkillsDir || mk == plugins.BuiltinMarketplace
}

// ManagedEnabled reports whether managed enabledPlugins sets an id to
// true: a managed plugin, whose hooks run where only managed hooks may
// (allowManagedHooksOnly, a disableAllHooks set outside the managed
// settings, --bare) and which loads in safe mode (Claude Code 2.1.353:
// "only hooks from managed settings and from plugins that managed
// settings enable run"; "Safe mode: a person's installed plugins are
// disabled […]; built-in plugins and the organization's managed plugins
// load regardless").
func (m *Market) ManagedEnabled(id string) bool {
	v, set := m.enabledIn(ScopeManaged, id)
	return set && v
}

// ProjectEnabled reports whether the project's shared settings
// (settings.json, not settings.local.json) turn the plugin on: `plugin
// list --json`'s "projectEnabled" (Claude Code 2.1.353, measured).
func (m *Market) ProjectEnabled(id string) bool {
	v, set := m.enabledIn(ScopeProject, id)
	return set && v
}

// applies reports whether an install record counts in the project.
func (m *Market) applies(in Install) bool {
	if in.Scope == ScopeUser || in.Scope == ScopeManaged {
		return true
	}
	return in.ProjectPath != "" && m.Project != "" && filepath.Clean(in.ProjectPath) == filepath.Clean(m.Project)
}
