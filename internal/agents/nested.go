package agents

import (
	"encoding/json"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// nestedFrontmatter holds the frontmatter keys whose values are YAML
// structures (Claude Code reads agent files with a YAML parser): hooks
// and mcpServers, converted to JSON.
type nestedFrontmatter struct {
	hooks, mcpServers json.RawMessage
	warnings          []string
}

// nestedKeys parses the frontmatter as YAML and returns hooks (a map of
// event to matcher groups, the settings format) and mcpServers (a list
// of server names and {name: config} maps), as JSON.
func nestedKeys(src string) (nestedFrontmatter, error) {
	var out nestedFrontmatter
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return out, fmt.Errorf("the frontmatter is not valid YAML: %v", err)
	}
	for k, v := range doc {
		switch strings.ToLower(k) {
		case "hooks":
			m, ok := jsonable(v).(map[string]any)
			if !ok {
				out.warnings = append(out.warnings, "frontmatter key \"hooks\" ignored: not a map of hook events")
				continue
			}
			out.hooks, _ = json.Marshal(m)
		case "mcpservers":
			list, ok := jsonable(v).([]any)
			if !ok {
				out.warnings = append(out.warnings, "frontmatter key \"mcpServers\" ignored: not a list")
				continue
			}
			var keep []any
			for _, item := range list {
				switch it := item.(type) {
				case string:
					if strings.TrimSpace(it) != "" {
						keep = append(keep, strings.TrimSpace(it))
					}
				case map[string]any:
					if len(it) == 1 {
						keep = append(keep, it)
						continue
					}
					b, _ := json.Marshal(it)
					out.warnings = append(out.warnings, fmt.Sprintf("invalid mcpServers item: %s", b))
				default:
					b, _ := json.Marshal(it)
					out.warnings = append(out.warnings, fmt.Sprintf("invalid mcpServers item: %s", b))
				}
			}
			if len(keep) > 0 {
				out.mcpServers, _ = json.Marshal(keep)
			}
		}
	}
	return out, nil
}

// jsonable turns YAML maps with non-string keys into JSON-ready values.
func jsonable(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = jsonable(x)
		}
		return t
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[fmt.Sprint(k)] = jsonable(x)
		}
		return m
	case []any:
		for i, x := range t {
			t[i] = jsonable(x)
		}
		return t
	}
	return v
}
