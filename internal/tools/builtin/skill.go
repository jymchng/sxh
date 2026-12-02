package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// SkillToolName is the name of the skill tool.
const SkillToolName = "skill"

// LoadedSkill is what the skill tool returns for one skill.
type LoadedSkill struct {
	Name string
	// Prompt is the model-facing text: the skill's instructions with its
	// base directory.
	Prompt string
	Dir    string
	Path   string
}

// SkillLoader resolves skills for one session. Load returns ok=false
// for an unknown skill (or one the model may not invoke); Names lists
// the skills the model may load.
type SkillLoader interface {
	Load(ctx context.Context, name, arguments string) (LoadedSkill, bool)
	Names() []string
	// Loaded is called after a successful load (durable skill.loaded).
	Loaded(ctx context.Context, skill LoadedSkill)
}

// NewSkillTool builds the skill tool over a loader. The extensions
// module provides it per session (it needs the session's skill set), so
// it is not part of RegisterAll.
func NewSkillTool(loader SkillLoader) tools.Tool { return &skillTool{loader: loader} }

type skillTool struct{ loader SkillLoader }

func (t *skillTool) Definition() tools.Definition {
	return tools.Definition{
		Name: SkillToolName,
		Description: "Load a skill: packaged instructions for a specific kind of task. " +
			"Call it with the name of a skill from the Skills list in the system prompt before doing a task the skill covers. " +
			"Returns the skill's instructions and the directory holding its scripts and reference files.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` +
			`"name":{"type":"string","description":"Skill name exactly as listed"},` +
			`"arguments":{"type":"string","description":"Optional arguments passed to the skill"}},` +
			`"required":["name"],"additionalProperties":false}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "name",
	}
}

// Summary implements tools.Summarizer.
func (t *skillTool) Summary(input json.RawMessage) string {
	var a struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(input, &a)
	return "Skill(" + a.Name + ")"
}

func (t *skillTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	a.Name = strings.TrimPrefix(strings.TrimSpace(a.Name), "/")
	if a.Name == "" {
		return tools.Result{}, fmt.Errorf("name is required")
	}
	sk, ok := t.loader.Load(ctx, a.Name, a.Arguments)
	if !ok {
		names := t.loader.Names()
		sort.Strings(names)
		msg := fmt.Sprintf("unknown skill %q", a.Name)
		if len(names) > 0 {
			msg += "; available skills: " + strings.Join(names, ", ")
		} else {
			msg += "; no skills are available in this session"
		}
		return tools.Result{Output: msg, IsError: true}, nil
	}
	t.loader.Loaded(ctx, sk)
	return tools.Result{
		Output: sk.Prompt,
		Data:   map[string]any{"name": sk.Name, "dir": sk.Dir, "path": sk.Path},
	}, nil
}
