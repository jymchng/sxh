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
	case "execute_shell":
		return "Bash", str("command")
	case "read_file":
		return "Read", str("path")
	case "write_file":
		return "Write", str("path")
	case "edit_file":
		return "Update", str("path")
	case "list_directory":
		return "List", str("path")
	case "search_files":
		return "Search", str("pattern")
	case "notebook_edit":
		p := str("notebook_path")
		if p == "" {
			p = str("path")
		}
		if id := str("cell_id"); id != "" {
			p += "@" + id
		}
		return "Edit Notebook", p
	case "search_text":
		if p := str("pattern"); p != "" {
			return "Grep", p
		}
		return "Grep", str("query")
	case "web_fetch":
		return "Fetch", str("url")
	case "web_search":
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
