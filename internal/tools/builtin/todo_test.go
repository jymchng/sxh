package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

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
		`{"todos":[{"content":"Read","activeForm":"Reading","status":"completed"},{"content":"Fix","activeForm":"Fixing","status":"in_progress","id":"x","extra":1},{"content":"Test","activeForm":"Testing","status":"pending"}]}`))
	if err != nil || res.IsError {
		t.Fatalf("execute: %v %+v", err, res)
	}
	if len(saved) != 1 || len(saved[0]) != 3 || saved[0][1].ActiveForm != "Fixing" || saved[0][1].ID != "2" || saved[0][2].ActiveForm != "Testing" || saved[0][2].ID != "3" {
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
		`{"todos":[{"content":"","activeForm":"a","status":"pending"}]}`,
		`{"todos":[{"content":"a","status":"pending"}]}`,
		`{"todos":[{"content":"a","active_form":"A","status":"pending"}]}`,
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
	// Claude Code's item checks (2.1.337, bundle bW and its validator):
	// value issues alone are the validator's JSON; with a missing or
	// mistyped parameter, the listed form.
	for in, want := range map[string]string{
		`{"todos":[{"content":"a","active_form":"A","status":"pending"}]}`: "InputValidationError: TodoWrite failed due to the following issue:\nThe required parameter `todos[0].activeForm` is missing",
		`{"todos":[{"content":1,"activeForm":"A","status":"pending"},{"status":"done"}],"x":1}`: "InputValidationError: TodoWrite failed due to the following issues:\n" +
			"The required parameter `todos[1].content` is missing\nThe required parameter `todos[1].activeForm` is missing\n" +
			"An unexpected parameter `x` was provided\nThe parameter `todos[0].content` type is expected as `string` but provided as `number`\n" +
			"The parameter `todos[1].status` is invalid: Invalid option: expected one of \"pending\"|\"in_progress\"|\"completed\"",
		`{"todos":[{"content":"","activeForm":"A","status":"pending"}]}`: `InputValidationError: [
  {
    "origin": "string",
    "code": "too_small",
    "minimum": 1,
    "inclusive": true,
    "path": [
      "todos",
      0,
      "content"
    ],
    "message": "Content cannot be empty"
  }
]`,
		`{"todos":[{"content":"a","activeForm":"","status":"later"}]}`: `InputValidationError: [
  {
    "code": "invalid_value",
    "values": [
      "pending",
      "in_progress",
      "completed"
    ],
    "path": [
      "todos",
      0,
      "status"
    ],
    "message": "Invalid option: expected one of \"pending\"|\"in_progress\"|\"completed\""
  },
  {
    "origin": "string",
    "code": "too_small",
    "minimum": 1,
    "inclusive": true,
    "path": [
      "todos",
      0,
      "activeForm"
    ],
    "message": "Active form cannot be empty"
  }
]`,
	} {
		if res, _ := tool.Execute(context.Background(), json.RawMessage(in)); res.Output != want {
			t.Errorf("%s:\n%s\nwant\n%s", in, res.Output, want)
		}
	}
	// Claude Code takes several items in progress at once.
	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"todos":[{"content":"a","activeForm":"A","status":"in_progress"},{"content":"b","activeForm":"B","status":"in_progress"}]}`))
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
	if s := tool.(interface{ Summary(json.RawMessage) string }).Summary(json.RawMessage(`{"todos":[{"content":"a","activeForm":"A","status":"pending"}]}`)); s != "update todo list (1 items)" {
		t.Fatalf("summary: %q", s)
	}
}
