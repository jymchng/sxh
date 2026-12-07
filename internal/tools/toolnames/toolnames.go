// Package toolnames holds the names of sxh's model-facing tools, which
// are Claude Code 2.1.337's names (owner decision 2026-12-07), and the
// map from the snake_case names sxh used up to 0.1.33. Stored data keeps
// the names it was written with: a session's history, transcripts and
// events of older versions still say execute_shell. Current maps such a
// name to today's so that old sessions render and replay; nothing else
// accepts the old names (settings rules and hook matchers that name them
// match nothing, as Claude Code treats a name it does not know).
package toolnames

import "encoding/json"

// Tool names (Claude Code 2.1.337).
const (
	Bash            = "Bash"
	Read            = "Read"
	Write           = "Write"
	Edit            = "Edit"
	NotebookEdit    = "NotebookEdit"
	Glob            = "Glob"
	Grep            = "Grep"
	WebFetch        = "WebFetch"
	WebSearch       = "WebSearch"
	TodoWrite       = "TodoWrite"
	AskUserQuestion = "AskUserQuestion"
	EnterPlanMode   = "EnterPlanMode"
	ExitPlanMode    = "ExitPlanMode"
	CronCreate      = "CronCreate"
	CronList        = "CronList"
	CronDelete      = "CronDelete"
	ScheduleWakeup  = "ScheduleWakeup"
	Skill           = "Skill"
	Agent           = "Agent"
	SendMessage     = "SendMessage"
	ListAgents      = "ListAgents"
	TaskStop        = "TaskStop"
	Monitor         = "Monitor"
	EnterWorktree   = "EnterWorktree"
	ExitWorktree    = "ExitWorktree"
	ToolSearch      = "ToolSearch"
)

// legacy maps the names sxh used up to 0.1.33 to today's. Removed tools
// (git_status, git_diff, git_commit, create_worktree, remove_worktree,
// list_directory, process_output, monitor_stop, mcp_task_stop, memory)
// keep their old names: they have no counterpart.
var legacy = map[string]string{
	"execute_shell":     Bash,
	"read_file":         Read,
	"write_file":        Write,
	"edit_file":         Edit,
	"notebook_edit":     NotebookEdit,
	"search_files":      Glob,
	"search_text":       Grep,
	"web_fetch":         WebFetch,
	"web_search":        WebSearch,
	"todo_write":        TodoWrite,
	"ask_user_question": AskUserQuestion,
	"enter_plan_mode":   EnterPlanMode,
	"exit_plan_mode":    ExitPlanMode,
	"cron_create":       CronCreate,
	"cron_list":         CronList,
	"cron_delete":       CronDelete,
	"schedule_wakeup":   ScheduleWakeup,
	"skill":             Skill,
	"task":              Agent,
	"send_message":      SendMessage,
	"list_agents":       ListAgents,
	"process_stop":      TaskStop,
	"monitor":           Monitor,
	"enter_worktree":    EnterWorktree,
	"exit_worktree":     ExitWorktree,
}

// Current returns today's name of a tool name found in stored data: an
// sxh name of 0.1.33 or earlier becomes its Claude Code name; any other
// name is returned unchanged.
func Current(name string) string {
	if n, ok := legacy[name]; ok {
		return n
	}
	return name
}

// Legacy returns the name a tool had up to sxh 0.1.33 ("" when the name
// did not change).
func Legacy(name string) string {
	for old, n := range legacy {
		if n == name {
			return old
		}
	}
	return ""
}

// LegacyNames returns a copy of the map from old names to today's.
func LegacyNames() map[string]string {
	out := make(map[string]string, len(legacy))
	for k, v := range legacy {
		out[k] = v
	}
	return out
}

// legacyParams maps the input fields a tool took up to sxh 0.1.33 to
// Claude Code's, per old tool name.
var legacyParams = map[string]map[string]string{
	"read_file":       {"path": "file_path"},
	"write_file":      {"path": "file_path"},
	"edit_file":       {"path": "file_path"},
	"notebook_edit":   {"path": "notebook_path"},
	"process_stop":    {"process_id": "task_id"},
	"schedule_wakeup": {"delay_seconds": "delaySeconds"},
	"todo_write":      {},
	"send_message":    {"text": "message"},
	"skill":           {"name": "skill", "arguments": "args"},
	"monitor":         {"deadline_seconds": ""},
}

// CurrentInput maps a stored call's input to today's field names for a
// tool stored under its old name (the history of an older session sent
// to the model again). Other input is returned unchanged.
func CurrentInput(name string, input json.RawMessage) json.RawMessage {
	ren, ok := legacyParams[name]
	if !ok || len(ren) == 0 || len(input) == 0 {
		return input
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return input
	}
	changed := false
	for from, to := range ren {
		v, ok := m[from]
		if !ok {
			continue
		}
		delete(m, from)
		changed = true
		if to == "" {
			continue
		}
		if _, taken := m[to]; !taken {
			m[to] = v
		}
	}
	if !changed {
		return input
	}
	out, err := json.Marshal(m)
	if err != nil {
		return input
	}
	return out
}
