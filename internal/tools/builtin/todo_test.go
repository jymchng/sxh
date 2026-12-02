package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/memory"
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
		"two in progress": {{Content: "a", Status: TodoInProgress}, {Content: "b", Status: TodoInProgress}},
		"empty content":   {{Content: "  ", Status: TodoPending}},
		"no status":       {{Content: "a"}},
		"unknown status":  {{Content: "a", Status: "done"}},
		"duplicate id":    {{ID: "x", Content: "a", Status: TodoPending}, {ID: "x", Content: "b", Status: TodoPending}},
		"long content":    {{Content: long, Status: TodoPending}},
		"long id":         {{ID: strings.Repeat("i", maxTodoID+1), Content: "a", Status: TodoPending}},
		"multi-line":      {{Content: "a\nb", Status: TodoPending}},
		"too many":        many,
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
	if def.Name != "todo_write" || !json.Valid(def.InputSchema) || def.Description == "" {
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
	if !strings.Contains(res.Output, "1 completed, 1 in progress, 1 pending") || !strings.Contains(res.Output, "[in_progress] Fix (id 2)") {
		t.Fatalf("output: %s", res.Output)
	}
	if res.Data["total"] != 3 || res.Data["completed"] != 1 {
		t.Fatalf("data: %+v", res.Data)
	}

	// Full replace: the next call is the whole list; an empty list clears.
	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"todos":[]}`))
	if res.IsError || res.Output != "Todos cleared." || len(saved) != 2 || len(saved[1]) != 0 {
		t.Fatalf("clear: %+v %+v", res, saved)
	}

	// Rejections change nothing and tell the model why.
	for _, in := range []string{
		`{"todos":[{"content":"a","status":"in_progress"},{"content":"b","status":"in_progress"}]}`,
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
	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"todos":[{"content":"a","status":"in_progress"},{"content":"b","status":"in_progress"}]}`))
	if !strings.Contains(res.Output, "at most one todo may be in_progress") {
		t.Fatalf("message: %s", res.Output)
	}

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

func TestMemoryTool(t *testing.T) {
	store := memory.NewManager(t.TempDir()).Store("/repo")
	var notified [][]memory.Change
	tool := NewMemory(store, func(_ context.Context, c []memory.Change) { notified = append(notified, c) })
	def := tool.Definition()
	if def.Name != "memory" || !json.Valid(def.InputSchema) {
		t.Fatalf("definition: %+v", def)
	}
	run := func(in string) (string, bool) {
		t.Helper()
		res, err := tool.Execute(context.Background(), json.RawMessage(in))
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		return res.Output, res.IsError
	}

	if out, isErr := run(`{"command":"create","path":"/memories/project/notes.md","file_text":"alpha\nbeta\n"}`); isErr || !strings.Contains(out, "File created successfully") {
		t.Fatalf("create: %s", out)
	}
	if out, isErr := run(`{"command":"view","path":"/memories/project/notes.md"}`); isErr || !strings.Contains(out, "     2\tbeta") {
		t.Fatalf("view: %s", out)
	}
	if len(notified) != 1 || notified[0][0].Op != memory.OpCreated {
		t.Fatalf("view must not notify, create must: %+v", notified)
	}
	run(`{"command":"str_replace","path":"/memories/project/notes.md","old_str":"beta","new_str":"gamma"}`)
	run(`{"command":"insert","path":"/memories/project/notes.md","insert_line":0,"insert_text":"top"}`)
	run(`{"command":"rename","old_path":"/memories/project/notes.md","new_path":"/memories/user/notes.md"}`)
	if got, _, err := store.Read(memory.ScopeUser, "notes.md"); err != nil || got != "top\nalpha\ngamma\n" {
		t.Fatalf("content: %v %q", err, got)
	}
	run(`{"command":"delete","path":"/memories/user/notes.md"}`)
	if len(notified) != 5 || notified[3][0].FromScope != memory.ScopeProject || notified[4][0].Op != memory.OpDeleted {
		t.Fatalf("notifications: %+v", notified)
	}

	// Traversal and escapes come back as error results; nothing is
	// notified and nothing outside the store is touched.
	for _, in := range []string{
		`{"command":"view","path":"/memories/project/../../../etc/passwd"}`,
		`{"command":"view","path":"/etc/passwd"}`,
		`{"command":"create","path":"/memories/project/../escape.md","file_text":"x"}`,
		`{"command":"create","path":"../escape.md","file_text":"x"}`,
		`{"command":"rename","old_path":"/memories/project/a.md","new_path":"/tmp/out.md"}`,
		`{"command":"delete","path":"/memories"}`,
		`{"command":"view","path":"/memories/project/%2e%2e/x"}`,
		`{"command":"shell","path":"/memories"}`,
		`{"command":"view"}`,
		`{"path":"/memories"}`,
		`[]`,
	} {
		out, isErr := run(in)
		if !isErr || !strings.HasPrefix(out, "Error") {
			t.Errorf("%s: accepted: %s", in, out)
		}
	}
	if len(notified) != 5 {
		t.Fatalf("a rejected command notified: %+v", notified)
	}
	if res, _ := NewMemory(nil, nil).Execute(context.Background(), json.RawMessage(`{"command":"view","path":"/memories"}`)); !res.IsError {
		t.Fatal("nil store must be an error result")
	}
	if s := tool.(interface{ Summary(json.RawMessage) string }).Summary(json.RawMessage(`{"command":"rename","old_path":"/memories/user/a","new_path":"/memories/user/b"}`)); s != "memory rename /memories/user/a -> /memories/user/b" {
		t.Fatalf("summary: %q", s)
	}
}
