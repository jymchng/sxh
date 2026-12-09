package agents

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// SourceFlag marks the agents a session was given as JSON (Claude Code's
// --agents). They take precedence over the files.
const SourceFlag = "flag"

// jsonAgent is one entry of Claude Code's --agents JSON.
type jsonAgent struct {
	Description     string          `json:"description"`
	Prompt          string          `json:"prompt"`
	Tools           json.RawMessage `json:"tools"`
	DisallowedTools json.RawMessage `json:"disallowedTools"`
	Model           string          `json:"model"`
	PermissionMode  string          `json:"permissionMode"`
	Effort          json.RawMessage `json:"effort"`
	Memory          string          `json:"memory"`
	Color           string          `json:"color"`
	Background      bool            `json:"background"`
	MCPServers      json.RawMessage `json:"mcpServers"`
	Hooks           json.RawMessage `json:"hooks"`
	MaxTurns        int             `json:"maxTurns"`
	AutoCompact     int             `json:"autoCompactWindow"`
	Skills          []string        `json:"skills"`
	InitialPrompt   string          `json:"initialPrompt"`
	OmitClaudeMd    bool            `json:"omitClaudeMd"`
	Isolation       string          `json:"isolation"`
}

// ParseJSONAgents parses Claude Code's --agents JSON: an object of agent
// name to {description, prompt, tools?, disallowedTools?, model?,
// permissionMode?, effort?, memory?, color?}. description and prompt
// are required.
func ParseJSONAgents(data []byte) ([]Definition, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("agents JSON must be an object of agent definitions: %v", err)
	}
	names := make([]string, 0, len(raw))
	for n := range raw {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []Definition
	for _, name := range names {
		var a jsonAgent
		if err := json.Unmarshal(raw[name], &a); err != nil {
			return nil, fmt.Errorf("agent %q: %v", name, err)
		}
		if strings.HasPrefix(name, "-") {
			return nil, fmt.Errorf("%s: agent names must not start with '-'", name)
		}
		if p := nameProblem(name); p != "" {
			return nil, fmt.Errorf("agent %q: %s", name, p)
		}
		if strings.TrimSpace(a.Description) == "" {
			return nil, fmt.Errorf("agent %q: description is required", name)
		}
		if strings.TrimSpace(a.Prompt) == "" {
			return nil, fmt.Errorf("agent %q: prompt is required", name)
		}
		d := Definition{Name: name, Description: a.Description, SystemPrompt: strings.TrimSpace(a.Prompt),
			Model: a.Model, PermissionMode: a.PermissionMode, Background: a.Background, Source: SourceFlag,
			InitialPrompt: strings.TrimSpace(a.InitialPrompt), OmitClaudeMd: a.OmitClaudeMd}
		if ValidColor(a.Color) {
			d.Color = a.Color
		}
		if a.MaxTurns < 0 {
			return nil, fmt.Errorf("agent %q: maxTurns must be a positive integer", name)
		}
		d.MaxTurns = a.MaxTurns
		if a.AutoCompact != 0 && a.AutoCompact < MinAutoCompactWindow {
			return nil, fmt.Errorf("agent %q: autoCompactWindow must be at least %d", name, MinAutoCompactWindow)
		}
		d.AutoCompactWindow = a.AutoCompact
		d.Skills = a.Skills
		switch a.Isolation {
		case "", "worktree", "remote":
			d.Isolation = a.Isolation
		default:
			return nil, fmt.Errorf("agent %q: isolation must be worktree or remote", name)
		}
		if len(a.Hooks) > 0 && string(a.Hooks) != "null" {
			var m map[string]json.RawMessage
			if json.Unmarshal(a.Hooks, &m) != nil {
				return nil, fmt.Errorf("agent %q: hooks must be an object of hook events", name)
			}
			d.Hooks = a.Hooks
		}
		if len(a.MCPServers) > 0 && string(a.MCPServers) != "null" {
			var l []json.RawMessage
			if json.Unmarshal(a.MCPServers, &l) != nil {
				return nil, fmt.Errorf("agent %q: mcpServers must be a list", name)
			}
			d.MCPServers = a.MCPServers
		}
		if strings.EqualFold(d.Model, "inherit") {
			d.Model = ""
		}
		var err error
		if d.Tools, err = toolList(a.Tools); err != nil {
			return nil, fmt.Errorf("agent %q: tools: %v", name, err)
		}
		if d.DisallowedTools, err = toolList(a.DisallowedTools); err != nil {
			return nil, fmt.Errorf("agent %q: disallowedTools: %v", name, err)
		}
		if len(a.Effort) > 0 {
			var s string
			if json.Unmarshal(a.Effort, &s) == nil {
				d.Effort = strings.ToLower(s)
			} else {
				d.Effort = strings.Trim(string(a.Effort), `"`)
			}
		}
		switch mem := strings.ToLower(a.Memory); mem {
		case "", "none":
		case "user", "project", "local":
			d.Memory = mem
		default:
			return nil, fmt.Errorf("agent %q: memory must be user, project or local", name)
		}
		out = append(out, d)
	}
	return out, nil
}

// toolList reads a list of tool names or a comma-separated string.
func toolList(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("must be a list of tool names")
	}
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			list = append(list, t)
		}
	}
	return list, nil
}

// Overlay puts defs over set: a definition with an existing name
// replaces it (the replaced one moves to Shadowed).
func Overlay(set Set, defs []Definition) Set {
	for _, d := range defs {
		replaced := false
		for i, old := range set.Definitions {
			if old.Name == d.Name {
				if old.Source == SourceManaged {
					// Managed definitions win over --agents (Claude Code).
					set.Shadowed = append(set.Shadowed, d)
					replaced = true
					break
				}
				set.Shadowed = append(set.Shadowed, old)
				set.Definitions[i] = d
				replaced = true
				break
			}
		}
		if !replaced {
			set.Definitions = append(set.Definitions, d)
		}
	}
	sort.SliceStable(set.Definitions, func(i, j int) bool { return set.Definitions[i].Name < set.Definitions[j].Name })
	return set
}
