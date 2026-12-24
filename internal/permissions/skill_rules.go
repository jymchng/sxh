package permissions

import (
	"context"
	"encoding/json"
	"slices"
)

// Skill permissions (Claude Code 2.1.339, captured):
//
//   - a skill's or command's shell expansions ("!`cmd`") never prompt:
//     the call is checked with the skill's allowed-tools added, and a
//     result other than allow fails the expansion (WithoutPrompt);
//   - while a turn runs a skill, the skill's allowed-tools are allow
//     rules and its disallowed-tools deny rules of that turn and of the
//     subagents it starts (TurnRulesFunc).

type withoutPromptKey struct{}

// WithoutPrompt marks ctx as a call nobody is asked about: a verdict
// that would raise a prompt refuses the call with the question's text.
func WithoutPrompt(ctx context.Context) context.Context {
	return context.WithValue(ctx, withoutPromptKey{}, true)
}

func withoutPrompt(ctx context.Context) bool {
	v, _ := ctx.Value(withoutPromptKey{}).(bool)
	return v
}

// TurnRules are the rules a turn's skills add while it runs, in the
// settings syntax. Trusted lists those of Allow that come from a source
// which keeps its allowed-tools under allowManagedPermissionRulesOnly
// (command_rules.go); a rule that is not listed there grants nothing
// under that setting.
type TurnRules struct {
	Allow, Deny []string
	Trusted     []string
}

// TurnRulesFunc returns the rules a turn's skills add while it runs.
type TurnRulesFunc func(ctx context.Context, sessionID, turnID string) TurnRules

// SetTurnRules installs the source of the turns' skill rules.
func (s *Service) SetTurnRules(f TurnRulesFunc) { s.turnRules = f }

// skillRules parses a turn's skill rules as session rules of one
// evaluation. With managedOnly (allowManagedPermissionRulesOnly) the
// allow rules that are not trusted are NotInEffect; the deny rules stay.
func (s *Service) skillRules(ctx context.Context, sessionID, turnID string, rc RuleContext, managedOnly bool) []PolicyRule {
	if s.turnRules == nil {
		return nil
	}
	tr := s.turnRules(ctx, sessionID, turnID)
	var out []PolicyRule
	add := func(texts []string, effect Effect) {
		for _, text := range texts {
			rules, err := ParseRule(text, effect, rc)
			if err != nil {
				continue
			}
			for _, r := range rules {
				r.Source, r.ID = SourceSession, "skill:"+turnID
				r.NotInEffect = managedOnly && effect == Allow && !slices.Contains(tr.Trusted, text)
				out = append(out, r)
			}
		}
	}
	add(tr.Deny, Deny)
	add(tr.Allow, Allow)
	return out
}

// UserInteractionFunc reports whether a tool of a session always needs
// the user: an MCP tool whose server marks it with
// _meta["anthropic/requiresUserInteraction"]. Such a call asks in every
// permission mode, whatever rule would allow it (a deny rule still
// denies), as in Claude Code.
//
// input is the call's input: a tool may need the user for some calls
// only (McpEvents: a subscription, never a listing). reason, when not
// empty, is what the prompt says in place of "MCPTool requires
// permission." (McpEvents: Claude Code's "MCP event subscription: the
// server can start turns, …").
type UserInteractionFunc func(ctx context.Context, sessionID, tool string, input json.RawMessage) (needs bool, reason string)

// SetUserInteraction installs the source of that mark.
func (s *Service) SetUserInteraction(f UserInteractionFunc) { s.userInteraction = f }

// McpEventsTool is Claude Code 2.1.346's MCP events tool, whose
// subscriptions a person approves each time; McpEventsTitle is the
// title of that prompt.
const (
	McpEventsTool  = "McpEvents"
	McpEventsTitle = "MCP event subscription"
)

// FloorUserInteraction is the Verdict.Floor of such a call.
const FloorUserInteraction = "user_interaction"

// interactionFloor turns a verdict into the prompt such a tool needs.
func (s *Service) interactionFloor(ctx context.Context, sessionID, tool string, input json.RawMessage, v Verdict) Verdict {
	if s.userInteraction == nil || v.Effect == Deny || sessionID == "" {
		return v
	}
	needs, reason := s.userInteraction(ctx, sessionID, tool, input)
	if !needs {
		return v
	}
	v.Effect, v.Floor, v.Classify = Ask, FloorUserInteraction, false
	// What the model reads when nobody can answer (Claude Code -p,
	// captured: the tool is not called).
	v.Reason = "MCPTool requires permission."
	if reason != "" {
		v.Reason = reason
	}
	return v
}
