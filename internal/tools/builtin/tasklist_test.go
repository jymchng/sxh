package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tasks"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

func taskTools(t *testing.T, hooks func(context.Context, string, tasks.Task) []string) (map[string]tools.Tool, *tasks.Store) {
	store := tasks.New(t.TempDir())
	out := map[string]tools.Tool{}
	for _, tl := range NewTaskTools(TaskEnv{Store: store, ListID: func(context.Context) string { return "L" }, Hooks: hooks}) {
		out[tl.Definition().Name] = tl
	}
	return out, store
}

func runTask(t *testing.T, tl tools.Tool, in string) tools.Result {
	t.Helper()
	res, err := tl.Execute(context.Background(), json.RawMessage(in))
	if err != nil {
		t.Fatalf("%s %s: %v", tl.Definition().Name, in, err)
	}
	return res
}

// TOOL-94: the definitions are Claude Code's captured ones and the
// results its texts (docs/cc-parity/captures/tasks/001-task-tools-p.json).
func TestTaskToolsAsClaudeCode(t *testing.T) {
	tt, _ := taskTools(t, nil)
	for _, n := range TaskToolNames {
		d := tt[n].Definition()
		if d.Description != ccdefs.Description(n) || string(d.InputSchema) != string(ccdefs.Schema(n)) {
			t.Errorf("%s: not Claude Code's definition", n)
		}
	}
	steps := []struct{ tool, in, want string }{
		{"TaskCreate", `{"subject":"Write a","description":"Write a."}`, "Task #1 created successfully: Write a"},
		{"TaskCreate", `{"description":"Write b.","subject":"Write b"}`, "Task #2 created successfully: Write b"},
		{"TaskCreate", `{"description":"Write c.","subject":"Write c"}`, "Task #3 created successfully: Write c"},
		{"TaskUpdate", `{"status":"in_progress","taskId":"1"}`, "Updated task #1 status"},
		{"TaskList", `{}`, "#1 [in_progress] Write a\n#2 [pending] Write b\n#3 [pending] Write c"},
		{"TaskGet", `{"taskId":"1"}`, "Task #1: Write a\nStatus: in_progress\nDescription: Write a."},
		{"TaskUpdate", `{"status":"completed","taskId":"1"}`, "Updated task #1 status"},
		// Dependencies, owners, several fields, deletion.
		{"TaskUpdate", `{"taskId":"3","addBlockedBy":["2"],"owner":"me","subject":"Write C"}`, "Updated task #3 subject, owner, blockedBy"},
		{"TaskList", `{}`, "#1 [completed] Write a\n#2 [pending] Write b\n#3 [pending] Write C (me) [blocked by #2]"},
		{"TaskGet", `{"taskId":"2"}`, "Task #2: Write b\nStatus: pending\nDescription: Write b.\nBlocks: #3"},
		{"TaskGet", `{"taskId":"3"}`, "Task #3: Write C\nStatus: pending\nDescription: Write c.\nBlocked by: #2"},
		{"TaskUpdate", `{"taskId":"3","addBlocks":["9"]}`, "Updated task #3 \n\nNo dependency added between #3 and #9: one of the tasks is missing or could not be read"},
		{"TaskUpdate", `{"taskId":"2","status":"deleted"}`, "Updated task #2 deleted"},
		{"TaskGet", `{"taskId":"3"}`, "Task #3: Write C\nStatus: pending\nDescription: Write c."},
		{"TaskUpdate", `{"taskId":"2","status":"completed"}`, "Task not found"},
		{"TaskGet", `{"taskId":"2"}`, "Task not found"},
		{"TaskUpdate", `{"taskId":"3","metadata":{"a":1}}`, "Updated task #3 metadata"},
		{"TaskCreate", `{"subject":"Write d","description":"d","metadata":{"_internal":true}}`, "Task #4 created successfully: Write d"},
		{"TaskList", `{}`, "#1 [completed] Write a\n#3 [pending] Write C (me)"},
	}
	for _, s := range steps {
		res := runTask(t, tt[s.tool], s.in)
		if res.IsError || res.Output != s.want {
			t.Errorf("%s %s:\n%q (error %v)\nwant %q", s.tool, s.in, res.Output, res.IsError, s.want)
		}
	}
	tt2, _ := taskTools(t, nil)
	if res := runTask(t, tt2["TaskList"], `{}`); res.Output != "No tasks found" {
		t.Errorf("empty list: %q", res.Output)
	}
}

// TOOL-94: the shapes Claude Code repairs (Pao, sDn).
func TestTaskInputCoercion(t *testing.T) {
	tt, store := taskTools(t, nil)
	for _, in := range []string{
		`{"title":"A"}`,
		`{"task":{"name":"B","content":"b desc","status":"pending"}}`,
		`{"task":"C"}`,
		`{"subject":"D","active_form":"Doing D","priority":"high"}`,
	} {
		if res := runTask(t, tt["TaskCreate"], in); res.IsError {
			t.Fatalf("%s: %s", in, res.Output)
		}
	}
	got := store.List("L")
	if got[0].Subject != "A" || got[0].Description != "A" || got[1].Subject != "B" || got[1].Description != "b desc" ||
		got[2].Subject != "C" || got[2].Description != "C" || got[3].ActiveForm != "Doing D" {
		t.Fatalf("%+v", got)
	}
	if res := runTask(t, tt["TaskUpdate"], `{"task_id":"1","status":"completed"}`); res.Output != "Updated task #1 status" {
		t.Fatal(res.Output)
	}
	if s := shortSubject(strings.Repeat("word ", 30)); len(s) > 80 || strings.HasSuffix(s, " ") {
		t.Fatalf("%q", s)
	}
}

func TestTaskToolErrors(t *testing.T) {
	tt, _ := taskTools(t, nil)
	cases := []struct{ tool, in, want string }{
		{"TaskCreate", `{"todos":[{"content":"x"}]}`, "InputValidationError: TaskCreate creates ONE task per call and has no `tasks` or `todos` parameter. Call TaskCreate once per task, passing `subject` (a brief title) and `description` (what needs to be done) as top-level string parameters.\n\nTaskCreate failed due to the following issues:\nThe required parameter `subject` is missing\nThe required parameter `description` is missing\nAn unexpected parameter `todos` was provided"},
		{"TaskCreate", `{"prompt":"do x","subagent_type":"Explore"}`, "InputValidationError: This call used Agent-tool parameters (`prompt`/`subagent_type`). TaskCreate adds an item to the task list and takes `subject` and `description` string parameters. To delegate work to a subagent, use the Agent tool instead.\n\nTaskCreate failed due to the following issues:\nThe required parameter `subject` is missing\nThe required parameter `description` is missing\nAn unexpected parameter `prompt` was provided\nAn unexpected parameter `subagent_type` was provided"},
		{"TaskCreate", `{}`, "InputValidationError: TaskCreate failed due to the following issues:\nThe required parameter `subject` is missing\nThe required parameter `description` is missing"},
		// Claude Code 2.1.341 (captured live): a blank subject alone.
		{"TaskCreate", `{"subject":"  "}`, "InputValidationError: TaskCreate failed due to the following issue:\nThe required parameter `description` is missing"},
		{"TaskGet", `{"taskId":1}`, "InputValidationError: TaskGet failed due to the following issue:\nThe parameter `taskId` type is expected as `string` but provided as `number`"},
		{"TaskList", `{"x":1}`, "InputValidationError: TaskList failed due to the following issue:\nAn unexpected parameter `x` was provided"},
		{"TaskUpdate", `{"taskId":"1","status":"done"}`, taskStatusIssue},
	}
	for _, c := range cases {
		res := runTask(t, tt[c.tool], c.in)
		if !res.IsError || res.Output != c.want {
			t.Errorf("%s %s:\n%q\nwant %q", c.tool, c.in, res.Output, c.want)
		}
	}
}

// TOOL-98: TaskCreated and TaskCompleted hooks block with their feedback.
func TestTaskHooksBlock(t *testing.T) {
	var events []string
	tt, store := taskTools(t, func(_ context.Context, ev string, task tasks.Task) []string {
		events = append(events, ev+" "+task.ID+" "+task.Subject)
		if task.Subject == "blocked" {
			return []string{ev + " hook feedback:\nno"}
		}
		return nil
	})
	res := runTask(t, tt["TaskCreate"], `{"subject":"blocked","description":"x"}`)
	if !res.IsError || res.Output != "TaskCreated hook feedback:\nno" || len(store.List("L")) != 0 {
		t.Fatalf("create blocked: %+v", res)
	}
	runTask(t, tt["TaskCreate"], `{"subject":"ok","description":"x"}`)
	res = runTask(t, tt["TaskUpdate"], `{"taskId":"2","status":"completed","subject":"blocked"}`)
	if res.IsError || res.Output != "TaskCompleted hook feedback:\nno" || store.Get("L", "2").Status != tasks.Pending {
		t.Fatalf("complete blocked: %+v %+v", res, store.Get("L", "2"))
	}
	if strings.Join(events, "|") != "TaskCreated 1 blocked|TaskCreated 2 ok|TaskCompleted 2 blocked" {
		t.Fatalf("events %v", events)
	}
}

// Claude Code 2.1.341 (captured live): a blank subject with a
// description creates the task. 2.1.358 (request log,
// tests/parity/told/auto-tasklist): the line carries the subject as
// given, so an empty one leaves "successfully: " with its space.
func TestTaskCreateBlankSubject(t *testing.T) {
	tt, _ := taskTools(t, nil)
	if res := runTask(t, tt["TaskCreate"], `{"subject":"   ","description":"blank one"}`); res.IsError || res.Output != "Task #1 created successfully:    " {
		t.Fatalf("%+v", res)
	}
	if res := runTask(t, tt["TaskCreate"], `{"description":"only desc"}`); res.IsError || res.Output != "Task #2 created successfully: only desc" {
		t.Fatalf("%+v", res)
	}
}
