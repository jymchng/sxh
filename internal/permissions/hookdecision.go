package permissions

import "github.com/sxh-io/sxh/internal/tools"

// HookAllowReason is the reason of a call a PreToolUse hook allowed.
const HookAllowReason = "allowed by PreToolUse hook"

// applyHookDecision applies a PreToolUse hook's decision to the policy's
// verdict as Claude Code does:
//
//   - "allow" skips the prompt, unless an ask rule the user wrote or a
//     safety check asks; deny rules still deny. Where the auto mode
//     classifier decides, the allow of a hook in the settings or of a
//     plugin approves the call without the classifier; the allow of a
//     hook that a skill, a command or an agent declares in its
//     frontmatter is ignored and the classifier decides (Claude Code
//     2.1.345, measured on 2.1.346:
//     docs/cc-parity/captures/cc-2.1.346/auto-hook-allow/NOTES.md;
//     2.1.337 sent every hook's allow to the classifier);
//   - "ask" turns an allowed call into a prompt, with the hook's reason
//     ("Hook PreToolUse:Bash requires confirmation for this command:
//     <reason> [settings]"); a denied call stays denied.
func applyHookDecision(d *tools.HookDecision, q Query, v Verdict) Verdict {
	if d == nil || q.Tool == WorktreeTrustTool {
		// The worktree's trust question is the user's: the hook decided
		// the EnterWorktree call, not the trust.
		return v
	}
	switch d.Decision {
	case "allow":
		if v.Effect == Ask && !v.UserAsk && v.Floor == "" && (!v.Classify || !d.Frontmatter) ||
			v.Effect == Deny && q.Mode == ModeDontAsk && v.Reason == dontAskReason {
			// dontAsk refuses what would ask; a hook's allow answers it.
			v.Effect, v.Reason, v.AutoBlock, v.Classify = Allow, HookAllowReason, "", false
		}
	case "ask":
		if v.Effect == Deny {
			return v
		}
		v.Effect, v.Classify, v.AutoBlock, v.UserAsk = Ask, false, "", true
		v.Reason = HookAskReason(d, autoSubject(q))
	}
	return v
}

// HookAskReason is the reason of a prompt a PreToolUse hook asked for:
// "Hook <name> requires confirmation for this <command|tool>:\n<reason>
// [<source>]", then where to change the hook.
func HookAskReason(d *tools.HookDecision, subject string) string {
	r := "."
	if d.Reason != "" {
		r = ":\n" + d.Reason
	}
	if d.Source != "" {
		r += " [" + d.Source + "]"
	}
	where := "settings.json"
	switch {
	case len(d.Source) >= 6 && d.Source[:6] == "plugin":
		where = "plugin hooks.json"
	case len(d.Source) >= 5 && d.Source[:5] == "skill":
		where = "SKILL.md"
	}
	return "Hook " + d.Hook + " requires confirmation for this " + subject + r + "\n" + where + " to update hooks"
}
