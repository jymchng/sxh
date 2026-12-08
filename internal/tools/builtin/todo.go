package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/sxh-io/sxh/internal/tools"
)

// Todo statuses.
const (
	TodoPending    = "pending"
	TodoInProgress = "in_progress"
	TodoCompleted  = "completed"
)

// TodoItem is one entry of a session's todo list.
type TodoItem struct {
	// ID is the item's position ("1".."n"); Claude Code's items have
	// none, the clients key rows on it.
	ID string `json:"id"`
	// Content is the imperative form ("Run the tests").
	Content string `json:"content"`
	// ActiveForm is the present-continuous form shown while the item is
	// in progress ("Running the tests").
	ActiveForm string `json:"active_form"`
	Status     string `json:"status"`
}

// CurrentTodos is the session's list after a write: Claude Code clears it
// once every item is completed (the call itself still shows the finished
// list in the transcript).
func CurrentTodos(todos []TodoItem) []TodoItem {
	for _, t := range todos {
		if t.Status != TodoCompleted {
			return todos
		}
	}
	return []TodoItem{}
}

// TodoSink persists a validated todo list for the session and turn the
// tool was built for.
type TodoSink func(ctx context.Context, todos []TodoItem) error

// todoWrite replaces the session's todo list.
type todoWrite struct{ sink TodoSink }

// NewTodoWrite builds the TodoWrite tool over a sink.
func NewTodoWrite(sink TodoSink) tools.Tool { return &todoWrite{sink: sink} }

// TodoWriteResult is Claude Code's TodoWrite tool result.
const TodoWriteResult = "Todos have been modified successfully. Ensure that you continue to use the todo list to track your progress. Please proceed with the current tasks if applicable"

func (t *todoWrite) Definition() tools.Definition {
	return tools.Definition{
		Name:        "TodoWrite",
		Description: ClaudeCodeDescription("TodoWrite"),
		InputSchema: ClaudeCodeSchema("TodoWrite"),
		// The tool changes daemon-owned state only, never the workspace,
		// so it is offered and allowed in every permission mode.
		Effects: []tools.Effect{tools.EffectRead},
	}
}

// todoStatuses are the values of Claude Code's status enum.
var todoStatuses = []string{TodoPending, TodoInProgress, TodoCompleted}

// parseTodoWrite is Claude Code 2.1.337's TodoWrite schema check: a
// strict top level ({todos}), items {content: string min 1 "Content
// cannot be empty", status: enum, activeForm: string min 1 "Active form
// cannot be empty"} whose other keys are dropped, as its validator
// strips them (the API's strict mode keeps the model from sending them).
// Items get ids "1".."n" in order.
func parseTodoWrite(input json.RawMessage) ([]TodoItem, string) {
	keys, top, ok := ccObject(input)
	if !ok {
		return nil, ccValidationError("TodoWrite", []ccIssue{{Code: "invalid_type", Expected: "object", Received: jsonType(input)}})
	}
	var issues []ccIssue
	var items []json.RawMessage
	raw, present := top["todos"]
	if !present || jsonType(raw) != "array" {
		issues = append(issues, ccTypeIssue([]any{"todos"}, "array", raw, present))
	} else {
		_ = json.Unmarshal(raw, &items)
	}
	todos := make([]TodoItem, 0, len(items))
	for i, it := range items {
		at := func(k string) []any { return []any{"todos", i, k} }
		var fields map[string]json.RawMessage
		if jsonType(it) != "object" || json.Unmarshal(it, &fields) != nil {
			issues = append(issues, ccIssue{Code: "invalid_type", Path: []any{"todos", i}, Expected: "object", Received: jsonType(it)})
			continue
		}
		var item TodoItem
		str := func(k, empty string, dst *string) {
			v, ok := fields[k]
			if !ok || jsonType(v) != "string" {
				issues = append(issues, ccTypeIssue(at(k), "string", v, ok))
				return
			}
			_ = json.Unmarshal(v, dst)
			if *dst == "" {
				issues = append(issues, ccIssue{Code: "too_small", Path: at(k), Minimum: 1, Message: empty})
			}
		}
		str("content", "Content cannot be empty", &item.Content)
		var status string
		if v, ok := fields["status"]; ok && jsonType(v) == "string" {
			_ = json.Unmarshal(v, &status)
		}
		if !slices.Contains(todoStatuses, status) {
			issues = append(issues, ccIssue{Code: "invalid_value", Path: at("status"), Values: todoStatuses,
				Message: `Invalid option: expected one of "pending"|"in_progress"|"completed"`})
		}
		item.Status = status
		str("activeForm", "Active form cannot be empty", &item.ActiveForm)
		item.ID = strconv.Itoa(i + 1)
		todos = append(todos, item)
	}
	var extra []string
	for _, k := range keys {
		if k != "todos" {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		issues = append(issues, ccIssue{Code: "unrecognized_keys", Keys: extra})
	}
	if len(issues) > 0 {
		return nil, ccValidationError("TodoWrite", issues)
	}
	return todos, ""
}

func (t *todoWrite) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	todos, msg := parseTodoWrite(input)
	if msg != "" {
		return tools.Result{Output: msg, IsError: true}, nil
	}
	if t.sink == nil {
		return tools.Result{Output: "the todo list is not available in this session", IsError: true}, nil
	}
	if err := t.sink(ctx, todos); err != nil {
		return tools.Result{}, fmt.Errorf("persist todo list: %w", err)
	}
	counts := map[string]int{}
	for _, td := range todos {
		counts[td.Status]++
	}
	return tools.Result{Output: TodoWriteResult, Data: map[string]any{
		"todos": todos, "total": len(todos), "completed": counts[TodoCompleted],
		"in_progress": counts[TodoInProgress], "pending": counts[TodoPending],
	}}, nil
}

// Summary implements the approval/progress one-liner.
func (t *todoWrite) Summary(input json.RawMessage) string {
	var a struct {
		Todos []TodoItem `json:"todos"`
	}
	if json.Unmarshal(input, &a) != nil {
		return "TodoWrite"
	}
	return fmt.Sprintf("update todo list (%d items)", len(a.Todos))
}

// OwnInputCheck: TodoWrite checks its items as Claude Code's validator
// does (parseTodoWrite).
func (*todoWrite) OwnInputCheck() {}
