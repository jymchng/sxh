package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/tasks"
	"github.com/sxh-io/sxh/internal/tools"
)

// TaskCreate, TaskGet, TaskList and TaskUpdate: Claude Code 2.1.337's
// task list tools (bundle is/us/gs/hs), with its names, descriptions,
// schemas, results and errors. The tasks are files under the tasks
// directory (internal/tasks); the list a call works on is the one its
// session shares (TaskEnv.ListID).

// Tool names.
const (
	TaskCreateName = "TaskCreate"
	TaskGetName    = "TaskGet"
	TaskListName   = "TaskList"
	TaskUpdateName = "TaskUpdate"
)

// TaskToolNames are the task list tools, in Claude Code's order.
var TaskToolNames = []string{TaskCreateName, TaskGetName, TaskListName, TaskUpdateName}

// Task hook events (Claude Code's TaskCreated and TaskCompleted).
const (
	TaskCreatedHook   = "TaskCreated"
	TaskCompletedHook = "TaskCompleted"
)

// TaskEnv is what the task tools need from the daemon.
type TaskEnv struct {
	Store *tasks.Store
	// ListID names the task list of the calling session.
	ListID func(ctx context.Context) string
	// Hooks runs the TaskCreated or TaskCompleted hooks of the calling
	// session and returns the messages of the hooks that blocked (nil:
	// no hooks).
	Hooks func(ctx context.Context, event string, t tasks.Task) []string
	// Team reports the calling session's place in an agent team: its
	// member name ("team-lead" for the lead) and whether it is a
	// teammate. nil, or ok false: no team.
	Team func(ctx context.Context) (name string, teammate, ok bool)
	// Assigned tells the team that a TaskUpdate gave a task an owner
	// (the owner is sent a task_assignment). nil: no team.
	Assigned func(ctx context.Context, owner string, t tasks.Task)
	// Teams is whether the session has agent teams on: TaskCreate's and
	// TaskList's descriptions then carry Claude Code's teammate parts.
	Teams bool
}

// Claude Code's additions to the descriptions of TaskCreate and
// TaskList with agent teams on (bundle 2.1.337, rs and fs).
const (
	taskCreateOps       = "- Non-trivial and complex tasks - Tasks that require careful planning or multiple operations"
	taskCreateDeps      = "- After creating tasks, use TaskUpdate to set up dependencies (blocks/blockedBy) if needed\n"
	taskCreateTeamsTips = "- Include enough detail in the description for another agent to understand and complete the task\n" +
		"- New tasks are created with status 'pending' and no owner - use TaskUpdate with the `owner` parameter to assign them\n"
	taskListDone        = "- After completing a task, to check for newly unblocked work or claim the next available task\n"
	taskListTeamsBefore = "- Before assigning tasks to teammates, to see what's available\n"
	taskListTeamsFlow   = `
## Teammate Workflow

When working as a teammate:
1. After completing your current task, call TaskList to find available work
2. Look for tasks with status 'pending', no owner, and empty blockedBy
3. **Prefer tasks in ID order** (lowest ID first) when multiple tasks are available, as earlier tasks often set up context for later ones
4. Claim an available task using TaskUpdate (set ` + "`owner`" + ` to your name), or wait for leader assignment
5. If blocked, focus on unblocking tasks or notify the team lead
`
)

// taskDescription is a task tool's description for the session.
func (e TaskEnv) taskDescription(name string) string {
	d := ClaudeCodeDescription(name)
	if !e.Teams {
		return d
	}
	switch name {
	case TaskCreateName:
		d = strings.Replace(d, taskCreateOps+"\n", taskCreateOps+" and potentially assigned to teammates\n", 1)
		d = strings.Replace(d, taskCreateDeps, taskCreateDeps+taskCreateTeamsTips, 1)
	case TaskListName:
		d = strings.Replace(d, taskListDone, taskListTeamsBefore+taskListDone, 1)
		d += taskListTeamsFlow
	}
	return d
}

// TaskCompletedNext ends TaskUpdate's result when a teammate completes
// a task (Claude Code 2.1.337).
const TaskCompletedNext = "Task completed. Call TaskList now to find your next available task or see if your work unblocked others."

func (e TaskEnv) list(ctx context.Context) string { return e.ListID(ctx) }

// NewTaskTools builds the four task tools.
func NewTaskTools(env TaskEnv) []tools.Tool {
	return []tools.Tool{&taskCreate{env}, &taskGet{env}, &taskList{env}, &taskUpdate{env}}
}

// taskInputError is Claude Code's InputValidationError text (bundle bW)
// for missing, unexpected and mistyped parameters: fields are checked in
// the order of the tool's schema, unknown keys in the input's order.
func taskInputError(tool string, input json.RawMessage, required []string, types map[string]string) (string, bool) {
	keys, raw, ok := ccObject(input)
	if !ok {
		return fmt.Sprintf("InputValidationError: %s failed due to the following issue:\nThe input is invalid", tool), true
	}
	order, _ := ccSchemaProperties(tool)
	for k := range types {
		if !slices.Contains(order, k) {
			order = append(order, k)
		}
	}
	var issues []ccIssue
	for _, k := range order {
		want, typed := types[k]
		if !typed {
			continue
		}
		v, present := raw[k]
		if !present {
			if slices.Contains(required, k) {
				issues = append(issues, ccTypeIssue([]any{k}, want, nil, false))
			}
			continue
		}
		if got := jsonType(v); got != want {
			issues = append(issues, ccTypeIssue([]any{k}, want, v, true))
		}
	}
	var extra []string
	for _, k := range keys {
		if _, ok := types[k]; !ok {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		issues = append(issues, ccIssue{Code: "unrecognized_keys", Keys: extra})
	}
	if len(issues) == 0 {
		return "", false
	}
	return ccValidationError(tool, issues), true
}

// ccSchemaProperties is the order of a Claude Code tool's parameters.
func ccSchemaProperties(tool string) ([]string, bool) {
	var sch struct {
		Properties json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(ClaudeCodeSchema(tool), &sch) != nil || len(sch.Properties) == 0 {
		return nil, false
	}
	keys, _, ok := ccObject(sch.Properties)
	return keys, ok
}

func jsonType(v json.RawMessage) string {
	v = bytes.TrimSpace(v)
	if len(v) == 0 {
		return "undefined"
	}
	switch v[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

func taskErr(text string) (tools.Result, error) {
	return tools.Result{Output: text, IsError: true}, nil
}

// ---- TaskCreate ----

type taskCreate struct{ env TaskEnv }

func (t *taskCreate) Definition() tools.Definition {
	return tools.Definition{
		Name:        TaskCreateName,
		Description: t.env.taskDescription(TaskCreateName),
		InputSchema: ClaudeCodeSchema(TaskCreateName),
		// The tools change the daemon's task files only, never the
		// workspace: offered and allowed in every permission mode.
		Effects: []tools.Effect{tools.EffectRead},
	}
}

func (t *taskCreate) Summary(input json.RawMessage) string {
	var a struct {
		Subject string `json:"subject"`
	}
	_ = json.Unmarshal(input, &a)
	return a.Subject
}

func (t *taskCreate) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	orig := input
	input = coerceTaskCreate(input)
	if msg, bad := taskInputError(TaskCreateName, input, []string{"subject", "description"},
		map[string]string{"subject": "string", "description": "string", "activeForm": "string", "metadata": "object"}); bad {
		if steer := taskCreateSteer(orig); steer != "" {
			msg = "InputValidationError: " + steer + "\n\n" + strings.TrimPrefix(msg, "InputValidationError: ")
		}
		return taskErr(msg)
	}
	var a struct {
		Subject     string         `json:"subject"`
		Description *string        `json:"description"`
		ActiveForm  string         `json:"activeForm"`
		Metadata    map[string]any `json:"metadata"`
	}
	_ = json.Unmarshal(input, &a)
	if a.Description == nil {
		// Claude Code 2.1.341 no longer has a blank-subject message: a
		// blank subject alone fails as a missing description.
		return taskErr("InputValidationError: TaskCreate failed due to the following issue:\nThe required parameter `description` is missing")
	}
	desc := a.Subject
	if a.Description != nil {
		desc = *a.Description
	}
	list := t.env.list(ctx)
	task := tasks.Task{Subject: a.Subject, Description: desc, ActiveForm: a.ActiveForm, Status: tasks.Pending,
		Blocks: []string{}, BlockedBy: []string{}, Metadata: a.Metadata}
	id, err := t.env.Store.Create(list, task)
	if err != nil {
		return tools.Result{}, fmt.Errorf("create task: %w", err)
	}
	task.ID = id
	if t.env.Hooks != nil {
		if blocked := t.env.Hooks(ctx, TaskCreatedHook, task); len(blocked) > 0 {
			_, _ = t.env.Store.Delete(list, id)
			return taskErr(strings.Join(blocked, "\n"))
		}
	}
	if ctx.Err() != nil {
		_, _ = t.env.Store.Delete(list, id)
		return taskErr("Interrupted by user")
	}
	return tools.Result{
		// The subject as given, an empty one too: "Task #4 created
		// successfully: " (Claude Code 2.1.358, live).
		Output: fmt.Sprintf("Task #%s created successfully: %s", id, a.Subject),
		Data:   map[string]any{"task": map[string]any{"id": id, "subject": a.Subject, "description": desc}, "task_list_id": list, "expanded_view": "tasks"},
	}, nil
}

// ---- TaskGet ----

type taskGet struct{ env TaskEnv }

func (t *taskGet) Definition() tools.Definition {
	return tools.Definition{
		Name:        TaskGetName,
		Description: ClaudeCodeDescription(TaskGetName),
		InputSchema: ClaudeCodeSchema(TaskGetName),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *taskGet) Summary(input json.RawMessage) string {
	var a struct {
		TaskID string `json:"taskId"`
	}
	_ = json.Unmarshal(input, &a)
	return a.TaskID
}

func (t *taskGet) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	if msg, bad := taskInputError(TaskGetName, input, []string{"taskId"}, map[string]string{"taskId": "string"}); bad {
		return taskErr(msg)
	}
	var a struct {
		TaskID string `json:"taskId"`
	}
	_ = json.Unmarshal(input, &a)
	list := t.env.list(ctx)
	task := t.env.Store.Get(list, a.TaskID)
	if task == nil {
		return tools.Result{Output: "Task not found", Data: map[string]any{"task": nil}}, nil
	}
	// Blockers that are completed are left out (missing ones stay).
	var open []string
	for _, b := range task.BlockedBy {
		if bt := t.env.Store.Get(list, b); bt == nil || bt.Status != tasks.Completed {
			open = append(open, b)
		}
	}
	lines := []string{"Task #" + task.ID + ": " + task.Subject, "Status: " + task.Status, "Description: " + task.Description}
	if len(open) > 0 {
		lines = append(lines, "Blocked by: "+hashList(open))
	}
	if len(task.Blocks) > 0 {
		lines = append(lines, "Blocks: "+hashList(task.Blocks))
	}
	return tools.Result{Output: strings.Join(lines, "\n"), Data: map[string]any{"task": task}}, nil
}

func hashList(ids []string) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = "#" + id
	}
	return strings.Join(out, ", ")
}

// ---- TaskList ----

type taskList struct{ env TaskEnv }

func (t *taskList) Definition() tools.Definition {
	return tools.Definition{
		Name:        TaskListName,
		Description: t.env.taskDescription(TaskListName),
		InputSchema: ClaudeCodeSchema(TaskListName),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *taskList) Summary(json.RawMessage) string { return "" }

func (t *taskList) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	if msg, bad := taskInputError(TaskListName, input, nil, map[string]string{}); bad {
		return taskErr(msg)
	}
	var shown []tasks.Task
	for _, task := range t.env.Store.List(t.env.list(ctx)) {
		if internal, _ := task.Metadata["_internal"].(bool); internal {
			continue
		}
		if v, ok := task.Metadata["_internal"]; ok && v != nil && v != false && v != "" && v != float64(0) {
			continue
		}
		shown = append(shown, task)
	}
	if len(shown) == 0 {
		return tools.Result{Output: "No tasks found", Data: map[string]any{"tasks": []any{}}}, nil
	}
	done := map[string]bool{}
	for _, task := range shown {
		if task.Status == tasks.Completed {
			done[task.ID] = true
		}
	}
	var lines []string
	for _, task := range shown {
		line := "#" + task.ID + " [" + task.Status + "] " + task.Subject
		if task.Owner != "" {
			line += " (" + task.Owner + ")"
		}
		var open []string
		for _, b := range task.BlockedBy {
			if !done[b] {
				open = append(open, b)
			}
		}
		if len(open) > 0 {
			line += " [blocked by " + hashList(open) + "]"
		}
		lines = append(lines, line)
	}
	return tools.Result{Output: strings.Join(lines, "\n"), Data: map[string]any{"tasks": shown}}, nil
}

// ---- TaskUpdate ----

type taskUpdate struct{ env TaskEnv }

func (t *taskUpdate) Definition() tools.Definition {
	return tools.Definition{
		Name:        TaskUpdateName,
		Description: ClaudeCodeDescription(TaskUpdateName),
		InputSchema: ClaudeCodeSchema(TaskUpdateName),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *taskUpdate) Summary(input json.RawMessage) string {
	var a struct {
		TaskID  string `json:"taskId"`
		Status  string `json:"status"`
		Subject string `json:"subject"`
	}
	_ = json.Unmarshal(input, &a)
	parts := []string{a.TaskID}
	if a.Status != "" {
		parts = append(parts, a.Status)
	}
	if a.Subject != "" {
		parts = append(parts, a.Subject)
	}
	return strings.Join(parts, " ")
}

func (t *taskUpdate) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	input = coerceAliases(input, [][2]string{{"id", "taskId"}, {"task_id", "taskId"}, {"active_form", "activeForm"}})
	if msg, bad := taskInputError(TaskUpdateName, input, []string{"taskId"}, map[string]string{
		"taskId": "string", "subject": "string", "description": "string", "activeForm": "string", "status": "string",
		"addBlocks": "array", "addBlockedBy": "array", "owner": "string", "metadata": "object"}); bad {
		return taskErr(msg)
	}
	var a struct {
		TaskID       string         `json:"taskId"`
		Subject      *string        `json:"subject"`
		Description  *string        `json:"description"`
		ActiveForm   *string        `json:"activeForm"`
		Status       *string        `json:"status"`
		AddBlocks    []string       `json:"addBlocks"`
		AddBlockedBy []string       `json:"addBlockedBy"`
		Owner        *string        `json:"owner"`
		Metadata     map[string]any `json:"metadata"`
	}
	if err := json.Unmarshal(input, &a); err != nil {
		return taskErr(fmt.Sprintf("InputValidationError: %s failed due to the following issue:\nThe input is invalid", TaskUpdateName))
	}
	if a.Status != nil {
		switch *a.Status {
		case tasks.Pending, tasks.InProgress, tasks.Completed, tasks.Deleted:
		default:
			return taskErr(taskStatusIssue)
		}
	}
	list := t.env.list(ctx)
	cur := t.env.Store.Get(list, a.TaskID)
	data := map[string]any{"taskId": a.TaskID, "task_list_id": list, "expanded_view": "tasks"}
	if cur == nil {
		data["success"], data["updatedFields"], data["error"] = false, []string{}, "Task not found"
		return tools.Result{Output: "Task not found", Data: data}, nil
	}
	var fields []string
	change := tasks.Task{}
	set := map[string]bool{}
	if a.Subject != nil && *a.Subject != cur.Subject {
		change.Subject, set["subject"] = *a.Subject, true
		fields = append(fields, "subject")
	}
	if a.Description != nil && *a.Description != cur.Description {
		change.Description, set["description"] = *a.Description, true
		fields = append(fields, "description")
	}
	if a.ActiveForm != nil && *a.ActiveForm != cur.ActiveForm {
		change.ActiveForm, set["activeForm"] = *a.ActiveForm, true
		fields = append(fields, "activeForm")
	}
	if a.Owner != nil && *a.Owner != cur.Owner {
		change.Owner, set["owner"] = *a.Owner, true
		fields = append(fields, "owner")
	}
	// Agent teams (Claude Code): a teammate that starts a task nobody
	// owns becomes its owner.
	member, teammate, inTeam := "", false, false
	if t.env.Team != nil {
		member, teammate, inTeam = t.env.Team(ctx)
	}
	if inTeam && teammate && member != "" && a.Status != nil && *a.Status == tasks.InProgress && a.Owner == nil && cur.Owner == "" {
		change.Owner, set["owner"] = member, true
		fields = append(fields, "owner")
	}
	if a.Metadata != nil {
		fields = append(fields, "metadata")
	}
	var statusChange map[string]string
	if a.Status != nil {
		if *a.Status == tasks.Deleted {
			ok, err := t.env.Store.Delete(list, a.TaskID)
			if err != nil {
				ok = false
			}
			data["success"] = ok
			if !ok {
				data["updatedFields"], data["error"] = []string{}, "Failed to delete task"
				return tools.Result{Output: "Failed to delete task", Data: data}, nil
			}
			data["updatedFields"], data["statusChange"] = []string{"deleted"}, map[string]string{"from": cur.Status, "to": tasks.Deleted}
			return tools.Result{Output: "Updated task #" + a.TaskID + " deleted", Data: data}, nil
		}
		if *a.Status != cur.Status {
			if *a.Status == tasks.Completed && t.env.Hooks != nil {
				hookTask := *cur
				if set["subject"] {
					hookTask.Subject = change.Subject
				}
				if set["description"] {
					hookTask.Description = change.Description
				}
				if blocked := t.env.Hooks(ctx, TaskCompletedHook, hookTask); len(blocked) > 0 {
					msg := strings.Join(blocked, "\n")
					data["success"], data["updatedFields"], data["error"] = false, []string{}, msg
					return tools.Result{Output: msg, Data: data}, nil
				}
				if ctx.Err() != nil {
					msg := "Interrupted: the task was not changed."
					data["success"], data["updatedFields"], data["error"] = false, []string{}, msg
					return tools.Result{Output: msg, Data: data}, nil
				}
			}
			change.Status, set["status"] = *a.Status, true
			fields = append(fields, "status")
			statusChange = map[string]string{"from": cur.Status, "to": *a.Status}
		}
	}
	if len(fields) > 0 {
		_, err := t.env.Store.Update(list, a.TaskID, func(task *tasks.Task) {
			if set["subject"] {
				task.Subject = change.Subject
			}
			if set["description"] {
				task.Description = change.Description
			}
			if set["activeForm"] {
				task.ActiveForm = change.ActiveForm
			}
			if set["owner"] {
				task.Owner = change.Owner
			}
			if set["status"] {
				task.Status = change.Status
			}
			if a.Metadata != nil {
				task.Metadata = mergeMetadata(task.Metadata, a.Metadata)
			}
		})
		if err != nil && err != tasks.ErrNotFound {
			return tools.Result{}, fmt.Errorf("update task: %w", err)
		}
	}
	// Agent teams: the new owner is told (a task_assignment in its
	// mailbox), also when the caller took the task itself.
	if inTeam && set["owner"] && change.Owner != "" && t.env.Assigned != nil {
		assigned := *cur
		if set["subject"] {
			assigned.Subject = change.Subject
		}
		if set["description"] {
			assigned.Description = change.Description
		}
		t.env.Assigned(ctx, change.Owner, assigned)
	}
	missing := map[string]bool{}
	var missingOrder []string
	note := func(id string) {
		if !missing[id] {
			missing[id] = true
			missingOrder = append(missingOrder, id)
		}
	}
	for _, b := range a.AddBlocks {
		if containsString(cur.Blocks, b) {
			continue
		}
		if ok, _ := t.env.Store.Block(list, a.TaskID, b); !ok {
			note(b)
		} else if !containsString(fields, "blocks") {
			fields = append(fields, "blocks")
		}
	}
	for _, b := range a.AddBlockedBy {
		if containsString(cur.BlockedBy, b) {
			continue
		}
		if ok, _ := t.env.Store.Block(list, b, a.TaskID); !ok {
			note(b)
		} else if !containsString(fields, "blockedBy") {
			fields = append(fields, "blockedBy")
		}
	}
	if fields == nil {
		fields = []string{}
	}
	out := "Updated task #" + a.TaskID + " " + strings.Join(fields, ", ")
	data["success"], data["updatedFields"] = true, fields
	if statusChange != nil {
		data["statusChange"] = statusChange
	}
	if len(missingOrder) > 0 {
		msg := "No dependency added between #" + a.TaskID + " and " + hashList(missingOrder) + ": one of the tasks is missing or could not be read"
		data["error"] = msg
		out += "\n\n" + msg
	}
	// Agent teams on (Claude Code 2.1.353; no team needs to exist): a
	// call that starts the task or gives it an owner is warned about
	// the unfinished tasks that blocked it before the call.
	if t.env.Teams && ((set["status"] && change.Status == tasks.InProgress) || (set["owner"] && change.Owner != "")) {
		var open []string
		for _, b := range cur.BlockedBy {
			if bt := t.env.Store.Get(list, b); bt != nil && bt.Status != tasks.Completed {
				open = append(open, b)
			}
		}
		if len(open) > 0 {
			data["openBlockers"] = open
			out += "\n\n" + TaskBlockedWarning(a.TaskID, open)
		}
	}
	if inTeam && teammate && statusChange != nil && statusChange["to"] == tasks.Completed {
		out += "\n\n" + TaskCompletedNext
	}
	return tools.Result{Output: out, Data: data}, nil
}

// TaskBlockedWarning is Claude Code 2.1.353's line for a TaskUpdate
// that assigned or started a task whose blockers are not finished:
// `Warning: task #3 is still blocked by #1, #2.`
func TaskBlockedWarning(id string, open []string) string {
	return "Warning: task #" + id + " is still blocked by " + hashList(open) + "."
}

// mergeMetadata merges keys into metadata; a null value deletes its key
// (Claude Code's HFn).
func mergeMetadata(cur, add map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range cur {
		out[k] = v
	}
	for k, v := range add {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ---- input coercion (Claude Code's Pao, sDn and Kdd) ----

func nonBlankString(v any) bool {
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != ""
}

func hasAny(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

// coerceAliases renames alias keys holding a non-blank string to their
// field when the field is absent (sDn).
func coerceAliases(input json.RawMessage, aliases [][2]string) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil || m == nil {
		return input
	}
	changed := false
	for _, a := range aliases {
		if _, has := m[a[1]]; has {
			continue
		}
		if v, ok := m[a[0]]; ok && nonBlankString(v) {
			m[a[1]] = v
			delete(m, a[0])
			changed = true
		}
	}
	if !changed {
		return input
	}
	out, _ := json.Marshal(m)
	return out
}

var taskCreateFields = map[string]bool{"subject": true, "description": true, "activeForm": true, "metadata": true}

// coerceTaskCreate repairs the shapes models often send TaskCreate
// (Pao): a task wrapper, title/name/content/active_form aliases, a
// missing description or subject, and stray keys once both are there.
func coerceTaskCreate(input json.RawMessage) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil || m == nil {
		return input
	}
	if hasAny(m, "tasks", "todos") {
		return input
	}
	agentShape := func(x map[string]any) bool {
		return hasAny(x, "prompt", "subagent_type") && !(nonBlankString(x["subject"]) && nonBlankString(x["description"]))
	}
	if agentShape(m) {
		return input
	}
	changed := false
	if !hasAny(m, "subject", "description") {
		if w, ok := m["task"]; ok {
			switch v := w.(type) {
			case string:
				if !nonBlankString(v) {
					return input
				}
				delete(m, "task")
				m["description"] = v
			case map[string]any:
				if hasAny(v, "tasks", "todos") || agentShape(v) {
					return input
				}
				delete(m, "task")
				for k, x := range v {
					m[k] = x
				}
			default:
				return input
			}
			changed = true
		}
	}
	for _, a := range [][2]string{{"title", "subject"}, {"name", "subject"}, {"content", "description"}, {"active_form", "activeForm"}} {
		if _, has := m[a[1]]; has {
			continue
		}
		if v, ok := m[a[0]]; ok && nonBlankString(v) {
			m[a[1]] = v
			delete(m, a[0])
			changed = true
		}
	}
	if _, has := m["description"]; nonBlankString(m["subject"]) && !has {
		m["description"], changed = m["subject"], true
	} else if _, has := m["subject"]; nonBlankString(m["description"]) && !has {
		m["subject"], changed = shortSubject(m["description"].(string)), true
	}
	if nonBlankString(m["subject"]) && nonBlankString(m["description"]) {
		for k := range m {
			if !taskCreateFields[k] {
				delete(m, k)
				changed = true
			}
		}
		if v, ok := m["activeForm"]; ok {
			if _, isStr := v.(string); !isStr {
				delete(m, "activeForm")
				changed = true
			}
		}
		if v, ok := m["metadata"]; ok {
			if _, isObj := v.(map[string]any); !isObj {
				delete(m, "metadata")
				changed = true
			}
		}
	}
	if !changed {
		return input
	}
	out, _ := json.Marshal(m)
	return out
}

// shortSubject cuts a description to a subject: 80 characters at most,
// at the last space when it is past the 40th (Ths).
func shortSubject(desc string) string {
	o := strings.TrimSpace(desc)
	r := []rune(o)
	if len(r) <= 80 {
		return o
	}
	g := string(r[:80])
	if h := strings.LastIndex(g, " "); h > 40 {
		g = g[:h]
	}
	return strings.TrimSpace(g)
}

// taskCreateSteer is the advice Claude Code puts before a TaskCreate
// validation error (Kdd).
func taskCreateSteer(input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil || m == nil {
		return ""
	}
	inner, _ := m["task"].(map[string]any)
	if hasAny(m, "tasks", "todos") || (inner != nil && hasAny(inner, "tasks", "todos")) {
		return "TaskCreate creates ONE task per call and has no `tasks` or `todos` parameter. Call TaskCreate once per task, passing `subject` (a brief title) and `description` (what needs to be done) as top-level string parameters."
	}
	if (hasAny(m, "prompt", "subagent_type") || (inner != nil && hasAny(inner, "prompt", "subagent_type"))) &&
		!(nonBlankString(m["subject"]) && nonBlankString(m["description"])) {
		return "This call used Agent-tool parameters (`prompt`/`subagent_type`). TaskCreate adds an item to the task list and takes `subject` and `description` string parameters. To delegate work to a subagent, use the Agent tool instead."
	}
	return ""
}

// The task tools check their input themselves, after Claude Code's
// repairs (Pao, sDn) and with its steering (tools.OwnInputCheck).
func (*taskCreate) OwnInputCheck() {}
func (*taskGet) OwnInputCheck()    {}
func (*taskList) OwnInputCheck()   {}
func (*taskUpdate) OwnInputCheck() {}

// taskStatusIssue is Claude Code 2.1.358's answer to a status TaskUpdate
// does not know (live, tests/parity/told/auto-tasklist).
const taskStatusIssue = `InputValidationError: [
  {
    "code": "invalid_union",
    "errors": [
      [
        {
          "code": "invalid_value",
          "values": [
            "pending",
            "in_progress",
            "completed"
          ],
          "path": [],
          "message": "Invalid option: expected one of \"pending\"|\"in_progress\"|\"completed\""
        }
      ],
      [
        {
          "code": "invalid_value",
          "values": [
            "deleted"
          ],
          "path": [],
          "message": "Invalid input: expected \"deleted\""
        }
      ]
    ],
    "path": [
      "status"
    ],
    "message": "Invalid input"
  }
]`
