package permissions

import (
	"context"
	"regexp"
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
	// Reason replaces the reason of an Escape's prompt.
	Reason string
}

// SandboxNetworkTool is the name under which the sandbox's network proxy
// asks about a host that is not on its allow list (Claude Code 2.1.337:
// `var IY="SandboxNetworkAccess"`, the tool name its auto-mode classifier
// and its permission relays get). The request's resource is the host,
// its input {"host", "port"}. The session's mode answers as Claude
// Code's `Ako` does: bypassPermissions allows (and plan mode where it
// runs without prompts), dontAsk denies, auto mode classifies, any other
// mode asks.
const SandboxNetworkTool = "SandboxNetworkAccess"

// SandboxNetworkTitle is the title of that prompt, and
// SandboxNetworkQuestion its question (Claude Code 2.1.337).
const (
	SandboxNetworkTitle    = "Network request outside of sandbox"
	SandboxNetworkQuestion = "Do you want to allow this connection?"
)

// plainHostRe is a host Claude Code offers a rule for: a name or an
// address, no wildcard (`YRe`), nothing a rule would spell differently.
var plainHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)

// sandboxHostOption is the answer that saves the host: Claude Code's
// "Yes, and don't ask again for <host>", a WebFetch(domain:<host>) allow
// rule in the project's local settings file (the sandbox's allow list
// reads those rules).
func sandboxHostOption(host string) *GrantOption {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if !plainHostRe.MatchString(host) {
		return nil
	}
	return &GrantOption{Scope: ScopeLocal,
		SettingsRules: []string{"WebFetch(" + domainGrantPrefix + host + ")"},
		Label:         "Yes, and don't ask again for " + host}
}

// SandboxFunc classifies a shell call. It is consulted for tools with the
// shell effect only.
type SandboxFunc func(ctx context.Context, req tools.CheckRequest) SandboxCall

// SetSandbox installs the sandbox hook (nil removes it).
func (s *Service) SetSandbox(f SandboxFunc) { s.sandbox = f }

// Reasons shown with sandbox verdicts.
const (
	sandboxAllowReason = tools.SandboxAllowReason
	// sandboxEscapeReason is Claude Code's decision reason of a call that
	// sets dangerouslyDisableSandbox (decision_reason_type
	// "sandboxOverride"; 2.1.351 -p, live: the refused call's result and
	// its permission_denied message are these words).
	sandboxEscapeReason = "Run outside of the sandbox"
	// UnsandboxedTitle follows the title of such a call's prompt
	// (2.1.351 TUI, live: "Bash command · unsandboxed").
	UnsandboxedTitle = " · unsandboxed"
)

// adjustForSandbox applies the two sandbox adjustments to a verdict:
//
//   - a call that asks to leave the sandbox always asks, in every mode,
//     whatever allowed it (dontAsk denies it, as it denies every prompt);
//   - a call that will run sandboxed is allowed without a prompt when
//     sandbox.auto_allow is on, unless something specific stopped it;
//     not in auto mode (and plan mode with the classifier), where a
//     sandboxed call is checked like any other.
//
// A denial is never changed: deny rules, plan mode and dontAsk win. An
// ask is kept when it comes from a protected or critical path
// (Verdict.Floor) or from an ask rule that names a command (a rule with a
// resource pattern); a blanket "Bash asks" rule and the default
// policy are what auto-allow replaces.
func adjustForSandbox(q Query, rs RuleSet, v Verdict, c SandboxCall) Verdict {
	if !isShellTool(q.Effects) {
		return v
	}
	// dontAsk refuses what would ask; a sandboxed call that auto-allow
	// covers would not have asked (Claude Code 2.1.351, live: -p
	// --permission-mode dontAsk runs a sandboxed command under
	// autoAllowBashIfSandboxed, permission_decision accept).
	dontAsk := v.Effect == Deny && q.Mode == ModeDontAsk && v.Source == SourceMode && v.Reason == dontAskReason
	if v.Effect == Deny && !(dontAsk && !c.Escape && c.Sandboxed && c.AutoAllow) {
		return v
	}
	if c.Escape {
		reason := sandboxEscapeReason
		if c.Reason != "" {
			reason = c.Reason
		}
		if v.Effect == Allow && q.Mode == ModeBypass {
			// Claude Code 2.1.351 (live, -p --permission-mode
			// bypassPermissions): the call runs unsandboxed, accepted
			// by the mode like any other.
			return v
		}
		if v.Effect == Allow {
			v.Effect, v.Source, v.RuleID, v.Reason = Ask, SourceSandbox, "", reason
			if q.Mode == ModeDontAsk {
				v.Effect, v.Reason = Deny, dontAskReason+" ("+reason+")"
			}
		} else if v.Floor == "" && genericReason(v.Reason) {
			// The question is about leaving the sandbox, whatever else
			// would have asked.
			v.Source, v.Reason = SourceSandbox, reason
		}
		if v.Risk == RiskLow {
			v.Risk = RiskMedium
		}
		v.Unsandboxed = v.Effect == Ask
		return v
	}
	if c.Sandboxed && c.AutoAllow && v.Effect == Allow && v.Source == SourceMode && v.Reason == readOnlyReason {
		// Claude Code 2.1.351 (live, -p): auto-allow answers before
		// the read-only check does, so `ls; id -u` in the sandbox is
		// accepted with reason_type "other", not "subcommandResults".
		v.Source, v.Reason = SourceSandbox, sandboxAllowReason
		return v
	}
	if c.Sandboxed && c.AutoAllow && v.Effect == Allow && v.Source == SourceDefault && q.Tool == "Monitor" &&
		q.Mode != ModeAuto && !(q.Mode == ModePlan && q.PlanAuto) {
		// A Monitor command is authorized under Bash's rules before the
		// call (application monitorGate), where auto-allow answered;
		// the call's own check says so too (Claude Code 2.1.351, live,
		// -p: a sandboxed Monitor is accepted with reason_type "other").
		v.Source, v.Reason = SourceSandbox, sandboxAllowReason
		return v
	}
	if !c.Sandboxed || !c.AutoAllow || (v.Effect != Ask && !dontAsk) || v.Floor != "" {
		return v
	}
	// Claude Code 2.1.345: "Changed auto mode to check sandboxed Bash
	// commands like any other: sandbox.autoAllowBashIfSandboxed no
	// longer approves them, and an ask rule on all of Bash asks for
	// them too." The classifier (or the ask rule's prompt) decides.
	if q.Mode == ModeAuto || (q.Mode == ModePlan && q.PlanAuto) {
		return v
	}
	specific := bestMatch(rs.All(), q, func(r PolicyRule) bool {
		return r.Effect == Ask && r.ResourcePattern != "" && r.ResourcePattern != "*"
	})
	if specific != nil {
		return v
	}
	if !AutoAllowVariables(q.Resource) {
		// A variable set for a command is not auto-allowed (sandboxvars.go).
		return v
	}
	v.Effect, v.Source, v.RuleID, v.Reason = Allow, SourceSandbox, "", sandboxAllowReason
	return v
}

func (s *Service) applySandbox(ctx context.Context, req tools.CheckRequest, q Query, rs RuleSet, v Verdict) Verdict {
	if s.sandbox == nil || !isShellTool(q.Effects) {
		return v
	}
	if v.Effect == Deny && !(q.Mode == ModeDontAsk && v.Reason == dontAskReason) {
		return v
	}
	c := s.sandbox(ctx, req)
	v = adjustForSandbox(q, rs, v, c)
	switch {
	case v.Effect != Ask:
		v.Classify = false
	case c.Escape && (q.Mode == ModeAuto || (q.Mode == ModePlan && q.PlanAuto)):
		// Claude Code 2.1.351: "the retry itself goes through the
		// permission gate (a user prompt, or the auto-mode classifier
		// when auto mode is active)"; live, -p --permission-mode auto
		// sends a dangerouslyDisableSandbox call to the classifier.
		v.Classify = true
	}
	return v
}

// CommandExcluded reports whether a shell command matches the
// sandbox.excluded_commands patterns (shell permission-rule syntax, for
// example "docker *" or "npm run build"). As with allow rules, every
// simple command of a pipe or chain needs its own match, and a command
// that cannot be read in full stays sandboxed: one with a cd, a command
// substitution, a here-document, or a redirect to a file.
func CommandExcluded(patterns []string, cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if len(patterns) == 0 || cmd == "" {
		return false
	}
	p := parseShell(cmd)
	// A plain variable reference does not keep a command in the sandbox
	// (Claude Code 2.1.351, live: with "echo *" excluded, `echo $HOME`
	// and `echo rc=$?` run outside; `echo $(id -u)` stays sandboxed).
	if (p.Opaque && !p.VarOnly) || len(p.Redirects) > 0 || len(p.Segments) == 0 {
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
