package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/sandbox"
)

// Sandbox configures the command sandbox (docs/protocol/sandbox.md). The
// keys follow Claude Code's sandbox settings in snake_case:
// autoAllowBashIfSandboxed is auto_allow, allowUnsandboxedCommands is
// allow_unsandboxed_commands, excludedCommands is excluded_commands,
// network.allowedDomains is network.allowed_domains.
type Sandbox struct {
	// Enabled runs the model's shell commands inside the sandbox.
	Enabled bool `json:"enabled"`
	// FailIfUnavailable refuses shell commands when the sandbox is
	// enabled but cannot start (missing bwrap, unsupported platform).
	// Default false: commands then run unsandboxed and sandbox.status
	// says why.
	FailIfUnavailable bool `json:"fail_if_unavailable,omitempty"`
	// AutoAllow approves a command that will run inside the sandbox
	// without a permission prompt, unless a deny rule, an ask rule that
	// names the command, or a protected-path check stops it.
	AutoAllow bool `json:"auto_allow"`
	// AllowUnsandboxedCommands lets the model take one command out of
	// the sandbox with dangerously_disable_sandbox; such a call always
	// asks. Default true. When false the parameter is ignored.
	AllowUnsandboxedCommands *bool `json:"allow_unsandboxed_commands,omitempty"`
	// ExcludedCommands are command patterns (shell permission-rule
	// syntax, e.g. "docker *") that run outside the sandbox. They still
	// go through the permission flow.
	ExcludedCommands []string          `json:"excluded_commands"`
	Network          SandboxNetwork    `json:"network"`
	Filesystem       SandboxFilesystem `json:"filesystem"`
	// BwrapPath is the bubblewrap binary (Linux). Empty searches PATH.
	BwrapPath string `json:"bwrap_path,omitempty"`
}

// SandboxNetwork configures what sandboxed commands may reach. With no
// allowed domain the sandbox has no network at all.
type SandboxNetwork struct {
	// AllowedDomains are hosts sandboxed commands may reach through the
	// daemon's proxy ("github.com", "*.npmjs.org", "api.example.com:443").
	AllowedDomains []string `json:"allowed_domains"`
	// DeniedDomains are always blocked, even when an allowed entry
	// matches.
	DeniedDomains []string `json:"denied_domains"`
}

// SandboxFilesystem configures what sandboxed commands may write besides
// the session's roots and their private temporary directory.
type SandboxFilesystem struct {
	// AllowWrite are additional writable directories (absolute, or
	// starting with ~/).
	AllowWrite []string `json:"allow_write"`
}

// AllowsUnsandboxed is the effective sandbox.allow_unsandboxed_commands.
func (s Sandbox) AllowsUnsandboxed() bool {
	return s.AllowUnsandboxedCommands == nil || *s.AllowUnsandboxedCommands
}

func init() { RegisterValidator("sandbox", validateSandbox) }

func validateSandbox(c *Config) error {
	s := c.Sandbox
	for _, d := range s.Network.AllowedDomains {
		if err := sandbox.ValidDomain(d, false); err != nil {
			return fmt.Errorf("config: sandbox.network.allowed_domains: %v", err)
		}
	}
	for _, d := range s.Network.DeniedDomains {
		if err := sandbox.ValidDomain(d, true); err != nil {
			return fmt.Errorf("config: sandbox.network.denied_domains: %v", err)
		}
	}
	for _, p := range s.ExcludedCommands {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("config: sandbox.excluded_commands: empty pattern")
		}
	}
	for _, p := range s.Filesystem.AllowWrite {
		if !filepath.IsAbs(p) && !strings.HasPrefix(p, "~/") {
			return fmt.Errorf("config: sandbox.filesystem.allow_write: %q must be absolute or start with ~/", p)
		}
	}
	if s.BwrapPath != "" && !filepath.IsAbs(s.BwrapPath) {
		return fmt.Errorf("config: sandbox.bwrap_path must be absolute")
	}
	return nil
}

// applySandboxEnv reads the sandbox settings' environment overrides.
func applySandboxEnv(c *Config) {
	if _, ok := os.LookupEnv("SXH_SANDBOX"); ok {
		envBool("SXH_SANDBOX", &c.Sandbox.Enabled)
	}
}
