package application

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
)

// ConfigCLIPermissionRules is Claude Code's command-line rule source
// (cliArg): --allowedTools and --disallowedTools, as session config
// {"allow": [rules…], "deny": [rules…]} in Claude Code's rule syntax.
// The rules are listed with scope "cli" (permissions.CLIScope) and are
// kept apart from the flag settings (--settings): under
// allowManagedPermissionRulesOnly the deny rules stay in effect and the
// allow rules do not, while every rule of --settings is ignored, as in
// Claude Code. Subagents inherit the key. Feature
// "cli_permission_rules".
const ConfigCLIPermissionRules = "cli_permission_rules"

type cliRuleLists struct {
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}

// cliRules parses a cli_permission_rules value into policy rules.
func cliRules(value, workspace, home string) ([]permissions.PolicyRule, error) {
	if value == "" {
		return nil, nil
	}
	var l cliRuleLists
	if err := json.Unmarshal([]byte(value), &l); err != nil {
		return nil, fmt.Errorf("cli_permission_rules must be {\"allow\": [...], \"deny\": [...]}: %v", err)
	}
	rc := permissions.RuleContext{WorkspaceRoot: workspace, Home: home}
	var out []permissions.PolicyRule
	for _, part := range []struct {
		list   []string
		effect permissions.Effect
		file   string
	}{{l.Deny, permissions.Deny, "--disallowedTools"}, {l.Allow, permissions.Allow, "--allowedTools"}} {
		for _, text := range part.list {
			rules, err := permissions.ParseRule(text, part.effect, rc)
			if err != nil {
				return nil, fmt.Errorf("cli_permission_rules: %q: %v", text, err)
			}
			for _, r := range rules {
				r.ID = settings.RuleID(settings.Scope(permissions.CLIScope), part.effect, text)
				r.Scope, r.File = permissions.CLIScope, part.file
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// validateCLIRules vets session.configure {cli_permission_rules}: the
// approver role (allow rules skip prompts) and valid rules.
func (m *settingsModule) validateCLIRules(ctx context.Context, c ConfigCheck) error {
	if !approverCaller(ctx) {
		return NewCodedError(codeDenied, "denied", "approver role required to set command-line permission rules")
	}
	m.forget()
	_, err := cliRules(c.Value, "", m.home)
	return err
}

// withCLIRules adds the session's command-line rules to its settings
// rules.
func (m *settingsModule) withCLIRules(ctx context.Context, sessionID, workspace string, rules []permissions.PolicyRule) []permissions.PolicyRule {
	sel := m.selection(ctx, sessionID)
	if sel.cliRules == "" {
		return rules
	}
	extra, err := cliRules(sel.cliRules, workspace, m.home)
	if err != nil || len(extra) == 0 {
		return rules
	}
	return append(append([]permissions.PolicyRule(nil), rules...), extra...)
}
