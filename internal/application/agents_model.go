package application

import (
	"context"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/claudemodel"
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
//     table (claudemodel.FamilyModel);
//  3. on any other provider, nothing: the child inherits the parent's
//     model.
//
// A name that is not an alias (a model id, "inherit", a provider/model
// reference) is used as it is; "inherit" and "default" mean the parent's.

// AgentModelAliases are the values of the Agent tool's model enum.
var AgentModelAliases = []string{"sonnet", "opus", "haiku", "fable"}

// isAgentModelAlias reports whether name is one of the Agent tool's
// aliases (any case): Claude Code's family aliases, whose models are
// claudemodel.FamilyModel.
func isAgentModelAlias(name string) bool { return claudemodel.IsFamily(name) }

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

// childModel is the model a child of parent asks for (subagentModelChoice)
// on its provider, "" for the parent's, and the family alias that chose
// it. cfg is the child's configuration so far. Under availableModels or
// deniedModels a choice that is not allowed gives the newest allowed
// model of its family, else the configured default subagent model when
// that is allowed, else the parent's model; a definition's model is not
// tried after the call's (Claude Code 2.1.354).
func (m *AgentsModule) childModel(ctx context.Context, parent *session.Session, cfg map[string]string, call, def string) (id, alias string) {
	choice := m.subagentModelChoice(call, def)
	if choice == "" {
		return "", ""
	}
	id = m.s.agentModel(ctx, parent, cfg, choice)
	rule := m.s.modelRule(parent)
	if rule == nil {
		if id != "" && isAgentModelAlias(choice) {
			alias = strings.ToLower(choice)
		}
		return id, alias
	}
	prov, _ := m.s.ModelSelection(&session.Session{ID: parent.ID, WorkspacePath: parent.WorkspacePath, Config: cfg})
	for _, c := range []string{choice, strings.TrimSpace(m.s.cfg.Agents.SubagentModel)} {
		if inheritsModel(c) {
			break
		}
		id := m.s.agentModel(ctx, parent, cfg, c)
		if id == "" {
			continue
		}
		want := m.s.canonicalModel(ctx, prov, id)
		switch use := rule.agent(prov, c, want); use {
		case "":
		case want:
			if isAgentModelAlias(c) {
				alias = strings.ToLower(c)
			}
			return id, alias
		default:
			return use, ""
		}
	}
	return "", ""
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
	return s.aliasModelFor(ctx, provName, alias, false)
}

// aliasModelFor is aliasModel in or out of plan mode: in plan mode a
// mode-dependent alias (opusplan, opusplan[1m], haiku) names its plan
// model.
func (s *Services) aliasModelFor(ctx context.Context, provName, alias string, plan bool) string {
	// The provider's own models: the alias as written, else its family
	// ("opus" serves best and opus[1m]), as the catalogue resolves it.
	family, _ := strings.CutSuffix(claudemodel.AliasFor(alias, plan), claudemodel.Long)
	names := []string{alias, family}
	if plan && claudemodel.ModeDependent(alias) {
		names = names[1:]
	}
	if pc, ok := s.cfg.Providers.Registry[provName]; ok {
		for _, want := range names {
			for _, mc := range pc.Models {
				for _, a := range mc.Aliases {
					if want != "" && strings.EqualFold(a, want) {
						return mc.ID
					}
				}
			}
		}
	}
	prov, err := s.provReg.Get(provName)
	if err != nil || providerKind(prov) != "anthropic" {
		return ""
	}
	// ANTHROPIC_DEFAULT_<FAMILY>_MODEL or Claude Code's table.
	id, _ := claudemodel.ResolveAlias(alias, plan, netx.LookupFor(ctx))
	return id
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
	opus := s.AllowedModel(parent, prov, "opus", s.aliasModel(ctx, prov, "opus"))
	for _, c := range []string{opus, parentModel} {
		if c != "" && !s.smallModel(prov, c) {
			return c, true
		}
	}
	return "", false
}
