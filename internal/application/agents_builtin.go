package application

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/settings"
)

// GuideSetupFunc lists a session's commands and skills, its plugins'
// ones and its MCP servers for claude-code-guide's prompt (the
// extensions module).
type GuideSetupFunc func(ctx context.Context, sessionID string) (skills, pluginSkills []ccprompt.GuideCommand, mcpServers []string)

// SetGuideSetup installs the lookup behind claude-code-guide's "User's
// Current Configuration".
func (s *Services) SetGuideSetup(f GuideSetupFunc) {
	s.ext.mu.Lock()
	s.ext.guideSetup = f
	s.ext.mu.Unlock()
}

// builtinAgent completes a built-in definition for a child of parent
// (Claude Code 2.1.337's built-ins): the guide's prompt from the user's
// setup and the search tools, statusline-setup's from sxh's settings
// folder, and the models "haiku" and "sonnet" (builtinAgentModel).
func (m *AgentsModule) builtinAgent(ctx context.Context, parent *session.Session, cfg map[string]string, def agents.Definition) agents.Definition {
	switch def.Name {
	case agents.Guide:
		search := m.s.searchToolsOn(parent)
		if !search {
			def.Tools = []string{"Bash", "Read", "WebFetch", "WebSearch"}
		}
		def.SystemPrompt = ccprompt.GuidePrompt(m.guideContext(ctx, parent, search))
	case agents.Statusline:
		def.SystemPrompt = ccprompt.StatuslinePrompt(shownDir(settings.UserConfigDir()))
	}
	def.Model = m.builtinAgentModel(parent, cfg, def.Model)
	if def.Name == agents.Explore && def.Model == "" && m.onFable(ctx, parent, cfg) {
		def.Model = "opus"
	}
	return def
}

// onFable reports a child that would inherit a Fable or Mythos model of
// an anthropic provider: Claude Code runs Explore on Opus then
// (2.1.353 and 2.1.354, probes of 2026-12-22: Fable 5.1 and 5.2, Mythos
// 5.2; the other built-ins and an Explore call that names a model keep
// theirs).
func (m *AgentsModule) onFable(ctx context.Context, parent *session.Session, cfg map[string]string) bool {
	provName, model := m.s.ModelSelection(&session.Session{ID: parent.ID, WorkspacePath: parent.WorkspacePath, Config: cfg})
	if m.s.ProviderType(provName) != "anthropic" {
		return false
	}
	id := claudemodel.Canonical(m.s.canonicalModel(ctx, provName, model))
	return strings.HasPrefix(id, "claude-fable-") || strings.HasPrefix(id, "claude-mythos-")
}

// builtinAgentModel resolves the built-ins' Claude Code aliases: "haiku"
// is the small, fast model (smallFastModel), "sonnet" Claude Code's
// latest Sonnet on an anthropic provider; elsewhere they inherit.
func (m *AgentsModule) builtinAgentModel(parent *session.Session, cfg map[string]string, model string) string {
	if model != "haiku" && model != "sonnet" {
		return model
	}
	provName, current := m.s.ModelSelection(&session.Session{ID: parent.ID, WorkspacePath: parent.WorkspacePath, Config: cfg})
	prov, err := m.s.provReg.Get(provName)
	if err != nil || providerKind(prov) != "anthropic" {
		return ""
	}
	restricted := m.s.modelRule(parent) != nil
	if model == "sonnet" {
		if restricted {
			return model // the family's newest allowed model (childModel)
		}
		return claudemodel.FamilyModel("sonnet")
	}
	if fast := m.s.smallFastModel(context.Background(), parent, prov, provName, current); fast != current {
		if restricted && !m.s.settingsModelAllowed(parent, fast) {
			return model
		}
		return fast
	}
	return ""
}

// guideContext is claude-code-guide's view of the parent's setup.
func (m *AgentsModule) guideContext(ctx context.Context, parent *session.Session, search bool) ccprompt.GuideContext {
	c := ccprompt.GuideContext{SearchTools: search, SettingsFile: shownDir(settings.UserConfigDir()) + "/settings.json"}
	m.s.ext.mu.RLock()
	f := m.s.ext.guideSetup
	m.s.ext.mu.RUnlock()
	if f != nil {
		c.Skills, c.PluginSkills, c.MCPServers = f(ctx, parent.ID)
	}
	for _, d := range m.SessionDefinitions(ctx, parent.ID, parent.WorkspacePath).Definitions {
		if d.Source != agents.SourceBuiltin {
			c.Agents = append(c.Agents, [2]string{d.Name, d.Description})
		}
	}
	if snap := m.s.sessionSettings(ctx, parent.ID, parent.WorkspacePath); snap != nil {
		for k := range snap.Tree {
			c.SettingsKeys = append(c.SettingsKeys, k)
		}
		sort.Strings(c.SettingsKeys)
		c.FeedbackOff = feedbackOff(snap.Map(settings.KeyEnv))
	} else {
		c.FeedbackOff = feedbackOff(nil)
	}
	return c
}

// feedbackOff reports whether /feedback is switched off, as Claude Code
// 2.1.351 switches it off (live, 2026-12-20): DISABLE_FEEDBACK_COMMAND,
// DISABLE_BUG_COMMAND or CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC set to
// a true value, in the settings' env or the process environment (the
// TUI's /feedback reads the same three, internal/tui/app
// feedbackOffVars).
func feedbackOff(settingsEnv map[string]string) bool {
	fromSettings := envx.Aliased(envx.Map(settingsEnv))
	for _, n := range []string{"DISABLE_FEEDBACK_COMMAND", "DISABLE_BUG_COMMAND", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"} {
		v, _ := fromSettings(n)
		if v == "" {
			v = envx.Get(n)
		}
		switch v {
		case "1", "true", "TRUE", "True", "yes", "on":
			return true
		}
	}
	return false
}

// shownDir writes a folder as Claude Code shows its configuration
// folder: under the home folder with "~", forward slashes.
func shownDir(dir string) string {
	if dir == "" {
		return "~/.sxh"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			dir = "~/" + rel
		}
	}
	return filepath.ToSlash(dir)
}
