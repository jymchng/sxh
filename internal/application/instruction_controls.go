package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/instructions"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// Environment variables of instruction loading and auto memory (envx
// aliases), read in the session's environment (the daemon's, overlaid
// by the session's settings: --bare puts SXH_SIMPLE in the flag
// settings' env).
const (
	envDisableClaudeMds  = "CLAUDE_CODE_DISABLE_CLAUDE_MDS"
	envDisableAutoMemory = "CLAUDE_CODE_DISABLE_AUTO_MEMORY"
	envSimple            = "CLAUDE_CODE_SIMPLE"
)

// instructionControls applies Claude Code's switches of instruction
// loading (bundle 2.1.337 lC, er): CLAUDE_CODE_DISABLE_CLAUDE_MDS loads
// no instruction file; so does bare mode (CLAUDE_CODE_SIMPLE, set by
// --bare), unless directories were explicitly requested
// (--instruction-dirs), which then load alone with the managed file.
func (s *Services) instructionControls(ctx context.Context, sess *session.Session, opts *instructions.Options) {
	lookup := s.sessionLookup(ctx, sess)
	switch {
	case providers.EnvTruthy(lookup, envDisableClaudeMds):
		opts.Disabled = true
	case sess != nil && s.inheritedConfig(ctx, sess, ConfigReducedMode) == ReducedSafe:
		// Safe mode: "all customizations are off (CLAUDE.md, skills,
		// plugins, hooks, MCP, agents, and more)" (Claude Code 2.1.339).
		opts.Disabled = true
	case providers.EnvTruthy(lookup, envSimple):
		if len(opts.InstructionDirs) == 0 {
			opts.Disabled = true
		} else {
			opts.OnlyExplicit = true
		}
	}
}

// autoMemorySwitch is Claude Code's aA: CLAUDE_CODE_DISABLE_AUTO_MEMORY
// set to a true value turns auto memory off and set to a false value
// forces it on (over bare mode and the autoMemoryEnabled setting); bare
// mode turns it off; "" leaves the setting to decide.
func autoMemorySwitch(lookup netx.Lookup) string {
	if lookup == nil {
		return ""
	}
	if off, set := envBool(lookup, envDisableAutoMemory); set {
		if off {
			return "off"
		}
		return "forced_on"
	}
	if providers.EnvTruthy(lookup, envSimple) {
		return "off"
	}
	return ""
}
