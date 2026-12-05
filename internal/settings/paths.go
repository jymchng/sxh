package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
)

// Paths are the files that do not depend on a workspace.
type Paths struct {
	// User is the user scope file ("" disables the scope).
	User string
	// Managed is the managed policy file ("" disables the scope).
	Managed string
}

// Environment variables that override the scope files.
const (
	// EnvUserFile replaces the user scope file (an absolute path).
	EnvUserFile = "SXH_SETTINGS_USER_FILE"
	// EnvManagedFile replaces the managed scope file. It is honoured
	// only under "go test": in a real daemon the managed policy path is
	// fixed, so the policy cannot be redirected through the environment.
	EnvManagedFile = "SXH_SETTINGS_MANAGED_FILE"
)

// ManagedPath is the managed policy file of this operating system.
func ManagedPath() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/sxh/managed-settings.json"
	}
	return "/etc/sxh/managed-settings.json"
}

// UserConfigDir is $XDG_CONFIG_HOME/sxh, else ~/.config/sxh ("" when the
// home directory is unknown).
func UserConfigDir() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, "sxh")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "sxh")
}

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
	if testing.Testing() {
		if f := os.Getenv(EnvManagedFile); f != "" && filepath.IsAbs(f) {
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
// operating system.
func ClaudeManagedPath() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/ClaudeCode/managed-settings.json"
	}
	return "/etc/claude-code/managed-settings.json"
}

// EnvSources are the files whose "env" objects set the daemon's network
// variables (netx.ApplySettingsEnv), lowest precedence first: Claude
// Code's user file (~/.claude/settings.json, or $CLAUDE_CONFIG_DIR/
// settings.json), sxh's user file, Claude Code's managed file, sxh's
// managed file. Under "go test" only the files named by
// SXH_SETTINGS_USER_FILE and SXH_SETTINGS_MANAGED_FILE are read.
func EnvSources() []netx.SettingsEnvSource {
	p := ResolvePaths()
	var out []netx.SettingsEnvSource
	if !testing.Testing() {
		dir := os.Getenv("CLAUDE_CONFIG_DIR")
		if dir == "" || !filepath.IsAbs(dir) {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				dir = filepath.Join(home, ".claude")
			}
		}
		if dir != "" {
			out = append(out, netx.SettingsEnvSource{Path: filepath.Join(dir, "settings.json"), Label: "claude-user"})
		}
	}
	out = append(out, netx.SettingsEnvSource{Path: p.User, Label: "user"})
	if !testing.Testing() {
		out = append(out, netx.SettingsEnvSource{Path: ClaudeManagedPath(), Label: "claude-managed"})
	}
	out = append(out, netx.SettingsEnvSource{Path: p.Managed, Label: "managed"})
	return out
}
