package application

import (
	"context"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
)

// The Agent tool's model parameter (AGENT-30..33), as Claude Code
// 2.1.337 offers it: one of the aliases sonnet, opus, haiku and fable.
// The child's model is, in order of precedence, the call's model, the
// agent definition's model, the configured default subagent model
// (agents.subagent_model, SXH_SUBAGENT_MODEL, Claude Code's
// CLAUDE_CODE_SUBAGENT_MODEL) and the parent's model. A fork always
// runs on its parent's model.
//
// An alias is mapped to a model of the session's provider:
//
//  1. the provider's own models[].aliases, when one of its models
//     declares the alias (any provider kind);
//  2. on an anthropic provider, ANTHROPIC_DEFAULT_<ALIAS>_MODEL
//     (SXH_ANTHROPIC_DEFAULT_<ALIAS>_MODEL), else Claude Code's alias
//     table (claudeCodeAliases);
//  3. on any other provider, nothing: the child inherits the parent's
//     model.
//
// A name that is not an alias (a model id, "inherit", a provider/model
// reference) is used as it is; "inherit" and "default" mean the parent's.

// AgentModelAliases are the values of the Agent tool's model enum.
var AgentModelAliases = []string{"sonnet", "opus", "haiku", "fable"}

// claudeCodeAliases is Claude Code 2.1.337's model catalog alias table
// (aliases.<alias>.default: the Anthropic API's model of each alias).
var claudeCodeAliases = map[string]string{
	"opus":   "claude-opus-5-5",
	"sonnet": "claude-sonnet-5-5",
	"haiku":  firstPartyHaiku,
	"fable":  "claude-fable-5-2",
}

// isAgentModelAlias reports whether name is one of the Agent tool's
// aliases (any case).
func isAgentModelAlias(name string) bool {
	_, ok := claudeCodeAliases[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// inheritsModel reports a model choice that means the parent's model.
func inheritsModel(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "inherit", "default":
		return true
	}
	return false
}

// subagentModelChoice picks the model a child asks for, by precedence:
// the call's, the definition's, the configured default subagent model.
// "" means the parent's model. With agents.subagent_model_force (Claude
// Code's CLAUDE_CODE_SUBAGENT_MODEL_FORCE) the call's and the
// definition's models are ignored, except a call's "inherit".
func (m *AgentsModule) subagentModelChoice(call, def string) string {
	if m.s.cfg.Agents.SubagentModelForce {
		if strings.EqualFold(strings.TrimSpace(call), "inherit") {
			return ""
		}
		call, def = "", ""
	}
	for _, c := range []string{call, def, m.s.cfg.Agents.SubagentModel} {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if inheritsModel(c) {
			return ""
		}
		return c
	}
	return ""
}

// agentModel maps a model choice onto the child's provider: an alias to
// a model id ("" when the provider has no model for it: inherit), any
// other name unchanged. cfg is the child's configuration so far (the
// parent's provider and model).
func (s *Services) agentModel(ctx context.Context, sess *session.Session, cfg map[string]string, choice string) string {
	choice = strings.TrimSpace(choice)
	if inheritsModel(choice) {
		return ""
	}
	if !isAgentModelAlias(choice) {
		return choice
	}
	alias := strings.ToLower(choice)
	provName, _ := s.ModelSelection(&session.Session{ID: sess.ID, WorkspacePath: sess.WorkspacePath, Config: cfg})
	return s.aliasModel(ctx, provName, alias)
}

// aliasModel is the model of a Claude Code alias on provider provName
// ("" = none: inherit).
func (s *Services) aliasModel(ctx context.Context, provName, alias string) string {
	if pc, ok := s.cfg.Providers.Registry[provName]; ok {
		for _, mc := range pc.Models {
			for _, a := range mc.Aliases {
				if strings.EqualFold(a, alias) {
					return mc.ID
				}
			}
		}
	}
	prov, err := s.provReg.Get(provName)
	if err != nil || providerKind(prov) != "anthropic" {
		return ""
	}
	lookup := netx.LookupFor(ctx)
	if v, ok := lookup("SXH_ANTHROPIC_DEFAULT_" + strings.ToUpper(alias) + "_MODEL"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return claudeCodeAliases[alias]
}

// NoLargeModelText is Claude Code 2.1.337's refusal of a subagent under
// CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS when no larger model is
// available (bundle EAt).
const NoLargeModelText = "The subagent was not started: no model larger than Sonnet is available for it."

// smallModelRE is Claude Code's test of a small model (bundle ZAe).
var smallModelRE = regexp.MustCompile(`(?i)sonnet|haiku`)

// smallModel reports whether model of provider provName is small: its
// id or its configured display name says sonnet or haiku.
func (s *Services) smallModel(provName, model string) bool {
	if smallModelRE.MatchString(model) {
		return true
	}
	if pc, ok := s.cfg.Providers.Registry[provName]; ok {
		for _, mc := range pc.Models {
			if mc.ID == model && smallModelRE.MatchString(mc.Display) {
				return true
			}
		}
	}
	return false
}

// largeEnoughModel applies agents.subagent_no_small_models to a child's
// configuration (Claude Code's Wjt): a small model is replaced by the
// provider's opus, else the parent's model, whichever is not small. id
// is the replacement ("" = keep); ok is false when every candidate is
// small (the subagent is not started).
func (s *Services) largeEnoughModel(ctx context.Context, parent *session.Session, cfg map[string]string) (id string, ok bool) {
	if !s.cfg.Agents.SubagentNoSmallModels {
		return "", true
	}
	prov, model := s.ModelSelection(&session.Session{ID: parent.ID, WorkspacePath: parent.WorkspacePath, Config: cfg})
	if !s.smallModel(prov, model) {
		return "", true
	}
	_, parentModel := s.ModelSelection(parent)
	for _, c := range []string{s.aliasModel(ctx, prov, "opus"), parentModel} {
		if c != "" && !s.smallModel(prov, c) {
			return c, true
		}
	}
	return "", false
}
