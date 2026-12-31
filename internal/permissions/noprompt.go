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
// went through in between), the turn is stopped (StopTurnFunc). The
// limit is sxh's guard against an endless run of refused calls. Claude
// Code 2.1.358 has the words of such a stop ("… calls in a row refused
// under permissions.denyInsteadOfPrompting, ending the turn"), but no
// run reached one: it went on through 130 refusals in a row under -p,
// 260 in SDK mode with the setting on and 45 in a terminal session with
// the setting on (live, 2026-12-29; docs/cc-parity/knowledge/04,
// "Eighth round").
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

// MaxRefusedStreak is sxh's limit: so many calls in a row refused
// without a prompt end the turn. Claude Code's limit, if it has one, is
// not known (see above); a call that went through starts the count
// again.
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
	return false, noPromptText(q, req.Tool, askMessage(q, v))
}

// noPromptText is what the model is told about a call refused for want
// of a prompt; ask is what the prompt would have asked. Claude Code
// 2.1.358 (live: -p, SDK mode and a terminal session, the main
// conversation, a subagent and a teammate, with and without the
// setting; knowledge 04, "Ninth round"):
//   - the user's setting is on: tools.NoPromptMessage where nobody can
//     answer a prompt (print mode without a prompt tool), else
//     tools.SettingDeniesMessage; a subagent and a teammate as their
//     session;
//   - print mode alone (the client's own setting): the reason alone in
//     the main conversation, tools.ChildDenied below it.
func noPromptText(q Query, tool, ask string) string {
	switch {
	case q.DenyByPrintMode && q.Child:
		return tools.Bare(tools.ChildDenied(tool))
	case q.DenyByPrintMode:
		return tools.Bare(ask)
	case q.NoApprovalSurface:
		return tools.NoPromptMessage(ask)
	}
	return tools.SettingDeniesMessage(ask)
}

// askMessage is what the prompt would have asked: the verdict's reason,
// or, where that only names the rule or default that asks, the path a
// shell command would create, change or remove inside the working
// directories (shellInsideWriteReason), else Claude Code's generic
// question.
func askMessage(q Query, v Verdict) string {
	if why := worktreeMoveRefusal(q, v.Reason); why != "" {
		return why
	}
	for _, name := range []string{"cp", "mv"} {
		if v.Reason == optionsAskText(name) {
			return optionsText(name) // 2.1.358, live, -p under Bash(cp:*)
		}
	}
	if v.XargsHint != "" {
		if q.PrintMode && isShellTool(q.Effects) {
			// With other operations beside it the part is named first
			// (Claude Code 2.1.358 -p, live, parity run oddguard/prefix:
			// `ls | xargs -I{} echo {}` under Bash(echo:*)).
			if why := operationsReason(q.Resource, false); why != approvalText {
				return why + "\n\n" + v.XargsHint
			}
		}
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
	if q.PrintMode && v.Reason == backgroundText && isShellTool(q.Effects) {
		// A background job among several operations: the operations are
		// named (Claude Code 2.1.358 -p, live, parity runs oddbg5 and
		// oddbg7: `echo a | cat &`, `sleep 0.1 & echo a | wc -l`).
		// Without a pipe the question about the background job stays
		// (same version, parity run oddbg: `echo a && echo b &`,
		// `sleep 0.1 &` then `echo next` on the next line,
		// `sleep 0.1 & sleep 0.1; echo end`).
		if why := operationsReason(q.Resource, false); why != approvalText && hasPipe(q.Resource) {
			return why
		}
	}
	if genericReason(v.Reason) || (q.PrintMode && askRuleText(v.Reason)) {
		if isShellTool(q.Effects) && q.PrintMode && askRuleText(v.Reason) {
			// An ask rule's command of several operations names them
			// all; one operation gets the generic sentence (Claude Code
			// 2.1.358 -p, live, parity run oddsettings/ask-bash: `ls
			// /tmp >/dev/null && echo listed` and `echo ${FOO:-unset}
			// one` under the ask rule Bash).
			if why := operationsReason(q.Resource, true); why != approvalText {
				return why
			}
		} else if isShellTool(q.Effects) {
			if u := uncheckedReason(q); u.text != "" {
				return u.text // Claude Code 2.1.358 (unchecked.go)
			}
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
			if q.PrintMode {
				// A find that runs commands or writes, then a command
				// substitution, come before the path (Claude Code
				// 2.1.358 -p, live, parity run oddguard: `rm $(echo
				// x)`, `rm -rf "sub2/$(echo x)"`, `find . -delete`).
				if act := findAction(q.Resource); act != "" {
					return findActionText(act)
				}
				if why := substitutionReason(q.Resource); why != "" {
					return why
				}
				if uncheckedTextReason(q.Resource) == quotedReason {
					return quotedReason
				}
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
			if q.PrintMode {
				if why := uncheckedTextReason(q.Resource); why != "" {
					return why
				}
				return operationsReason(q.Resource, false)
			}
		}
		// A file's write or edit names the file (Claude Code 2.1.358 -p,
		// live, parity runs oddkinds and oddsettings: Write and Edit
		// alike are refused with "Claude requested permissions to write
		// to <path>, but you haven't granted it yet.").
		if (q.Tool == "Write" || q.Tool == "Edit") && resourceIsPath(q) && q.Path.Abs != "" {
			return configText(q.Path.Abs)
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

// What Claude Code 2.1.358's print mode (-p) tells the model about a
// shell command it does not run without a rule (live, parity runs
// oddkinds/*, 2026-12-29; before 2.1.358 the generic "requested
// permissions to use Bash" sentence):
//
//   - one operation (`env`, `exit 3`, `python3 -c 'print(1)'`, `FOO=1
//     echo x`, a command that does not exist): "This command requires
//     approval";
//   - several (`echo two; exit 3`, `ll notes.txt | wc -l`, `ulimit -n;
//     umask`): "This Bash command contains multiple operations. The
//     following part requires approval: exit 3", naming the operations
//     that do not run by themselves ("parts require approval: ulimit
//     -n, umask");
//   - `true; (exit 7)`: groupReason; `echo "$(date)"`: quotedReason.
const (
	groupReason  = "A group of commands in parentheses or braces can't be checked before it runs"
	quotedReason = "Quoted text in this command can't be checked before it runs"
)

// operationsReason is the sentence for a command of one or several
// operations; all names every operation (an ask rule on the tool),
// otherwise those that are not read-only.
func operationsReason(cmd string, all bool) string {
	if strings.Contains(cmd, "<<") {
		// A here-document's lines are not operations. Claude Code
		// 2.1.358 runs `cat <<'EOF'` without asking (live, parity run
		// oddkinds/heredoc); sxh asks, with the plain sentence.
		return approvalText
	}
	parts := operations(cmd)
	if r := readShell(cmd); r.why == "" && (r.control || len(r.cmds) > 0 && r.cmds[0].inner) {
		// The commands of an if, a loop and a substitution, by name
		// (2.1.358 -p, live: `while read l; do ls; done` names "read l,
		// ls", `ls "a b/$(x)"` names "x, ls "a b/$(x)"").
		parts = nil
		for _, c := range r.cmds {
			if ops := operations(r.text(c)); len(c.words) > 0 && len(ops) > 0 {
				parts = append(parts, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(r.text(c)), ";")))
			}
		}
	}
	if len(parts) < 2 {
		return approvalText
	}
	var need []string
	for _, p := range parts {
		if all || !ReadOnlyShellCommand(p) {
			need = append(need, p)
		}
	}
	switch len(need) {
	case 0:
		return approvalText
	case 1:
		return "This Bash command contains multiple operations. The following part requires approval: " + need[0]
	}
	return "This Bash command contains multiple operations. The following parts require approval: " + strings.Join(need, ", ")
}

// operations splits a command line as Claude Code 2.1.358's sentence
// names its parts (live): on ; && || | and line ends outside quotes; a
// single & stays in its part (`echo a | cat &` has the part "cat &",
// `sleep 0.1 & echo a | wc -l` the part "sleep 0.1 & echo a"), and a
// redirection is left out (`ls /tmp >/dev/null` is "ls /tmp").
func operations(cmd string) []string {
	var parts []string
	var cur strings.Builder
	flush := func() {
		if t := strings.Join(strings.Fields(cur.String()), " "); t != "" {
			parts = append(parts, t)
		}
		cur.Reset()
	}
	rs := []rune(cmd)
	quote := rune(0)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote != 0:
			cur.WriteRune(c)
			if c == '\\' && quote == '"' && i+1 < len(rs) {
				i++
				cur.WriteRune(rs[i])
			} else if c == quote {
				quote = 0
			}
		case c == '\\' && i+1 < len(rs):
			cur.WriteRune(c)
			i++
			cur.WriteRune(rs[i])
		case c == '\'' || c == '"':
			quote = c
			cur.WriteRune(c)
		case c == ';' || c == '\n':
			flush()
		case c == '|':
			if i+1 < len(rs) && (rs[i+1] == '|' || rs[i+1] == '&') {
				i++
			}
			flush()
		case c == '&' && i+1 < len(rs) && rs[i+1] == '&':
			i++
			flush()
		case c == '>' || c == '<':
			// A redirection: its descriptor before it, its target after.
			t := strings.TrimRight(cur.String(), "0123456789")
			if strings.HasSuffix(t, " ") || t == "" {
				cur.Reset()
				cur.WriteString(t)
			}
			for i+1 < len(rs) && (rs[i+1] == '>' || rs[i+1] == '<' || rs[i+1] == '&' || rs[i+1] == ' ') {
				i++
			}
			for i+1 < len(rs) && !strings.ContainsRune(" \t\n;|&", rs[i+1]) {
				i++
			}
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return parts
}

// uncheckedTextReason names a group in parentheses or braces, or a
// command substitution inside double quotes ("" for neither).
func uncheckedTextReason(cmd string) string {
	quote := rune(0)
	rs := []rune(cmd)
	start := true // at the start of a command
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\' && quote != '\'':
			i++
			start = false
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else if c == '`' || (c == '$' && i+1 < len(rs) && rs[i+1] == '(') {
				return quotedReason
			}
		case c == '\'' || c == '"':
			quote = c
			start = false
		case c == '(' && start, c == '{' && start && i+1 < len(rs) && (rs[i+1] == ' ' || rs[i+1] == '\n'):
			return groupReason
		case c == ';' || c == '|' || c == '&' || c == '\n':
			start = true
		case c != ' ' && c != '\t':
			start = false
		}
	}
	return ""
}

// hasPipe reports a `|` between two commands of cmd, outside quotes
// (`||` and `|&`'s second character are not one).
func hasPipe(cmd string) bool {
	quote := byte(0)
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case c == '\\':
			i++
		case quote == '"':
			if c == '"' {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '|':
			if i+1 < len(cmd) && cmd[i+1] == '|' {
				i++
				continue
			}
			return true
		}
	}
	return false
}
