package events

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	s, _ := host.Spec("skill.prompt")
	s.Pinned = []string{"skill", "source", "pluginName", "path", "frontmatterProblem"}
	s.Validate = func(r host.Value) error {
		if _, ok := field(r, "text").(string); !ok {
			return fmt.Errorf("text is not a string")
		}
		return nil
	}
	host.RegisterEvent(s)
}

// skillSource is a skill's source in Claude Code's words (SkillSource).
func skillSource(s extensions.Skill) (source, plugin string) {
	if p, ok := strings.CutPrefix(s.Source, "plugin:"); ok {
		return "plugin", p
	}
	switch s.Scope {
	case extensions.ScopeUser:
		return "userSettings", ""
	case extensions.ScopeProject:
		return "projectSettings", ""
	case extensions.ScopeManaged:
		return "policySettings", ""
	case extensions.ScopeMCP:
		return "mcp", ""
	}
	return "built-in", ""
}

// frontmatterOf reads a skill file's frontmatter as its author wrote it
// (a list key as a list, a scalar as a string).
func frontmatterOf(path string) *jsrt.Object {
	out := jsrt.NewObject()
	if path == "" {
		return out
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	fm, _ := extensions.ParseFrontmatter(string(b))
	for k, v := range fm {
		switch len(v) {
		case 0:
			out.Set(k, nil)
		case 1:
			out.Set(k, v[0])
		default:
			list := make([]any, len(v))
			for i, x := range v {
				list[i] = x
			}
			out.Set(k, list)
		}
	}
	return out
}

// modsSkillPrompt is extensions.ModsSkillPrompt: skill.prompt over an
// expanded skill prompt.
func modsSkillPrompt(ctx context.Context, sessionID string, s extensions.Skill, _ string, text string) string {
	h, agentID := hooked(ctx, sessionID, "skill.prompt")
	if h == nil {
		return text
	}
	source, plugin := skillSource(s)
	e := jsrt.NewObject("skill", s.Name, "text", text, "frontmatter", frontmatterOf(s.Path), "source", source)
	if plugin != "" {
		e.Set("pluginName", plugin)
	}
	if s.Path != "" {
		e.Set("path", s.Path)
	}
	r, err := h.Dispatch(ctx, host.Event{Name: "skill.prompt", Input: e, AgentID: agentID, Core: func(_ context.Context, e host.Value) (host.Value, error) {
		return jsrt.NewObject("text", jsrt.StringField(e, "text")), nil
	}})
	if err != nil {
		return text
	}
	if t, ok := field(r, "text").(string); ok {
		return t
	}
	return text
}
