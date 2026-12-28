package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// The daemon's configuration comes from settings files, the same files
// (and the same precedence and merge rules) Claude Code uses for its
// settings, with sxh's names:
//
//	managed  /etc/sxh/managed-settings.json, then managed-settings.d/*.json
//	flag     sxh-daemon --settings <file-or-json>, or $SXH_DAEMON_SETTINGS
//	user     ~/.sxh/settings.json   ($SXH_CONFIG_DIR/settings.json)
//
// The project and local files (<project>/.sxh/settings.json,
// settings.local.json) belong to one workspace; the daemon serves every
// workspace of the user, so it reads them per session
// (internal/settings) and takes none of its own configuration from them.
//
// Keys the daemon reads from these sources:
//
//	providers  model providers by name (sxh's extension; providersettings.go)
//	model      the default model: "provider/model", an alias or a model id
//	sandbox    the shell sandbox, with Claude Code's key names
//	daemon     everything that exists because sxh has a daemon: transports,
//	           storage, workers, limits (the sections of Config, camelCase)
//
// Every other key of a settings file (permissions, env, hooks, ...) is
// read per session by internal/settings. The user's MCP servers are the
// "mcpServers" of the global state file, ~/.sxh.json, as Claude Code
// keeps them in ~/.claude.json.

// Settings source labels.
const (
	SourceUser    = "user"
	SourceFlag    = "flag"
	SourceManaged = "managed"
)

// SettingsFile is the name of a settings file.
const SettingsFile = sxhhome.SettingsFile

// Environment variables that name the settings files.
const (
	// EnvSettings names the flag-level settings of the daemon (a file
	// path or a JSON object), as sxh-daemon --settings.
	EnvSettings = "SXH_DAEMON_SETTINGS"
	// EnvFormerConfig named config.json up to 0.1.27. It is refused, so a
	// script that still sets it fails instead of running a daemon with
	// defaults.
	EnvFormerConfig = "SXH_CONFIG"
	// EnvUserFile and EnvManagedFile replace the user and managed files
	// (the managed one only under "go test"), as in internal/settings.
	EnvUserFile    = "SXH_SETTINGS_USER_FILE"
	EnvManagedFile = "SXH_SETTINGS_MANAGED_FILE"
)

// Source is one settings document the daemon configuration is built
// from.
type Source struct {
	// Label is SourceUser, SourceFlag or SourceManaged.
	Label string
	// Path is the file ("" for an inline --settings value).
	Path string
	// Doc is the settings object.
	Doc json.RawMessage
	// PolicyHelper marks the output of a managed policy helper.
	PolicyHelper bool
}

func (s Source) name() string {
	if s.Path != "" {
		return s.Path
	}
	return "--settings"
}

// UserSettingsPath is the user settings file: ~/.sxh/settings.json
// ($SXH_CONFIG_DIR/settings.json), or the file $SXH_SETTINGS_USER_FILE
// names. Under "go test" it is "" unless one of the two variables is
// set, so tests never read the developer's own settings.
func UserSettingsPath() string {
	if f := os.Getenv(EnvUserFile); f != "" && filepath.IsAbs(f) {
		return f
	}
	if testing.Testing() && !sxhhome.Overridden() {
		return ""
	}
	if d := sxhhome.Dir(); d != "" {
		return filepath.Join(d, SettingsFile)
	}
	return ""
}

// ManagedSettingsPath is the managed policy file of this operating
// system, or the one CLAUDE_CODE_MANAGED_SETTINGS_PATH (or
// SXH_MANAGED_SETTINGS_PATH) names (ManagedSettingsOverride). Under
// "go test" $SXH_SETTINGS_MANAGED_FILE wins, and with neither variable
// there is no managed file ("").
func ManagedSettingsPath() string {
	if testing.Testing() {
		if f := os.Getenv(EnvManagedFile); f != "" && filepath.IsAbs(f) {
			return f
		}
	}
	if f, _, ok := ManagedSettingsOverride(); ok {
		return f
	}
	if testing.Testing() {
		return ""
	}
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/sxh/managed-settings.json"
	}
	return "/etc/sxh/managed-settings.json"
}

// EnvManagedSettingsPath names the folder of the managed settings in
// place of the machine's policy folder (Claude Code's
// CLAUDE_CODE_MANAGED_SETTINGS_PATH; SXH_MANAGED_SETTINGS_PATH is its
// alias).
//
// Trust model: managed settings override every other scope, so the
// variable is read only from the environment of the process itself (the
// daemon's, or the sxh command's for what it reads on its own), which
// only the user who starts it controls. A settings file's "env" never
// sets it (it is not a network variable, netx.SettingsEnvKeys), a
// client's launch environment never carries it (shellenv refuses it),
// and no session-level layer is consulted. Whoever sets the daemon's
// environment can already change what the daemon runs, so the variable
// grants nothing new; it keeps project files, the model and other
// clients from moving the policy.
const EnvManagedSettingsPath = "CLAUDE_CODE_MANAGED_SETTINGS_PATH"

// ManagedSettingsOverride resolves EnvManagedSettingsPath: the managed
// settings file and the folder that holds it (and managed-settings.d,
// managed-mcp.json, .claude/skills, .claude/agents). The value is a
// folder, or a file whose name ends in .json; a relative path is
// ignored. ok is false when the variable is unset or ignored.
func ManagedSettingsOverride() (file, dir string, ok bool) {
	v := strings.TrimSpace(envx.Get(EnvManagedSettingsPath))
	if v == "" || !filepath.IsAbs(v) {
		return "", "", false
	}
	v = filepath.Clean(v)
	if st, err := os.Stat(v); (err == nil && st.Mode().IsRegular()) || (err != nil && strings.HasSuffix(v, ".json")) {
		return v, filepath.Dir(v), true
	}
	return filepath.Join(v, "managed-settings.json"), v, true
}

// ManagedDropIns lists the drop-in files beside the managed file
// (managed-settings.d/*.json), sorted by name: later files win, as in
// Claude Code.
func ManagedDropIns(managed string) []string {
	if managed == "" {
		return nil
	}
	dir := strings.TrimSuffix(managed, ".json") + ".d"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		out = append(out, filepath.Join(dir, e.Name()))
	}
	sort.Strings(out)
	return out
}

// FormerConfigPath is where config.json was (~/.sxh/config.json). It is
// only looked at to tell the user that it is not read (FormerConfigNote).
func FormerConfigPath() string {
	if d := sxhhome.Dir(); d != "" {
		return filepath.Join(d, sxhhome.ConfigFile)
	}
	return ""
}

// FormerConfigNote is the warning for a config.json that still sits in
// the user's directory ("" when there is none).
func FormerConfigNote() string {
	p := FormerConfigPath()
	if p == "" {
		return ""
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return ""
	}
	return fmt.Sprintf("%s is not read any more: write its settings into %s (%s)", p, DefaultPath(), formerGuide)
}

// FlagSettings resolves the flag-level settings: the explicit value (a
// --settings argument: a file path or a JSON object), else
// $SXH_DAEMON_SETTINGS. "" means none.
func FlagSettings(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return os.Getenv(EnvSettings)
}

// readSource reads one settings file. A missing file is (nil, nil)
// unless required.
func readSource(label, path string, required bool) (*Source, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && !required {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	return parseSource(label, path, raw)
}

// parseSource turns the bytes of a settings file (or an inline value)
// into a Source.
func parseSource(label, path string, raw []byte) (*Source, error) {
	src := &Source{Label: label, Path: path}
	raw = bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	if len(raw) == 0 {
		src.Doc = json.RawMessage("{}")
		return src, nil
	}
	if _, _, err := orderedObject(raw); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", src.name(), describeJSONError(raw, err))
	}
	src.Doc = raw
	return src, nil
}

// describeJSONError adds the line and column to a JSON syntax error.
func describeJSONError(data []byte, err error) error {
	var se *json.SyntaxError
	if errors.As(err, &se) {
		line, col := 1, 1
		for _, c := range data[:min(int(se.Offset), len(data))] {
			if c == '\n' {
				line++
				col = 1
			} else {
				col++
			}
		}
		return fmt.Errorf("line %d, column %d: %s", line, col, se.Error())
	}
	return err
}

// RuntimeSources lists the settings documents the daemon configuration
// is built from, lowest precedence first: the user file, the flag
// settings, the managed file and its drop-ins. flag is a file path or a
// JSON object ("" = none); a flag file that does not exist is an error.
func RuntimeSources(flag string) ([]Source, error) {
	if v := os.Getenv(EnvFormerConfig); v != "" {
		return nil, fmt.Errorf("config: $%s is set, but config.json is no longer read: name a settings file with $%s or --settings (%s)", EnvFormerConfig, EnvSettings, formerGuide)
	}
	var out []Source
	add := func(s *Source, err error) error {
		if err != nil {
			return err
		}
		if s != nil {
			out = append(out, *s)
		}
		return nil
	}
	if p := UserSettingsPath(); p != "" {
		if err := add(readSource(SourceUser, p, false)); err != nil {
			return nil, err
		}
	}
	if flag = strings.TrimSpace(flag); flag != "" {
		if strings.HasPrefix(flag, "{") {
			if err := add(parseSource(SourceFlag, "", []byte(flag))); err != nil {
				return nil, err
			}
		} else if err := add(readSource(SourceFlag, flag, true)); err != nil {
			return nil, err
		}
	}
	if p := ManagedSettingsPath(); p != "" {
		first := len(out)
		if err := add(readSource(SourceManaged, p, false)); err != nil {
			return nil, err
		}
		for _, d := range ManagedDropIns(p) {
			if err := add(readSource(SourceManaged, d, false)); err != nil {
				return nil, err
			}
		}
		var err error
		if out, err = applyPolicyHelper(out, first); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// applyPolicyHelper runs the policy helpers the managed sources
// (out[first:]) name: their output replaces those sources, or is merged
// over them. A helper that must succeed and failed is an error: the
// daemon does not start.
func applyPolicyHelper(out []Source, first int) ([]Source, error) {
	doc := map[string]any{}
	for _, s := range out[first:] {
		var m map[string]any
		if json.Unmarshal(s.Doc, &m) != nil {
			continue
		}
		for _, k := range []string{"policyHelper", "policyHelpers"} {
			if v, ok := m[k]; ok {
				doc[k] = v
			}
		}
	}
	res := ManagedPolicy(doc)
	if res.Refused {
		return nil, errors.New(res.Notice)
	}
	if res.Settings == nil {
		return out, nil
	}
	raw, err := json.Marshal(res.Settings)
	if err != nil {
		return out, nil
	}
	helper := Source{Label: SourceManaged, Path: res.From, Doc: raw, PolicyHelper: true}
	if !res.Merge {
		out = out[:first]
	}
	return append(out, helper), nil
}

// daemonOnlyTop are the top-level keys a settings document may hold for
// the daemon, besides the per-session keys of internal/settings.
const (
	KeyDaemon       = "daemon"
	KeyProviders    = "providers"
	KeyModel        = "model"
	KeySandbox      = "sandbox"
	KeyMCP          = "mcpServers"
	KeyAPIKeyHelper = "apiKeyHelper"
	// KeyProxyAuthHelper is Claude Code's proxyAuthHelper: the command
	// that prints the proxy's Proxy-Authorization value (netx).
	KeyProxyAuthHelper = "proxyAuthHelper"
	// KeyCustomHeadersHelper is Claude Code 2.1.341's customHeadersHelper.
	KeyCustomHeadersHelper = "customHeadersHelper"
)

// movedOut names the sections of Config that are not written under
// "daemon" in a settings file, with the place they have instead.
var movedOut = map[string]string{
	"providers": `"providers" is a top-level key of the settings file (and "model" names the default)`,
	"hooks":     `"hooks" is a top-level key of the settings file`,
	"sandbox":   `"sandbox" is a top-level key of the settings file`,
}

// applySources checks every source on its own (so an error names its
// file) and applies their merge to cfg.
func applySources(cfg *Config, sources []Source) error {
	var merged, system json.RawMessage
	for i, s := range sources {
		if s.Label == SourceManaged {
			// An invalid value of the managed "sandbox" object takes
			// its restrictive reading instead of stopping the daemon
			// (sandboxrepair.go); sxh doctor and /status list it.
			var repairs []SandboxRepair
			s.Doc, repairs = repairManagedDoc(s.Doc)
			sources[i].Doc = s.Doc
			for _, r := range repairs {
				cfg.SandboxRepairs = append(cfg.SandboxRepairs, SandboxRepair{Path: s.name() + " (" + r.Path + ")", Message: r.Message})
			}
		}
		s.Doc = repairAskDoc(s.Doc)
		sources[i].Doc = s.Doc
		probe := Default()
		probe.Providers = Providers{Registry: map[string]ProviderConfig{}}
		if err := applyDocument(&probe, s.Doc, true); err != nil {
			return fmt.Errorf("config: %s: %w", s.name(), err)
		}
		merged = MergeJSON(merged, s.Doc)
		if s.Label == SourceFlag {
			if err := applySystemDocument(&probe, s.Doc); err != nil {
				return fmt.Errorf("config: %s: %w", s.name(), err)
			}
			system = MergeJSON(system, s.Doc)
		}
		cfg.Sources = append(cfg.Sources, SourceInfo{Label: s.Label, Path: s.Path})
	}
	cfg.ProcessWrapper = processWrapperOf(sources)
	cfg.GatewaySignIn = GatewaySignInFrom(sources)
	if len(merged) > 0 {
		if err := applyDocument(cfg, merged, false); err != nil {
			return fmt.Errorf("config: %w", err)
		}
		// sandbox.bwrapPath is "only honored from admin-controlled
		// managed settings" (Claude Code): the value of the user file
		// or of --settings is not the daemon's.
		cfg.Sandbox.BwrapPath = ManagedBwrapPath(sources)
	}
	if len(system) > 0 {
		if err := applySystemDocument(cfg, system); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}
	return nil
}

// applySystemDocument applies the per-session keys of the daemon's own
// flag settings: "hooks" and "permissions.defaultMode" configure the
// daemon itself (Config.Hooks, Config.Permissions.DefaultMode); the
// other keys become the system layer of every session's settings
// (Config.SystemSettings).
func applySystemDocument(cfg *Config, doc json.RawMessage) error {
	keys, top, err := orderedObject(doc)
	if err != nil {
		return err
	}
	rest := newObject()
	for _, k := range keys {
		v := top[k]
		switch k {
		case KeyDaemon, KeyProviders, KeyModel, KeySandbox:
		case "hooks":
			if !isNull(v) {
				if err := decodeInto(v, &cfg.Hooks, "hooks"); err != nil {
					return err
				}
			}
		case "permissions":
			pk, pv, err := orderedObject(v)
			if err != nil {
				return fmt.Errorf("permissions: must be an object")
			}
			perms := newObject()
			for _, name := range pk {
				if name == "defaultMode" {
					if json.Unmarshal(pv[name], &cfg.Permissions.DefaultMode) != nil {
						return fmt.Errorf("permissions.defaultMode: must be a string")
					}
					continue
				}
				perms.set(name, pv[name])
			}
			if len(perms.keys) > 0 {
				rest.set(k, perms.raw())
			}
		default:
			rest.set(k, v)
		}
	}
	cfg.SystemSettings = nil
	if len(rest.keys) > 0 {
		cfg.SystemSettings = rest.raw()
	}
	return nil
}

// applyDocument applies the daemon's keys of one settings object to cfg.
// probe marks a syntax check of a single source: references between
// sources (the default model's provider) are not resolved then.
func applyDocument(cfg *Config, doc json.RawMessage, probe bool) error {
	_, top, err := orderedObject(doc)
	if err != nil {
		return err
	}
	if err := checkFormerKeys(top); err != nil {
		return err
	}
	if raw, ok := top[KeyDaemon]; ok {
		if _, sect, derr := orderedObject(raw); derr == nil {
			for k, why := range movedOut {
				if _, bad := sect[k]; bad {
					return fmt.Errorf("daemon.%s: %s", k, why)
				}
			}
		}
		if err := decodeInto(raw, cfg, KeyDaemon); err != nil {
			return err
		}
	}
	if raw, ok := top[KeySandbox]; ok {
		if err := applySandboxSettings(cfg, raw); err != nil {
			return fmt.Errorf("%w. %s", err, sandboxUnreadable)
		}
	}
	var order []string
	if raw, ok := top[KeyProviders]; ok {
		if order, err = applyProviderSettings(cfg, raw, probe); err != nil {
			return err
		}
	}
	if raw, ok := top[KeyAPIKeyHelper]; ok && !isNull(raw) {
		if json.Unmarshal(raw, &cfg.APIKeyHelper) != nil {
			return fmt.Errorf("apiKeyHelper: must be a string")
		}
	}
	if raw, ok := top[KeyCustomHeadersHelper]; ok && !isNull(raw) {
		if json.Unmarshal(raw, &cfg.CustomHeadersHelper) != nil {
			return fmt.Errorf("customHeadersHelper: must be a string")
		}
	}
	if raw, ok := top[KeyProxyAuthHelper]; ok && !isNull(raw) {
		if json.Unmarshal(raw, &cfg.Network.ProxyAuthHelper) != nil {
			return fmt.Errorf("proxyAuthHelper: must be a string")
		}
	}
	model := ""
	if raw, ok := top[KeyModel]; ok {
		// A model that is not a string is not a model: Claude Code
		// 2.1.358 starts with its default (live, parity run
		// oddsettings/model-number), so the daemon must not refuse to
		// start over it.
		if json.Unmarshal(raw, &model) != nil {
			model = ""
		}
	}
	if !probe {
		if len(order) > 0 {
			cfg.Providers.Order = order
		}
		settleDefaultModel(cfg, strings.TrimSpace(model), order)
	}
	return nil
}

// applyGlobalDocument applies the keys of a global state document
// (~/.sxh.json) the daemon reads: mcpServers, the user's MCP servers.
func applyGlobalDocument(cfg *Config, doc json.RawMessage, source string) error {
	_, top, err := orderedObject(doc)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	raw, ok := top[KeyMCP]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	servers := map[string]MCPServer{}
	if err := decodeInto(raw, &servers, KeyMCP); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if cfg.MCP.Servers == nil {
		cfg.MCP.Servers = map[string]MCPServer{}
	}
	for name, s := range servers {
		cfg.MCP.Servers[name] = s
	}
	return nil
}

// GlobalStatePath is the global state file the daemon reads its user MCP
// servers from: ~/.sxh.json ($SXH_CONFIG_DIR/.sxh.json). Under "go test"
// it is "" unless SXH_CONFIG_DIR is set.
func GlobalStatePath() string {
	if testing.Testing() && !sxhhome.Overridden() {
		return ""
	}
	return sxhhome.GlobalFile()
}

// applyGlobalFile reads the user's MCP servers from the global state
// file. A missing or unreadable file contributes nothing; a file that is
// not JSON is an error.
func applyGlobalFile(cfg *Config) error {
	path := GlobalStatePath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	if _, _, err := orderedObject(raw); err != nil {
		return fmt.Errorf("config: parse %s: %w", path, describeJSONError(raw, err))
	}
	if err := applyGlobalDocument(cfg, raw, path); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

// ManagedBwrapPath is sandbox.bwrapPath of the managed sources: the
// value of the highest one that sets it ("" when none does).
func ManagedBwrapPath(sources []Source) string {
	out := ""
	for _, s := range sources {
		if s.Label != SourceManaged {
			continue
		}
		var doc struct {
			Sandbox struct {
				BwrapPath *string `json:"bwrapPath"`
			} `json:"sandbox"`
		}
		if json.Unmarshal(s.Doc, &doc) == nil && doc.Sandbox.BwrapPath != nil {
			out = *doc.Sandbox.BwrapPath
		}
	}
	return out
}
