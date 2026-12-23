package application

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/session"
)

// Main-thread agent (setting "agent", Claude Code 2.1.337; sxh --agent
// writes it to the flag scope): the session's own thread runs as the
// named agent definition, built-in or custom. Its system prompt replaces
// the base system prompt (the instruction, memory and other sections
// still follow, and append_system_prompt is still added), its tools and
// disallowedTools restrict the session's tools, its model applies unless
// the session chose one, and its effort and memory apply as they do for
// a subagent of that type. Subagent sessions are not affected: they run
// their own definition. A name that matches no definition is ignored (a
// warning is logged) and the session runs with the default behaviour.

// mainAgent returns the definition the "agent" setting selects for a
// session (ok=false when none applies).
func (s *Services) mainAgent(ctx context.Context, sess *session.Session) (agents.Definition, bool) {
	if sess == nil || sess.Kind == session.KindSubagent {
		return agents.Definition{}, false
	}
	name, _ := s.sessionSettings(ctx, sess.ID, sess.WorkspacePath).String("agent")
	name = strings.TrimSpace(name)
	if name == "" {
		return agents.Definition{}, false
	}
	am, ok := s.Module(AgentsModuleName).(*AgentsModule)
	if !ok {
		return agents.Definition{}, false
	}
	def, ok := am.SessionDefinitions(ctx, sess.ID, sess.WorkspacePath).Get(name)
	if !ok {
		// A definition the session does not list (claude-code-guide in
		// print mode) can still be its main agent.
		def, ok = am.Definitions(ctx, sess.WorkspacePath).Get(name)
	}
	if !ok {
		s.log.Warn("agents: the agent setting names no agent definition; using the default behaviour", "session", sess.ID, "agent", name)
	}
	return def, ok
}

// withMainAgent returns sess with the main-thread agent's model, effort
// and memory applied to its config (a copy; sess is not modified), and
// the agent's system prompt ("" when none applies).
func (s *Services) withMainAgent(sess *session.Session) (*session.Session, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	def, ok := s.mainAgent(ctx, sess)
	if !ok {
		return sess, ""
	}
	cp := *sess
	cp.Config = make(map[string]string, len(sess.Config)+3)
	for k, v := range sess.Config {
		cp.Config[k] = v
	}
	if m := strings.TrimSpace(def.Model); m != "" && m != "inherit" && cp.Config[ConfigModel] == "" {
		cp.Config[ConfigModel] = m
	}
	if def.Effort != "" && cp.Config[ConfigEffort] == "" && s.knownEffort(def.Effort) {
		cp.Config[ConfigEffort] = def.Effort
	}
	if def.Memory != "" && cp.Config[ConfigAgentMemory] == "" {
		cp.Config[ConfigAgentMemory] = def.Name + ":" + def.Memory
	}
	p := def.SystemPrompt
	if len(p) > maxSystemPrompt {
		p = p[:maxSystemPrompt]
	}
	if def.Source == agents.SourceBuiltin {
		// Claude Code 2.1.354 (live, --agent claude and Explore): under
		// -p a built-in agent keeps the default prompt and brings its
		// tools and model alone; in the terminal the claude agent's text
		// follows the default prompt and another's replaces it.
		if sess.Config[ConfigEntrypoint] == EntrypointHeadless {
			return &cp, ""
		}
		if def.AppendPrompt {
			cp.Config[ConfigAppendSystemPrompt] = joinAppend(p, cp.Config[ConfigAppendSystemPrompt])
			return &cp, ""
		}
	}
	return &cp, p
}

// withInitialPrompt prepends the main-thread agent's initialPrompt to the
// session's first user input (Claude Code: "Auto-submitted as the first
// user turn when this agent is the main thread agent ... Prepended to
// any user-provided prompt").
func (s *Services) withInitialPrompt(ctx context.Context, sess *session.Session, opts SubmitOptions) string {
	if opts.Source != SourceUser || opts.Command != nil || sess.Kind == session.KindSubagent {
		return opts.Input
	}
	def, ok := s.mainAgent(ctx, sess)
	if !ok || strings.TrimSpace(def.InitialPrompt) == "" {
		return opts.Input
	}
	if prev, err := s.repos.Turns.ListBySessionTx(ctx, s.db.SQL(), sess.ID, 1); err != nil || len(prev) > 0 {
		return opts.Input
	}
	if strings.TrimSpace(opts.Input) == "" {
		return def.InitialPrompt
	}
	return def.InitialPrompt + "\n\n" + opts.Input
}

// mainAgentTypes returns the agent types the session's main-thread
// agent may launch (`tools: Agent(worker, researcher)`; Claude Code
// honours the list only for the main-thread agent); nil allows every
// type.
func (m *AgentsModule) mainAgentTypes(ctx context.Context, sess *session.Session) []string {
	def, ok := m.s.mainAgent(ctx, sess)
	if !ok {
		return nil
	}
	return agents.AllowedAgentTypes(def.Tools)
}

// typeAllowed reports whether typ is in allowed (nil allows all).
func typeAllowed(allowed []string, typ string) bool {
	return allowed == nil || slices.Contains(allowed, typ)
}
