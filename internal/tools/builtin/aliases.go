package builtin

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code's names of sxh tools. sxh says what Claude Code 2.1.336
// says, word for word, where a text tells the model which tool to use:
// a "!" command moved to the background ends with "If it is no longer
// needed, stop it with TaskStop. To check interim output, use Read on
// that file path." (application.backgroundText), and a
// <task-notification> gives the output file to read. The registry
// answers to these names as aliases (tools.Registry.RegisterAlias): they
// are not listed to the model, and a call by one runs, is gated and is
// recorded as its sxh tool with the input mapped.
//
//	TaskStop {task_id | shell_id}             -> process_stop {process_id}
//	Read     {file_path, offset, limit, ...}  -> read_file {path, offset, limit, pages, allow_large}
//
// The other Claude Code tools with an sxh counterpart are aliases too
// (docs/cc-parity/tool-audit.md §4). Their sxh tools take Claude Code's
// parameter names, so the input passes unchanged, except
// ScheduleWakeup's delaySeconds.
var claudeCodeAliases = map[string]tools.Alias{
	"TaskStop":        {Target: "process_stop", Input: taskStopInput},
	"Read":            {Target: "read_file", Input: readInput},
	"Bash":            {Target: "execute_shell"},
	"TodoWrite":       {Target: "todo_write"},
	"AskUserQuestion": {Target: ToolAskUserQuestion},
	"ExitPlanMode":    {Target: ToolExitPlanMode},
	"EnterPlanMode":   {Target: ToolEnterPlanMode},
	"Agent":           {Target: TaskToolName},
	"Task":            {Target: TaskToolName},
	"SendMessage":     {Target: SendMessageToolName},
	"ListAgents":      {Target: ListAgentsToolName},
	"Skill":           {Target: SkillToolName},
	"Monitor":         {Target: "monitor"},
	"CronCreate":      {Target: "cron_create"},
	"CronList":        {Target: "cron_list"},
	"CronDelete":      {Target: "cron_delete"},
	"ScheduleWakeup":  {Target: "schedule_wakeup", Input: scheduleWakeupInput},
	"Glob":            {Target: "search_files"},
	"NotebookEdit":    {Target: "notebook_edit"},
	"WebFetch":        {Target: "web_fetch"},
	"WebSearch":       {Target: "web_search"},
	"EnterWorktree":   {Target: ToolEnterWorktree},
	"ExitWorktree":    {Target: ToolExitWorktree},
	"SetGoal":         {Target: ToolSetGoal},
	"ProposeGoal":     {Target: ToolSetGoal},
	"GetGoal":         {Target: ToolGetGoal},
	"PauseGoal":       {Target: ToolPauseGoal},
}

// scheduleWakeupInput maps Claude Code's ScheduleWakeup input
// (delaySeconds, prompt; reason, noop and stop have no sxh counterpart
// and are dropped) onto schedule_wakeup's.
func scheduleWakeupInput(in json.RawMessage) json.RawMessage {
	var a map[string]json.RawMessage
	if json.Unmarshal(in, &a) != nil {
		return in
	}
	out := map[string]json.RawMessage{}
	if v, ok := a["delay_seconds"]; ok {
		out["delay_seconds"] = v
	} else if v, ok := a["delaySeconds"]; ok {
		out["delay_seconds"] = v
	}
	if v, ok := a["prompt"]; ok {
		out["prompt"] = v
	}
	b, _ := json.Marshal(out)
	return b
}

// RegisterClaudeCodeAliases registers Claude Code's names of the sxh
// tools the registry holds (a name taken by a registered tool is left
// alone).
func RegisterClaudeCodeAliases(reg *tools.Registry) {
	for name, a := range claudeCodeAliases {
		if _, err := reg.Get(a.Target); err != nil {
			continue
		}
		_ = reg.RegisterAlias(name, a)
	}
}

// taskStopInput maps Claude Code's TaskStop input (task_id, or the
// deprecated shell_id) onto process_stop's.
func taskStopInput(in json.RawMessage) json.RawMessage {
	var a struct {
		TaskID  string `json:"task_id"`
		ShellID string `json:"shell_id"`
	}
	if json.Unmarshal(in, &a) != nil {
		return in
	}
	id := a.TaskID
	if id == "" {
		id = a.ShellID
	}
	out, _ := json.Marshal(map[string]string{"process_id": id})
	return out
}

// readInput maps Claude Code's Read input onto read_file's: file_path
// is the path; offset (the first line, 1-based), limit (lines), pages
// (PDF) and allow_large are kept.
func readInput(in json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(in, &m) != nil {
		return in
	}
	out := map[string]json.RawMessage{}
	if p, ok := m["file_path"]; ok {
		out["path"] = p
	}
	for _, k := range []string{"offset", "limit", "pages", "allow_large"} {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	raw, _ := json.Marshal(out)
	return raw
}

// ClaudeCodeTarget returns the sxh tool that Claude Code's tool name
// stands for ("TodoWrite" -> "todo_write"), so that ToolSearch
// "select:TodoWrite" loads todo_write (TOOL-70). Claude Code's Edit,
// Write and Grep are sxh's edit_file, write_file and search_text.
func ClaudeCodeTarget(name string) (string, bool) {
	if a, ok := claudeCodeAliases[name]; ok {
		return a.Target, true
	}
	if t, ok := claudeCodeFileNames[name]; ok {
		return t, true
	}
	return "", false
}

// ClaudeCodeNames returns Claude Code's names of an sxh tool.
func ClaudeCodeNames(target string) []string {
	var out []string
	for n, a := range claudeCodeAliases {
		if a.Target == target {
			out = append(out, n)
		}
	}
	for n, t := range claudeCodeFileNames {
		if t == target {
			out = append(out, n)
		}
	}
	return out
}

// claudeCodeFileNames are Claude Code tool names whose sxh tool takes
// the same role under another name but is not a call alias.
var claudeCodeFileNames = map[string]string{
	"Edit":  "edit_file",
	"Write": "write_file",
	"Grep":  "search_text",
}
