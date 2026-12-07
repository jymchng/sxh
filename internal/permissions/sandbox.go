package permissions

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// The sandbox hook (SHELL-1, PERM-17). It is the only place where the
// command sandbox touches permission evaluation: Service.evaluate passes
// the verdict of Evaluate through adjustForSandbox, nothing else changes.

// SourceSandbox marks a verdict the sandbox hook changed.
const SourceSandbox Source = "sandbox"

// SandboxCall says how one shell call relates to the sandbox.
type SandboxCall struct {
	// Sandboxed: the call will run inside the sandbox.
	Sandboxed bool
	// AutoAllow: sandboxed calls run without a prompt
	// (config sandbox.auto_allow).
	AutoAllow bool
	// Escape: the call asked to run outside the sandbox
	// (dangerously_disable_sandbox) and the configuration lets it.
	Escape bool
}

// SandboxFunc classifies a shell call. It is consulted for tools with the
// shell effect only.
type SandboxFunc func(ctx context.Context, req tools.CheckRequest) SandboxCall

// SetSandbox installs the sandbox hook (nil removes it).
func (s *Service) SetSandbox(f SandboxFunc) { s.sandbox = f }

// Reasons shown with sandbox verdicts.
const (
	sandboxAllowReason  = "runs inside the sandbox (sandbox.auto_allow)"
	sandboxEscapeReason = "asks to run outside the sandbox (dangerously_disable_sandbox)"
)

// adjustForSandbox applies the two sandbox adjustments to a verdict:
//
//   - a call that asks to leave the sandbox always asks, in every mode,
//     whatever allowed it (dontAsk denies it, as it denies every prompt);
//   - a call that will run sandboxed is allowed without a prompt when
//     sandbox.auto_allow is on, unless something specific stopped it.
//
// A denial is never changed: deny rules, plan mode and dontAsk win. An
// ask is kept when it comes from a protected or critical path
// (Verdict.Floor) or from an ask rule that names a command (a rule with a
// resource pattern); a blanket "execute_shell asks" rule and the default
// policy are what auto-allow replaces.
func adjustForSandbox(q Query, rs RuleSet, v Verdict, c SandboxCall) Verdict {
	if v.Effect == Deny || !isShellTool(q.Effects) {
		return v
	}
	if c.Escape {
		if v.Effect == Allow {
			v.Effect, v.Source, v.RuleID, v.Reason = Ask, SourceSandbox, "", sandboxEscapeReason
			if q.Mode == ModeDontAsk {
				v.Effect, v.Reason = Deny, dontAskReason+" ("+sandboxEscapeReason+")"
			}
		}
		if v.Risk == RiskLow {
			v.Risk = RiskMedium
		}
		return v
	}
	if !c.Sandboxed || !c.AutoAllow || v.Effect != Ask || v.Floor != "" {
		return v
	}
	specific := bestMatch(rs.All(), q, func(r PolicyRule) bool {
		return r.Effect == Ask && r.ResourcePattern != "" && r.ResourcePattern != "*"
	})
	if specific != nil {
		return v
	}
	v.Effect, v.Source, v.RuleID, v.Reason = Allow, SourceSandbox, "", sandboxAllowReason
	return v
}

func (s *Service) applySandbox(ctx context.Context, req tools.CheckRequest, q Query, rs RuleSet, v Verdict) Verdict {
	if s.sandbox == nil || v.Effect == Deny || !isShellTool(q.Effects) {
		return v
	}
	c := s.sandbox(ctx, req)
	v = adjustForSandbox(q, rs, v, c)
	if c.Escape || v.Effect != Ask {
		// Leaving the sandbox is the user's decision, in auto mode too.
		v.Classify = false
	}
	return v
}

// CommandExcluded reports whether a shell command matches the
// sandbox.excluded_commands patterns (shell permission-rule syntax, for
// example "docker *" or "npm run build"). As with allow rules, every
// simple command of a pipe or chain needs its own match, and a command
// that cannot be read in full stays sandboxed: one with a cd, a command
// or variable substitution, a here-document, or a redirect to a file.
func CommandExcluded(patterns []string, cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if len(patterns) == 0 || cmd == "" {
		return false
	}
	p := parseShell(cmd)
	if p.Opaque || len(p.Redirects) > 0 || len(p.Segments) == 0 {
		return false
	}
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) == 0 || argv[0] == "cd" || argv[0] == "pushd" || argv[0] == "popd" {
			return false
		}
		text, hit := strings.Join(argv, " "), false
		for _, pat := range patterns {
			if pat = strings.TrimSpace(pat); pat != "" && matchCommand(pat, text) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}
