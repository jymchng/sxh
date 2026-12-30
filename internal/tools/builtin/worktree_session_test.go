package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

type fakeMover struct {
	enter []WorktreeEnter
	exit  []WorktreeExit
}

func (f *fakeMover) EnterWorktree(_ context.Context, ws *workspace.Workspace, r WorktreeEnter) (tools.Result, error) {
	f.enter = append(f.enter, r)
	return tools.Result{Output: "entered"}, nil
}

func (f *fakeMover) ExitWorktree(_ context.Context, ws *workspace.Workspace, r WorktreeExit) (tools.Result, error) {
	f.exit = append(f.exit, r)
	return tools.Result{Output: "exited"}, nil
}

// TOOL-50: Claude Code's name rules and texts.
func TestWorktreeNameError(t *testing.T) {
	for name, want := range map[string]string{
		"feat":                  "",
		"team/feat-1.x_y":       "",
		strings.Repeat("a", 64): "",
		strings.Repeat("a", 65): "Invalid worktree name: must be 64 characters or fewer (got 65)",
		"a/../b":                `Invalid worktree name "a/../b": must not contain "." or ".." path segments`,
		".git":                  `Invalid worktree name ".git": ".git" is a reserved git directory name`,
		"a b":                   `Invalid worktree name "a b": each "/"-separated segment must be non-empty and contain only letters, digits, dots, underscores, and dashes`,
		"a//b":                  `Invalid worktree name "a//b": each "/"-separated segment must be non-empty`,
		"":                      `Invalid worktree name "": each "/"-separated segment must be non-empty`,
	} {
		got := WorktreeNameError(name)
		if (want == "") != (got == "") || !strings.HasPrefix(got, want) {
			t.Errorf("WorktreeNameError(%q) = %q, want %q", name, got, want)
		}
	}
}

// TOOL-50, TOOL-51: input validation before the mover runs; the Claude
// Code names are call aliases.
func TestWorktreeToolsInput(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &fakeMover{}
	reg := tools.NewRegistry()
	for _, tl := range NewWorktreeTools(ws, m) {
		if err := reg.Register(tl); err != nil {
			t.Fatal(err)
		}
	}
	RegisterClaudeCodeAliases(reg)
	run := func(name, in string) tools.Result {
		t.Helper()
		tl, err := reg.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tl.Execute(context.Background(), json.RawMessage(in))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if r := run(ToolEnterWorktree, `{"name":"a","path":"/x"}`); !r.IsError || r.Output != "InputValidationError: [\n  {\n    \"code\": \"custom\",\n    \"path\": [],\n    \"message\": \"Provide at most one of `name` or `path`, not both.\"\n  }\n]" {
		t.Fatalf("both: %+v", r)
	}
	if r := run(ToolEnterWorktree, `{"name":"a b"}`); !r.IsError || r.Output != "InputValidationError: [\n  {\n    \"code\": \"custom\",\n    \"message\": \"Invalid worktree name \\\"a b\\\": each \\\"/\\\"-separated segment must be non-empty and contain only letters, digits, dots, underscores, and dashes\",\n    \"path\": [\n      \"name\"\n    ]\n  }\n]" {
		t.Fatalf("bad name: %+v", r)
	}
	// Both wrong: both said (Claude Code 2.1.358, live, 2026-12-30); an
	// empty name is no name, with a path too.
	if r := run(ToolEnterWorktree, `{"name":"a b","path":"x"}`); !r.IsError || r.Output != "InputValidationError: [\n  {\n    \"code\": \"custom\",\n    \"message\": \"Invalid worktree name \\\"a b\\\": each \\\"/\\\"-separated segment must be non-empty and contain only letters, digits, dots, underscores, and dashes\",\n    \"path\": [\n      \"name\"\n    ]\n  },\n  {\n    \"code\": \"custom\",\n    \"path\": [],\n    \"message\": \"Provide at most one of `name` or `path`, not both.\"\n  }\n]" {
		t.Fatalf("bad name and a path: %+v", r)
	}
	if r := run(ToolEnterWorktree, `{"name":"","path":"/x"}`); !r.IsError || !strings.Contains(r.Output, `Invalid worktree name \"\":`) || strings.Contains(r.Output, "at most one") {
		t.Fatalf("empty name and a path: %+v", r)
	}
	if r := run(ToolExitWorktree, `{"action":"drop"}`); !r.IsError || r.Output != `action must be "keep" or "remove"` {
		t.Fatalf("bad action: %+v", r)
	}
	if len(m.enter)+len(m.exit) != 0 {
		t.Fatalf("mover ran on invalid input: %+v %+v", m.enter, m.exit)
	}
	run(ToolEnterWorktree, `{}`)
	run(ToolEnterWorktree, `{"path":" /w "}`)
	run(ToolExitWorktree, `{"action":"remove","discard_changes":true}`)
	if len(m.enter) != 2 || m.enter[0] != (WorktreeEnter{}) || m.enter[1].Path != "/w" ||
		len(m.exit) != 1 || m.exit[0] != (WorktreeExit{Action: "remove", DiscardChanges: true}) {
		t.Fatalf("mover calls: %+v %+v", m.enter, m.exit)
	}
	var schema map[string]any
	if err := json.Unmarshal(NewWorktreeTools(ws, m)[1].Definition().InputSchema, &schema); err != nil || schema["required"].([]any)[0] != "action" {
		t.Fatalf("exit schema: %v %v", schema, err)
	}
}

// TOOL-53: the task tool's isolation and name parameters.
func TestTaskIsolationInput(t *testing.T) {
	var got []TaskRequest
	tl := NewTaskTool("d", func(_ context.Context, r TaskRequest) (tools.Result, error) {
		got = append(got, r)
		return tools.Result{Output: "ok"}, nil
	})
	exec := func(in string) tools.Result {
		r, err := tl.Execute(context.Background(), json.RawMessage(in))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := exec(`{"description":"d","prompt":"p","isolation":"vm"}`); !r.IsError || !strings.Contains(r.Output, `Invalid option: expected one of "worktree"|"remote"`) {
		t.Fatalf("unknown isolation: %+v", r)
	}
	if r := exec(`{"description":"d","prompt":"p","model":"gpt-x"}`); !r.IsError || !strings.Contains(r.Output, `expected one of "sonnet"|"opus"|"haiku"|"fable"`) {
		t.Fatalf("unknown model: %+v", r)
	}
	exec(`{"description":"d","prompt":"p","isolation":"worktree","name":"my-agent"}`) // 2.1.358: letters, digits, _ and - only
	exec(`{"description":"d","prompt":"p","isolation":"remote","model":"opus"}`)
	if len(got) != 2 || got[0].Isolation != "worktree" || got[0].Name != "my-agent" || got[1].Isolation != "remote" || got[1].Model != "opus" {
		t.Fatalf("requests: %+v", got)
	}
}

// Workspace.Rebase moves the root the tools resolve against.
func TestWorkspaceRebase(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	ws, err := workspace.New(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Rebase(b); err != nil {
		t.Fatal(err)
	}
	if p, err := ws.Resolve("f"); err != nil || !strings.HasPrefix(p, b) {
		t.Fatalf("resolve after rebase: %q %v", p, err)
	}
	if err := ws.Rebase(b + "/missing"); err == nil || ws.Root() != b {
		t.Fatalf("rebase onto a missing dir: %v root %q", err, ws.Root())
	}
}
