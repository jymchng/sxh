package app

import (
	"encoding/json"
	"fmt"

	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Transcript rows of Artifact and DesignSync (ART-12, DSYNC-06):
// Claude Code's tool-use summaries in the parentheses, the default
// result preview below.
func init() {
	transcript.RegisterTool("Artifact", transcript.ToolRenderer{Title: "Artifact", Arg: artifactArg})
	transcript.RegisterTool("DesignSync", transcript.ToolRenderer{Title: "Design", Arg: designArg})
}

func artifactArg(args json.RawMessage) string {
	var in struct {
		Action, URL, FilePath, Path, DBOp, Collection, DocID string
	}
	var raw map[string]any
	_ = json.Unmarshal(args, &raw)
	str := func(k string) string { s, _ := raw[k].(string); return s }
	in.Action, in.URL, in.FilePath, in.Path = str("action"), str("url"), str("file_path"), str("path")
	in.DBOp, in.Collection, in.DocID = str("db_op"), str("collection"), str("doc_id")
	switch in.Action {
	case "", "publish":
		if in.URL != "" {
			return in.FilePath + " → " + in.URL
		}
		return in.FilePath
	case "list", "list_types", "status":
		return in.Action
	case "read_file":
		return "read_file " + in.Path + " · " + in.URL
	case "read_db", "write_db":
		target := in.Collection
		if in.DocID != "" {
			target += "/" + in.DocID
		}
		return fmt.Sprintf("%s %s %s · %s", in.Action, in.DBOp, target, in.URL)
	}
	return in.Action + " " + in.URL
}

func designArg(args json.RawMessage) string {
	var in struct {
		Method    string   `json:"method"`
		ProjectID string   `json:"projectId"`
		Path      string   `json:"path"`
		Name      string   `json:"name"`
		Files     []any    `json:"files"`
		Paths     []string `json:"paths"`
		Assets    []any    `json:"assets"`
	}
	_ = json.Unmarshal(args, &in)
	n := func(k int, w string) string {
		if k == 1 {
			return fmt.Sprintf("%d %s", k, w)
		}
		return fmt.Sprintf("%d %ss", k, w)
	}
	switch in.Method {
	case "list_projects":
		return "List design-system projects"
	case "get_project":
		return "Read project metadata"
	case "list_files":
		return "List project files"
	case "get_file":
		if in.Path != "" {
			return "Read " + in.Path
		}
		return "Read file"
	case "finalize_plan":
		id := in.ProjectID
		if id == "" {
			return "?"
		}
		if len(id) > 12 {
			return id[:8] + "…"
		}
		return id
	case "write_files":
		return "Write " + n(len(in.Files), "file") + " from disk"
	case "delete_files":
		return "Delete " + n(len(in.Paths), "file")
	case "register_assets":
		return "Register " + n(len(in.Assets), "asset card")
	case "unregister_assets":
		return "Unregister " + n(len(in.Paths), "asset card")
	case "create_project":
		if in.Name != "" {
			return fmt.Sprintf("Create project %q", in.Name)
		}
		return "Create design-system project"
	case "report_validate":
		return "Report validate metrics"
	}
	return "Design sync"
}
