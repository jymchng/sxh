package builtin

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// SkillToolName is the name of the skill tool.
const SkillToolName = "Skill"

// LoadedSkill is what the skill tool returns for one skill.
type LoadedSkill struct {
	Name string
	// Prompt is the model-facing text: the skill's instructions with its
	// base directory.
	Prompt string
	Dir    string
	Path   string
	// Error, when set, is returned to the model as an error result: the
	// skill exists but could not be loaded (for example a shell command
	// of the skill was denied).
	Error string
	// Result, when set, replaces the instructions as the tool result: a
	// "context: fork" skill ran in a subagent and this is its result.
	Result *tools.Result
	// Followup, when set, is what follows the "Launching skill:" result
	// (Claude Code's skill content message); Prompt is the result
	// otherwise.
	Followup string
	// Source is the skill's origin as Claude Code labels it
	// ("projectSettings:<name>").
	Source string
	// AllowedTools are the skill's allowed-tools.
	AllowedTools int
	// Command says the name is a custom command's (a file of a
	// commands folder), which Claude Code shows with its slash.
	Command bool
}

// data describes the loaded skill for clients.
func (sk LoadedSkill) data() map[string]any {
	d := map[string]any{"name": sk.Name, "dir": sk.Dir, "path": sk.Path}
	if sk.AllowedTools > 0 {
		d["skill_tools"] = sk.AllowedTools
	}
	if sk.Command {
		d["skill_command"] = true
	}
	return d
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

// MCPSkillAbouter is optionally implemented by a SkillLoader: it
// describes, for the permission prompt, a skill an MCP server serves
// (nil for any other skill), and remembers the version the call's
// check saw so the load can confirm it.
type MCPSkillAbouter interface {
	MCPSkillAbout(ctx context.Context, name string) *tools.About
}

// NewSkillTool builds the skill tool over a loader. The extensions
// module provides it per session (it needs the session's skill set), so
// it is not part of RegisterAll.
func NewSkillTool(loader SkillLoader) tools.Tool { return &skillTool{loader: loader} }

type skillTool struct{ loader SkillLoader }

func (t *skillTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        SkillToolName,
		Description: ClaudeCodeDescription("Skill"),
		InputSchema: ClaudeCodeSchema("Skill"),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "skill|name",
	}
}

// CallAbout implements tools.CallAbouter: the prompt of a Skill call on
// a skill an MCP server serves names its version and server, and that of
// a skill that asks its name and description.
func (t *skillTool) CallAbout(ctx context.Context, input json.RawMessage) *tools.About {
	ma, ok := t.loader.(MCPSkillAbouter)
	if !ok {
		return nil
	}
	a, _ := skillArgs(input, false)
	name := strings.TrimPrefix(strings.TrimSpace(a.Name), "/")
	if name == "" {
		return nil
	}
	return ma.MCPSkillAbout(ctx, name)
}

// Summary implements tools.Summarizer.
func (t *skillTool) Summary(input json.RawMessage) string {
	a, _ := skillArgs(input, false)
	return "Skill(" + a.Name + ")"
}

func (t *skillTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	a, err := skillArgs(input, true)
	if err != nil {
		return tools.Result{}, err
	}
	a.Name = strings.TrimPrefix(strings.TrimSpace(a.Name), "/")
	if a.Name == "" {
		// Claude Code 2.1.358 (live).
		return tools.Result{Output: tools.ToolUseError("Invalid skill format: "), IsError: true}, nil
	}
	sk, ok := t.loader.Load(ctx, a.Name, a.Arguments)
	if !ok {
		// Claude Code 2.1.354 (live).
		return tools.Result{Output: tools.ToolUseError("Unknown skill: " + a.Name), IsError: true}, nil
	}
	if sk.Error != "" {
		return tools.Result{Output: sk.Error, IsError: true, Data: map[string]any{"name": sk.Name}}, nil
	}
	t.loader.Loaded(ctx, sk)
	if sk.Result != nil {
		return *sk.Result, nil
	}
	if sk.Followup != "" {
		// Claude Code 2.1.337: the result says the skill launched; its
		// content follows in the same message.
		return tools.Result{
			// The name as the model gave it (Claude Code 2.1.358, live: a
			// skill called by its display name is "launched" under it).
			Output: "Launching skill: " + a.Name, Followup: sk.Followup,
			Data: sk.data(),
		}, nil
	}
	return tools.Result{
		Output: sk.Prompt,
		Data:   sk.data(),
	}, nil
}

type skillInput struct {
	Name, Arguments string
}

// skillArgs reads skill's input: Claude Code's skill and args, or the
// older name and arguments.
func skillArgs(input json.RawMessage, strict bool) (skillInput, error) {
	var a struct {
		Skill     string `json:"skill"`
		Args      string `json:"args"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}
	var err error
	if strict {
		err = arg(input, &a)
	} else {
		_ = json.Unmarshal(input, &a)
	}
	out := skillInput{Name: a.Skill, Arguments: a.Args}
	if out.Name == "" {
		out.Name = a.Name
	}
	if out.Arguments == "" {
		out.Arguments = a.Arguments
	}
	return out, err
}
