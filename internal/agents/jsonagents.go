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
		if !ValidName(name) {
			return nil, fmt.Errorf("agent %q: invalid name (lowercase letters, digits, '-' and '_')", name)
		}
		if strings.TrimSpace(a.Description) == "" {
			return nil, fmt.Errorf("agent %q: description is required", name)
		}
		if strings.TrimSpace(a.Prompt) == "" {
			return nil, fmt.Errorf("agent %q: prompt is required", name)
		}
		d := Definition{Name: name, Description: a.Description, SystemPrompt: strings.TrimSpace(a.Prompt),
			Model: a.Model, PermissionMode: a.PermissionMode, Color: a.Color, Background: a.Background, Source: SourceFlag}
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
