package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNormalizeTodos(t *testing.T) {
	in := []TodoItem{
		{Content: " Read the code ", Status: TodoCompleted},
		{ID: "1", Content: "Write the fix", ActiveForm: "Writing the fix", Status: TodoInProgress},
		{Content: "Run the tests", Status: TodoPending},
	}
	out, err := NormalizeTodos(in)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].ID != "2" || out[1].ID != "1" || out[2].ID != "3" {
		t.Fatalf("ids: %+v", out)
	}
	if out[0].Content != "Read the code" || out[0].ActiveForm != "Read the code" || out[1].ActiveForm != "Writing the fix" {
		t.Fatalf("defaults: %+v", out)
	}
	if in[0].ID != "" || in[0].Content != " Read the code " {
		t.Fatal("input was modified")
	}
	if out, err := NormalizeTodos(nil); err != nil || len(out) != 0 || out == nil {
		t.Fatalf("empty list: %v %v", err, out)
	}

	long := strings.Repeat("x", maxTodoContent+1)
	many := make([]TodoItem, MaxTodos+1)
	for i := range many {
		many[i] = TodoItem{Content: "c", Status: TodoPending}
	}
	bad := map[string][]TodoItem{
		"empty content":  {{Content: "  ", Status: TodoPending}},
		"no status":      {{Content: "a"}},
		"unknown status": {{Content: "a", Status: "done"}},
		"duplicate id":   {{ID: "x", Content: "a", Status: TodoPending}, {ID: "x", Content: "b", Status: TodoPending}},
		"long content":   {{Content: long, Status: TodoPending}},
		"long id":        {{ID: strings.Repeat("i", maxTodoID+1), Content: "a", Status: TodoPending}},
		"multi-line":     {{Content: "a\nb", Status: TodoPending}},
		"too many":       many,
	}
	for name, list := range bad {
		if _, err := NormalizeTodos(list); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Exactly one in_progress is fine, and so is none.
	if _, err := NormalizeTodos([]TodoItem{{Content: "a", Status: TodoInProgress}, {Content: "b", Status: TodoCompleted}}); err != nil {
		t.Fatal(err)
	}
}

func TestTodoWriteTool(t *testing.T) {
	var saved [][]TodoItem
	tool := NewTodoWrite(func(_ context.Context, todos []TodoItem) error {
		saved = append(saved, todos)
		return nil
	})
	def := tool.Definition()
	if def.Name != "TodoWrite" || !json.Valid(def.InputSchema) || def.Description == "" {
		t.Fatalf("definition: %+v", def)
	}

	res, err := tool.Execute(context.Background(), json.RawMessage(
		`{"todos":[{"content":"Read","status":"completed"},{"content":"Fix","activeForm":"Fixing","status":"in_progress","extra":1},{"content":"Test","active_form":"Testing","status":"pending"}]}`))
	if err != nil || res.IsError {
		t.Fatalf("execute: %v %+v", err, res)
	}
	if len(saved) != 1 || len(saved[0]) != 3 || saved[0][1].ActiveForm != "Fixing" || saved[0][2].ActiveForm != "Testing" || saved[0][2].ID != "3" {
		t.Fatalf("saved: %+v", saved)
	}
	// Claude Code's result text, alone.
	if res.Output != TodoWriteResult {
		t.Fatalf("output: %s", res.Output)
	}
	if res.Data["total"] != 3 || res.Data["completed"] != 1 {
		t.Fatalf("data: %+v", res.Data)
	}

	// Full replace: the next call is the whole list; an empty list clears.
	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"todos":[]}`))
	if res.IsError || res.Output != TodoWriteResult || len(saved) != 2 || len(saved[1]) != 0 {
		t.Fatalf("clear: %+v %+v", res, saved)
	}

	// Rejections change nothing and tell the model why.
	for _, in := range []string{
		`{"todos":[{"content":"","status":"pending"}]}`,
		`{}`,
		`{"todos":"nope"}`,
		`not json`,
	} {
		res, err := tool.Execute(context.Background(), json.RawMessage(in))
		if err != nil || !res.IsError {
			t.Errorf("%s: err=%v res=%+v", in, err, res)
		}
	}
	if len(saved) != 2 {
		t.Fatalf("a rejected list reached the sink: %+v", saved)
	}
	// Claude Code's InputValidationError at the top level.
	for in, want := range map[string]string{
		`{}`:                 "InputValidationError: TodoWrite failed due to the following issue:\nThe required parameter `todos` is missing",
		`{"todos":"nope"}`:   "InputValidationError: TodoWrite failed due to the following issue:\nThe parameter `todos` type is expected as `array` but provided as `string`",
		`{"todos":[],"x":1}`: "InputValidationError: TodoWrite failed due to the following issue:\nAn unexpected parameter `x` was provided",
	} {
		if res, _ := tool.Execute(context.Background(), json.RawMessage(in)); res.Output != want {
			t.Errorf("%s: %q", in, res.Output)
		}
	}
	// Claude Code takes several items in progress at once.
	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"todos":[{"content":"a","status":"in_progress"},{"content":"b","status":"in_progress"}]}`))
	if res.IsError {
		t.Fatalf("two in progress: %s", res.Output)
	}
	saved = saved[:2]

	// A failing sink is an infrastructure error, not a silent success.
	failing := NewTodoWrite(func(context.Context, []TodoItem) error { return errors.New("db down") })
	if _, err := failing.Execute(context.Background(), json.RawMessage(`{"todos":[]}`)); err == nil {
		t.Fatal("sink failure swallowed")
	}
	if res, _ := NewTodoWrite(nil).Execute(context.Background(), json.RawMessage(`{"todos":[]}`)); !res.IsError {
		t.Fatal("nil sink must be an error result")
	}
	if s := tool.(interface{ Summary(json.RawMessage) string }).Summary(json.RawMessage(`{"todos":[{"content":"a","status":"pending"}]}`)); s != "update todo list (1 items)" {
		t.Fatalf("summary: %q", s)
	}
}
