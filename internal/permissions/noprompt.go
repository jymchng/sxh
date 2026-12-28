package permissions

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// permissions.denyInsteadOfPrompting (user, --settings or managed
// settings; true in any of them wins), as in Claude Code 2.1.337.
//
// Nobody is waited for: a call that would raise a permission prompt is
// denied at once, the model is told with tools.NoPromptMessage, and the
// turn carries on. Deny and allow rules, grants, the permission mode and
// auto mode's classifier decide first, as without the setting; then the
// PermissionRequest hooks are asked (PromptHooksFunc) and may still
// allow or deny the call. The setting only ever denies. Subagents and
// teammates inherit it (their settings are their parent's).
//
// After MaxRefusedStreak such refusals in a row in a session (no call
// went through in between), the turn is stopped (StopTurnFunc), as
// Claude Code ends the turn then.
//
// The AskUserQuestion tool and plan mode's tools (EnterPlanMode,
// ExitPlanMode) are not offered to the model while the setting is on
// (internal/application).

// The session configuration key and value of a print-mode session
// (application.ConfigEntrypoint, application.EntrypointHeadless).
const (
	configEntrypoint = "entrypoint"
	entrypointPrint  = "sdk-cli"
)

// MaxRefusedStreak is Claude Code's limit: so many calls in a row refused
// under the setting end the turn.
const MaxRefusedStreak = MaxTotalDenials

// PromptHooksFunc runs the PermissionRequest hooks for a call that would
// prompt. decided reports whether a hook answered; approved and reason
// are its answer.
type PromptHooksFunc func(ctx context.Context, req tools.CheckRequest) (decided, approved bool, reason string)

// SetPromptHooks installs the PermissionRequest hooks runner.
func (s *Service) SetPromptHooks(f PromptHooksFunc) { s.promptHooks = f }

// StopTurnFunc stops a session's turn (the refused streak reached its
// limit). It must not block on the calling turn.
type StopTurnFunc func(sessionID, turnID string)

// SetStopTurn installs the turn stopper.
func (s *Service) SetStopTurn(f StopTurnFunc) { s.stopTurn = f }

// refuseWithoutPrompt answers a call that would prompt while the setting
// is on: a PermissionRequest hook's answer, else a denial.
func (s *Service) refuseWithoutPrompt(ctx context.Context, req tools.CheckRequest, q Query, v Verdict) (bool, string) {
	if s.promptHooks != nil && q.Tool != EnterPlanModeTool {
		if decided, approved, reason := s.promptHooks(ctx, req); decided {
			if approved {
				s.callWentThrough(req.SessionID)
				return true, reason
			}
			bv := v
			bv.Effect, bv.Reason = Deny, reason
			s.recordBlocked(ctx, req, q, bv)
			return false, reason
		}
	}
	bv := v
	bv.Effect = Deny
	extra := map[string]any{"deny_instead_of_prompting": true}
	hookAsk := ""
	if d := tools.HookDecisionFrom(ctx); q.PrintMode && d != nil && d.Decision == "ask" && d.Reason != "" && v.Reason == HookAskReason(d, autoSubject(q)) {
		// A PreToolUse hook asked and nobody can answer: Claude Code's
		// print mode refuses with the hook's reason alone (2.1.358,
		// live, parity run oddhooks/pre-ask).
		hookAsk = d.Reason
		extra["hook_ask"] = d.Reason
	}
	s.recordBlockedWith(ctx, req, q, bv, extra)
	if s.refusedInARow(req.SessionID) >= MaxRefusedStreak && s.stopTurn != nil && req.TurnID != "" {
		s.stopTurn(req.SessionID, req.TurnID)
	}
	if hookAsk != "" {
		return false, tools.Bare(hookAsk)
	}
	if q.PrintMode {
		// Claude Code's print mode (-p) tells the model the reason alone
		// (parity harness bash/denied, 2026-12-10).
		return false, tools.Bare(askMessage(q, v))
	}
	return false, tools.NoPromptMessage(askMessage(q, v))
}

// askMessage is what the prompt would have asked: the verdict's reason,
// or, where that only names the rule or default that asks, the path a
// shell command would create, change or remove inside the working
// directories (shellInsideWriteReason), else Claude Code's generic
// question.
func askMessage(q Query, v Verdict) string {
	if v.XargsHint != "" {
		return v.XargsHint
	}
	if mcpSkillCall(q) && v.Reason != MCPSkillPlanReason(q.MCPSkill.Name) {
		return MCPSkillNeedsApproval(q.MCPSkill)
	}
	if q.SkillAsks != "" && v.Reason == skillReason(skillCalled(q)) {
		return skillNoPrompt(q)
	}
	if q.Tool == "Workflow" && genericReason(v.Reason) {
		return "Review dynamic workflow before running" // 2.1.354, live, zwf
	}
	// An ask rule's own words ("Rule … says to ask.") are the prompt's:
	// Claude Code 2.1.351's print mode (-p) refuses such a call with its
	// generic sentence (live 2026-12-17, D347-13: ask rules on Agent and
	// on Bash(echo:*), in user and project settings).
	if genericReason(v.Reason) || (q.PrintMode && askRuleText(v.Reason)) {
		if isShellTool(q.Effects) {
			// A variable the command expands comes first (Claude Code
			// 2.1.351 -p, live: `touch /var/tmp/x; echo rc=$?` and
			// `echo rc=$?` are refused with "A variable in this command
			// can't be checked before it runs").
			if why := braceReason(q.Resource); why != "" {
				return why
			}
			if why := variableReason(q.Resource); why != "" {
				return why
			}
			// A write outside the working directories is named the same
			// way (Claude Code 2.1.351 -p, live: `touch /var/tmp/x`
			// refused with "touch in '/var/tmp/x' needs approval. The
			// path is outside the working directories for this session
			// (…). Allowing runs the command as written.").
			if why := shellOutsideWriteReason(q); why != "" {
				return why
			}
			if why := shellInsideWriteReason(q); why != "" {
				return why
			}
		}
		return "sxh requested permissions to use " + q.Tool + ", but you haven't granted it yet."
	}
	return v.Reason
}

// askRuleText reports whether reason is an ask rule's (askRuleReason).
func askRuleText(reason string) bool {
	if !strings.HasPrefix(reason, "Rule ") {
		return false
	}
	first, _, _ := strings.Cut(reason, "\n")
	return strings.HasSuffix(first, " says to ask.") || strings.HasSuffix(first, " overrides auto mode.")
}

// refusedInARow counts a refusal and returns the session's streak; the
// streak starts again after it reached the limit.
func (s *Service) refusedInARow(sessionID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused == nil {
		s.refused = map[string]int{}
	}
	s.refused[sessionID]++
	n := s.refused[sessionID]
	if n >= MaxRefusedStreak {
		delete(s.refused, sessionID)
	}
	return n
}

// callWentThrough ends a session's run of refusals.
func (s *Service) callWentThrough(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.refused, sessionID)
}
