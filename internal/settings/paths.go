package settings

import (
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// Paths are the files that do not depend on a workspace.
type Paths struct {
	// User is the user scope file ("" disables the scope).
	User string
	// Managed is the managed policy file ("" disables the scope); its
	// drop-ins are managed-settings.d/*.json beside it.
	Managed string
	// Global is the global state file (~/.sxh.json) whose "env" is the
	// lowest source of env ("" = none).
	Global string
}

// Environment variables that override the scope files.
const (
	// EnvUserFile replaces the user scope file (an absolute path).
	EnvUserFile = "SXH_SETTINGS_USER_FILE"
	// EnvManagedFile replaces the managed scope file. It is honoured
	// only under "go test". Outside tests the managed policy folder is
	// the machine's, or the one CLAUDE_CODE_MANAGED_SETTINGS_PATH names
	// in the process environment (config.EnvManagedSettingsPath, whose
	// comment gives the trust model).
	EnvManagedFile = "SXH_SETTINGS_MANAGED_FILE"
)

// ManagedPath is the managed policy file of this operating system, or
// the one CLAUDE_CODE_MANAGED_SETTINGS_PATH names.
func ManagedPath() string {
	if f, _, ok := config.ManagedSettingsOverride(); ok {
		return f
	}
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/sxh/managed-settings.json"
	}
	return "/etc/sxh/managed-settings.json"
}

// UserConfigDir is sxh's user directory: ~/.sxh, or $SXH_CONFIG_DIR
// ("" when the home directory is unknown).
func UserConfigDir() string { return sxhhome.Dir() }

// ResolvePaths picks the user and managed files. Under "go test" neither
// scope exists unless its environment variable names a file, so tests
// never read the developer's or the machine's real settings.
func ResolvePaths() Paths {
	var p Paths
	if f := os.Getenv(EnvUserFile); f != "" && filepath.IsAbs(f) {
		p.User = f
	} else if !testing.Testing() {
		if d := UserConfigDir(); d != "" {
			p.User = filepath.Join(d, "settings.json")
		}
	}
	if !testing.Testing() || sxhhome.Overridden() {
		p.Global = sxhhome.GlobalFile()
	}
	if testing.Testing() {
		if f := os.Getenv(EnvManagedFile); f != "" && filepath.IsAbs(f) {
			p.Managed = f
		} else if f, _, ok := config.ManagedSettingsOverride(); ok {
			p.Managed = f
		}
	} else {
		p.Managed = ManagedPath()
	}
	return p
}

// Directory and file names of the workspace scopes.
const (
	ProjectDir    = ".sxh"
	ProjectFile   = "settings.json"
	LocalFileName = "settings.local.json"
)

// ProjectPath is the project scope file of a workspace.
func ProjectPath(workspace string) string {
	return filepath.Join(workspace, ProjectDir, ProjectFile)
}

// LocalPath is the local scope file of a workspace.
func LocalPath(workspace string) string {
	return filepath.Join(workspace, ProjectDir, LocalFileName)
}

// ClaudeManagedPath is Claude Code's managed settings file of this
// operating system. It is "" when CLAUDE_CODE_MANAGED_SETTINGS_PATH
// names the policy folder: that folder replaces the machine's, Claude
// Code's included.
func ClaudeManagedPath() string {
	if _, _, ok := config.ManagedSettingsOverride(); ok {
		return ""
	}
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/ClaudeCode/managed-settings.json"
	}
	return "/etc/claude-code/managed-settings.json"
}

// ClaudeUserDir is Claude Code's configuration directory:
// $CLAUDE_CONFIG_DIR when absolute, else ~/.claude ("" when the home
// directory is unknown). SXH_CONFIG_DIR is sxh's own directory
// (sxhhome.Dir), not an alias of it.
func ClaudeUserDir() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir != "" && filepath.IsAbs(dir) {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".claude")
	}
	return ""
}

// Claude Code's project files of a workspace, whose network variables
// apply to the daemon's requests for that workspace's sessions.
const (
	ClaudeProjectDir = ".claude"
)

// ClaudeProjectPath is Claude Code's project settings file of a workspace.
func ClaudeProjectPath(workspace string) string {
	return filepath.Join(workspace, ClaudeProjectDir, "settings.json")
}

// ClaudeLocalPath is Claude Code's local settings file of a workspace.
func ClaudeLocalPath(workspace string) string {
	return filepath.Join(workspace, ClaudeProjectDir, "settings.local.json")
}

// EnvSources are the files whose "env" objects set the daemon's network
// variables at start-up (netx.ApplySettingsEnv), lowest precedence
// first: Claude Code's user file (~/.claude/settings.json, or
// $CLAUDE_CONFIG_DIR/settings.json), sxh's user file, Claude Code's
// managed file, sxh's managed file. Under "go test" only the files named
// by SXH_SETTINGS_USER_FILE and SXH_SETTINGS_MANAGED_FILE are read.
// Project files apply per session (Snapshot.EnvLayers).
func EnvSources() []netx.SettingsEnvSource {
	p := ResolvePaths()
	var out []netx.SettingsEnvSource
	if !testing.Testing() {
		if dir := ClaudeUserDir(); dir != "" {
			out = append(out, netx.SettingsEnvSource{Path: filepath.Join(dir, "settings.json"), Label: "claude-user"})
		}
	}
	out = append(out, netx.SettingsEnvSource{Path: p.User, Label: "user"})
	if !testing.Testing() && ClaudeManagedPath() != "" {
		out = append(out, netx.SettingsEnvSource{Path: ClaudeManagedPath(), Label: "claude-managed"})
	}
	out = append(out, netx.SettingsEnvSource{Path: p.Managed, Label: "managed"})
	return out
}

// EnvLayers are the settings layers of the snapshot's environment for
// the daemon's own requests (netx.Envs.For), lowest precedence first,
// following Claude Code (user < project < local < command line <
// managed policy) with sxh's file above Claude Code's at each level:
//
//	claude-user    ~/.claude/settings.json (network variables only)
//	user           sxh's user file ("env")
//	claude-project <workspace>/.claude/settings.json (network variables only)
//	project        <workspace>/.sxh/settings.json
//	claude-local   <workspace>/.claude/settings.local.json (network variables only)
//	local          <workspace>/.sxh/settings.local.json
//	profile, flag  the session's profile and --settings
//	claude-managed Claude Code's managed file (network variables only)
//	managed        sxh's managed file
//
// A workspace's files count only when its scope loaded (trusted
// workspace, setting sources). Claude Code's user and managed files are
// not read under "go test".
func (s *Snapshot) EnvLayers() []netx.EnvLayer {
	if s == nil {
		return nil
	}
	loaded := map[Scope]bool{}
	for _, f := range s.Files {
		if f.File != nil && f.Loaded {
			loaded[f.Scope] = true
		}
	}
	var byScope map[Scope]any
	if e := s.Entry(KeyEnv); e != nil {
		byScope = e.ByScope
	}
	vals := func(sc Scope) map[string]string {
		m, _ := byScope[sc].(map[string]string)
		return m
	}
	var out []netx.EnvLayer
	add := func(l netx.EnvLayer) {
		if l.Path != "" || len(l.Values) > 0 {
			out = append(out, l)
		}
	}
	if !testing.Testing() && sourceLoads(s.Sources, ScopeUser) {
		if dir := ClaudeUserDir(); dir != "" {
			add(netx.EnvLayer{Label: "claude-user", Path: filepath.Join(dir, "settings.json")})
		}
	}
	add(netx.EnvLayer{Label: string(ScopeUser), Values: vals(ScopeUser)})
	if s.Workspace != "" && loaded[ScopeProject] {
		add(netx.EnvLayer{Label: "claude-project", Path: ClaudeProjectPath(s.Workspace)})
	}
	add(netx.EnvLayer{Label: string(ScopeProject), Values: vals(ScopeProject)})
	if s.Workspace != "" && loaded[ScopeLocal] {
		add(netx.EnvLayer{Label: "claude-local", Path: ClaudeLocalPath(s.Workspace)})
	}
	add(netx.EnvLayer{Label: string(ScopeLocal), Values: vals(ScopeLocal)})
	add(netx.EnvLayer{Label: string(ScopeProfile), Values: vals(ScopeProfile)})
	add(netx.EnvLayer{Label: string(ScopeFlag), Values: vals(ScopeFlag)})
	if !testing.Testing() {
		add(netx.EnvLayer{Label: "claude-managed", Path: ClaudeManagedPath()})
	}
	add(netx.EnvLayer{Label: string(ScopeManaged), Values: vals(ScopeManaged)})
	return out
}

// ManagedDropIns lists the drop-in files of a managed file
// (managed-settings.d/*.json beside it: regular files or links whose name
// ends in .json and does not start with "."), in name order; each is
// merged over the previous one, the base file first, as in Claude Code.
// The daemon's own loader reads the same list (internal/config); this one
// asks the workspace fact cache (PERF-DMN-15), which lists the folder
// again only when one of its entries changed.
func ManagedDropIns(managed string) []string {
	if managed == "" {
		return nil
	}
	dir := strings.TrimSuffix(managed, ".json") + ".d"
	entries, err := facts.Cached.ReadDir(dir)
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
