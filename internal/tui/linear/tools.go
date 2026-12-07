package linear

import "encoding/json"

// toolDisplay maps daemon tool names to the display names used across the
// UI (Claude Code grammar) and extracts the header argument.
func toolDisplay(name string, args []byte) (title, arg string) {
	var in map[string]any
	_ = json.Unmarshal(args, &in)
	str := func(k string) string {
		s, _ := in[k].(string)
		return s
	}
	switch name {
	case "Bash":
		return "Bash", str("command")
	case "Read":
		return "Read", str("path")
	case "Write":
		return "Write", str("path")
	case "Edit":
		return "Update", str("path")
	case "list_directory":
		return "List", str("path")
	case "Glob":
		return "Search", str("pattern")
	case "NotebookEdit":
		p := str("notebook_path")
		if p == "" {
			p = str("path")
		}
		if id := str("cell_id"); id != "" {
			p += "@" + id
		}
		return "Edit Notebook", p
	case "Grep":
		if p := str("pattern"); p != "" {
			return "Grep", p
		}
		return "Grep", str("query")
	case "WebFetch":
		return "Fetch", str("url")
	case "WebSearch":
		if q := str("query"); q != "" {
			return "Web Search", `"` + q + `"`
		}
		return "Web Search", ""
	}
	if len(args) > 0 && string(args) != "null" && string(args) != "{}" {
		return name, string(args)
	}
	return name, ""
}
