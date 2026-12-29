package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// exitedEnv prepares a run that counts its Cleanup and Exited calls.
type exitedEnv struct{ cleaned, exited *int }

func (e exitedEnv) PrepareShell(context.Context, ShellPrepare) (*ShellRun, error) {
	return &ShellRun{Argv: []string{"true"}, Dir: "/", Sandboxed: true, Cleanup: func() { *e.cleaned++ },
		Exited: func(procs.Process) procs.ExitNote { *e.exited++; return procs.ExitNote{} }}, nil
}

// movingRunner moves every command to the background, or fails.
type movingRunner struct {
	req *ShellRequest
	err error
}

func (r movingRunner) RunShell(_ context.Context, req ShellRequest) (execution.Result, *BackgroundProcess, error) {
	*r.req = req
	return execution.Result{}, &BackgroundProcess{ID: "prc_1"}, nil
}

func (r movingRunner) StartBackground(_ context.Context, req ShellRequest) (*BackgroundProcess, error) {
	*r.req = req
	return &BackgroundProcess{ID: "prc_1"}, r.err
}

// What a sandboxed command needs while it runs (its guards, its entrance
// to the network proxy) is released when it ends, not when its call
// returns because it runs in the background.
func TestBackgroundCommandKeepsItsSandbox(t *testing.T) {
	for _, tc := range []struct {
		name, args string
		err        error
	}{
		{"moved", `{"command":"make"}`, nil},
		{"started", `{"command":"make","run_in_background":true}`, nil},
		{"not started", `{"command":"make","run_in_background":true}`, errors.New("limit")},
	} {
		var cleaned, exited int
		var req ShellRequest
		sh := &executeShell{ws: &workspace.Workspace{}, cfg: ShellConfig{Runner: movingRunner{&req, tc.err}, Env: exitedEnv{&cleaned, &exited}}}
		ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_1", CallID: "call_1"})
		if _, err := sh.Execute(ctx, json.RawMessage(tc.args)); err != nil {
			t.Fatal(err)
		}
		if tc.err != nil {
			if cleaned != 1 {
				t.Errorf("%s: cleaned %d times, want 1", tc.name, cleaned)
			}
			continue
		}
		if cleaned != 0 || req.OnExit == nil {
			t.Fatalf("%s: cleaned %d times while it runs; OnExit set: %v", tc.name, cleaned, req.OnExit != nil)
		}
		if req.OnExit(procs.Process{}); exited != 1 {
			t.Errorf("%s: the end is not reported", tc.name)
		}
	}
}

// OWN-122: the process of a foreground command is told in a tool.output
// event once the command runs (feature tool_output_process_id): a
// client names by it the task of a command that runs for long, and the
// command keeps the id when it moves to the background.
func TestForegroundCommandTellsItsProcess(t *testing.T) {
	var req ShellRequest
	sh := &executeShell{ws: &workspace.Workspace{}, cfg: ShellConfig{Runner: movingRunner{&req, nil}, Env: exitedEnv{new(int), new(int)}}}
	var got []map[string]any
	ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_1", CallID: "call_1",
		Emit: func(typ string, p map[string]any) {
			if typ == ToolOutputEvent {
				got = append(got, p)
			}
		}})
	if _, err := sh.Execute(ctx, json.RawMessage(`{"command":"make","description":"Build"}`)); err != nil {
		t.Fatal(err)
	}
	if req.OnStart == nil {
		t.Fatal("the runner is not asked to tell the process")
	}
	got = nil
	req.OnStart("prc_9")
	if len(got) != 1 || got[0]["process_id"] != "prc_9" || got[0]["chunk"] != "" || got[0]["description"] != "Build" || got[0]["started"] != nil {
		t.Errorf("tool.output of the start: %v", got)
	}
}
