package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// Todo statuses.
const (
	TodoPending    = "pending"
	TodoInProgress = "in_progress"
	TodoCompleted  = "completed"
)

// Todo list bounds.
const (
	MaxTodos       = 100
	maxTodoContent = 1000
	maxTodoID      = 64
)

// TodoItem is one entry of a session's todo list.
type TodoItem struct {
	// ID is stable across updates when the model sends it back; the
	// daemon assigns one when it is missing.
	ID string `json:"id"`
	// Content is the imperative form ("Run the tests").
	Content string `json:"content"`
	// ActiveForm is the present-continuous form shown while the item is
	// in progress ("Running the tests"); it defaults to Content.
	ActiveForm string `json:"active_form"`
	Status     string `json:"status"`
}

// NormalizeTodos validates a full todo list and fills in defaults: every
// status must be pending, in_progress or completed; at most one item may
// be in_progress; content must be non-empty; ids must be unique. Missing
// ids are assigned ("1", "2", ... skipping ids already in use). The
// input is not modified.
func NormalizeTodos(in []TodoItem) ([]TodoItem, error) {
	if len(in) > MaxTodos {
		return nil, fmt.Errorf("a todo list holds at most %d items (got %d)", MaxTodos, len(in))
	}
	out := make([]TodoItem, len(in))
	used := map[string]bool{}
	inProgress := 0
	for i, t := range in {
		t.ID = strings.TrimSpace(t.ID)
		t.Content = strings.TrimSpace(t.Content)
		t.ActiveForm = strings.TrimSpace(t.ActiveForm)
		n := i + 1
		if t.Content == "" {
			return nil, fmt.Errorf("todo %d: content is required", n)
		}
		if len(t.Content) > maxTodoContent || len(t.ActiveForm) > maxTodoContent {
			return nil, fmt.Errorf("todo %d: content and active_form are limited to %d bytes", n, maxTodoContent)
		}
		if strings.ContainsAny(t.Content+t.ActiveForm, "\n\r") {
			return nil, fmt.Errorf("todo %d: content and active_form must be single lines", n)
		}
		if t.ActiveForm == "" {
			t.ActiveForm = t.Content
		}
		switch t.Status {
		case TodoPending, TodoCompleted:
		case TodoInProgress:
			inProgress++
		case "":
			return nil, fmt.Errorf("todo %d: status is required (pending, in_progress or completed)", n)
		default:
			return nil, fmt.Errorf("todo %d: unknown status %q (use pending, in_progress or completed)", n, t.Status)
		}
		if len(t.ID) > maxTodoID {
			return nil, fmt.Errorf("todo %d: id is limited to %d bytes", n, maxTodoID)
		}
		if t.ID != "" {
			if used[t.ID] {
				return nil, fmt.Errorf("todo %d: duplicate id %q", n, t.ID)
			}
			used[t.ID] = true
		}
		out[i] = t
	}
	if inProgress > 1 {
		return nil, fmt.Errorf("at most one todo may be in_progress at a time (got %d); finish or reset the others first", inProgress)
	}
	next := 1
	for i := range out {
		if out[i].ID != "" {
			continue
		}
		for used[strconv.Itoa(next)] {
			next++
		}
		out[i].ID = strconv.Itoa(next)
		used[out[i].ID] = true
	}
	return out, nil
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

// NewTodoWrite builds the todo_write tool over a sink.
func NewTodoWrite(sink TodoSink) tools.Tool { return &todoWrite{sink: sink} }

// TodoWriteResult is Claude Code's TodoWrite tool result.
const TodoWriteResult = "Todos have been modified successfully. Ensure that you continue to use the todo list to track your progress. Please proceed with the current tasks if applicable"

const todoDescription = `Create and maintain the task list of this session. The user sees it as a live checklist.

Use it for work with three or more distinct steps, when the user gives several tasks, or when you discover follow-up work; skip it for single trivial requests and for purely conversational turns.

Every call replaces the whole list: send all items, not only the changed ones. Each item has "content" (imperative: "Run the tests"), "active_form" (present continuous, shown while it runs: "Running the tests") and "status" (pending, in_progress or completed). Keep the "id" the previous result gave an item when you send it again.

Rules: at most one item is in_progress at a time; mark an item in_progress before you start it and completed as soon as it is done (never batch completions); only mark it completed when it is fully done (tests pass, no unresolved errors), otherwise keep it in_progress and add an item for what blocks it; remove items that are no longer relevant.`

var todoSchema = json.RawMessage(`{"type":"object","properties":{"todos":{"type":"array","description":"The complete, updated todo list","items":{"type":"object","properties":{"id":{"type":"string","description":"Stable id of an existing item; omit for a new item"},"content":{"type":"string","minLength":1},"active_form":{"type":"string"},"status":{"type":"string","enum":["pending","in_progress","completed"]}},"required":["content","status"],"additionalProperties":false}}},"required":["todos"],"additionalProperties":false}`)

func (t *todoWrite) Definition() tools.Definition {
	return tools.Definition{
		Name:        "todo_write",
		Description: todoDescription,
		InputSchema: todoSchema,
		// The tool changes daemon-owned state only, never the workspace,
		// so it is offered and allowed in every permission mode.
		Effects: []tools.Effect{tools.EffectRead},
	}
}

// todoInput decodes leniently: unknown fields are ignored and the
// camelCase "activeForm" spelling other harnesses use is accepted.
type todoInput struct {
	Todos *[]struct {
		ID          string `json:"id"`
		Content     string `json:"content"`
		ActiveForm  string `json:"active_form"`
		ActiveForm2 string `json:"activeForm"`
		Status      string `json:"status"`
	} `json:"todos"`
}

func (t *todoWrite) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a todoInput
	if err := json.Unmarshal(input, &a); err != nil {
		return tools.Result{Output: "invalid todo_write input: " + err.Error(), IsError: true}, nil
	}
	if a.Todos == nil {
		return tools.Result{Output: "todos is required (send an empty list to clear the todo list)", IsError: true}, nil
	}
	raw := make([]TodoItem, 0, len(*a.Todos))
	for _, it := range *a.Todos {
		item := TodoItem{ID: it.ID, Content: it.Content, ActiveForm: it.ActiveForm, Status: it.Status}
		if item.ActiveForm == "" {
			item.ActiveForm = it.ActiveForm2
		}
		raw = append(raw, item)
	}
	todos, err := NormalizeTodos(raw)
	if err != nil {
		return tools.Result{Output: "todo list rejected: " + err.Error() + ". Nothing was changed.", IsError: true}, nil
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
	// Claude Code's TodoWrite result, then the items with their ids
	// (todo_write keeps an item's id when the model sends it again).
	var b strings.Builder
	b.WriteString(TodoWriteResult)
	for _, td := range todos {
		fmt.Fprintf(&b, "\n[%s] %s (id %s)", td.Status, td.Content, td.ID)
	}
	return tools.Result{Output: b.String(), Data: map[string]any{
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
		return "todo_write"
	}
	return fmt.Sprintf("update todo list (%d items)", len(a.Todos))
}
