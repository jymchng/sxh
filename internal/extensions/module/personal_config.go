package extmodule

import (
	"context"
	"fmt"
	"slices"

	"github.com/sxh-io/sxh/internal/extensions"
)

// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG and the allowed-tools of the
// person's own commands and skills (Claude Code 2.1.337:
// frontmatterToolGrantWithheldReason `Alr` answers "personal_config"
// when `gg()` holds and `S(source, plugin)` says the command is the
// person's own; application/personal_config.go has the other effects).
//
// The person's own are the commands and skills of the user's folders
// (Claude Code's userSettings) and those whose source is not known. A
// project's, the managed folder's, sxh's own and an MCP server's are
// not. Of plugins Claude Code counts a claude.ai marketplace's that is
// not the organization's, a synced one that is not attested, the
// inline plugin named anthropic-skills, and one the person installed by
// typing its name in a restricted session; sxh has none of the first
// two, never trusts the third, and does not record the last, so a
// plugin's commands are never the person's own here.
//
// The session's view takes the allowed-tools away (Withheld, reason
// "personal_config"), so a render, a skill's turn rules, a forked skill
// and a shell expansion get none; a command turn loses the rules that a
// client sends for such a command (application.SetCommandHeld).

const (
	reasonManagedRulesOnly = "managed_rules_only"
	reasonPersonalConfig   = "personal_config"
)

// personalConfigNote ends the log line of an ignored grant (Claude
// Code's `Khs`).
const personalConfigNote = "this session does not let your own skills and commands pre-approve tools (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG)"

// restrictPersonal reports CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG for a
// session.
func (m *Module) restrictPersonal(ctx context.Context, sessionID string) bool {
	if m.app == nil {
		return false
	}
	return m.app.RestrictPersonalConfig(ctx, sessionID)
}

// personalSource reports a command or skill of the person's own files.
func personalSource(scope extensions.Scope, source string) bool {
	if pluginOf(source) != "" {
		return false
	}
	return scope == extensions.ScopeUser || scope == ""
}

// commandHeld implements application.CommandHeldFunc: under the
// restriction, the rules that the person's own commands and skills of
// those names declare and no other command of those names keeps.
func (m *Module) commandHeld(ctx context.Context, sessionID string, names []string) []string {
	if !m.restrictPersonal(ctx, sessionID) {
		return nil
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil
	}
	var held, kept []string
	for _, name := range names {
		if sk, ok := snap.skill(name); ok {
			if sk.WithheldReason == reasonPersonalConfig {
				held = append(held, sk.Withheld...)
			}
			kept = append(kept, sk.AllowedTools...)
			continue
		}
		if c, ok := snap.command(name); ok {
			if c.WithheldReason == reasonPersonalConfig {
				held = append(held, c.Withheld...)
			}
			kept = append(kept, c.AllowedTools...)
			continue
		}
		kept = append(kept, builtinCommandGrants[name]...)
	}
	var out []string
	for _, r := range held {
		if !slices.Contains(kept, r) {
			out = append(out, r)
		}
	}
	return out
}

// skillsDirRoots leaves the user's skill directories out of the roots
// whose folders load as plugins ("<name>@skills-dir") under the
// restriction: Claude Code 2.1.337 `oni` loads them as skills only and
// logs how many folders that is.
func (m *Module) skillsDirRoots(roots []extensions.Root, restrict bool) []extensions.Root {
	if !restrict {
		return roots
	}
	var out, user []extensions.Root
	for _, r := range roots {
		if r.Scope == extensions.ScopeUser {
			user = append(user, r)
			continue
		}
		out = append(out, r)
	}
	if n := len(extensions.SkillsDirPlugins(user)); n > 0 && m.app != nil {
		m.app.Logger().Debug(fmt.Sprintf("[skill-as-plugin] not loading plugins from %d folder(s) in your own skills directory (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG); they load as skills only", n))
	}
	return out
}
