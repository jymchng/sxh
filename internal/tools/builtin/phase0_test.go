package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

func TestEveryBuiltinDeclaresEffects(t *testing.T) {
	want := map[string]tools.Effect{
		"read_file": tools.EffectRead, "list_directory": tools.EffectRead, "search_files": tools.EffectRead,
		"search_text": tools.EffectRead, "git_status": tools.EffectRead, "git_diff": tools.EffectRead,
		"write_file": tools.EffectWrite, "edit_file": tools.EffectWrite, "git_commit": tools.EffectWrite,
		"create_worktree": tools.EffectWrite, "remove_worktree": tools.EffectWrite,
		"execute_shell": tools.EffectShell, "notebook_edit": tools.EffectWrite,
	}
	_, reg := testWorkspace(t)
	for _, d := range reg.List() {
		eff, ok := want[d.Name]
		if !ok {
			t.Fatalf("unexpected builtin %s", d.Name)
		}
		if len(d.Effects) == 0 || !d.HasEffect(eff) {
			t.Fatalf("%s effects = %v, want %s", d.Name, d.Effects, eff)
		}
		if (eff == tools.EffectRead) != d.ReadOnly() {
			t.Fatalf("%s ReadOnly() = %v", d.Name, d.ReadOnly())
		}
	}
	shell, _ := reg.Get("execute_shell")
	if got := tools.Summarize(shell, json.RawMessage(`{"command":"rm -rf build"}`)); got != "rm -rf build" {
		t.Fatalf("shell summary = %q", got)
	}
	if got := tools.ResourceOf(shell.Definition(), json.RawMessage(`{"command":"ls"}`)); got != "ls" {
		t.Fatalf("shell resource = %q", got)
	}
}

type echoTool struct{ name string }

func (e echoTool) Definition() tools.Definition {
	return tools.Definition{Name: e.name, Description: "echo", InputSchema: schema(`{}`), Effects: []tools.Effect{tools.EffectRead}}
}
func (e echoTool) Execute(context.Context, json.RawMessage) (tools.Result, error) {
	return tools.Result{Output: e.name}, nil
}

func TestToolProvidersContributeTools(t *testing.T) {
	var gotInfo SessionInfo
	RegisterToolProvider("phase0_test_global", func(ws *workspace.Workspace, info SessionInfo) ([]tools.Tool, error) {
		gotInfo = info
		return []tools.Tool{echoTool{name: "phase0_global_tool"}}, nil
	})
	defer RegisterToolProvider("phase0_test_global", func(*workspace.Workspace, SessionInfo) ([]tools.Tool, error) { return nil, nil })

	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extra := func(*workspace.Workspace, SessionInfo) ([]tools.Tool, error) {
		return []tools.Tool{echoTool{name: "phase0_daemon_tool"}}, nil
	}
	reg, err := RegistryForSession(ws, DefaultShellConfig(), SessionInfo{SessionID: "ses_x", Config: map[string]string{"k": "v"}}, extra)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"phase0_global_tool", "phase0_daemon_tool", "read_file"} {
		if _, err := reg.Get(n); err != nil {
			t.Fatalf("missing %s: %v", n, err)
		}
	}
	if gotInfo.SessionID != "ses_x" || gotInfo.Config["k"] != "v" {
		t.Fatalf("provider saw %+v", gotInfo)
	}
	names := map[string]bool{}
	for _, d := range Definitions(extra) {
		names[d.Name] = true
	}
	if !names["phase0_global_tool"] || !names["phase0_daemon_tool"] {
		t.Fatalf("Definitions must include provider tools: %v", names)
	}
	// Duplicate names fail the registry build instead of shadowing.
	dup := func(*workspace.Workspace, SessionInfo) ([]tools.Tool, error) {
		return []tools.Tool{echoTool{name: "read_file"}}, nil
	}
	if _, err := RegistryForSession(ws, DefaultShellConfig(), SessionInfo{}, dup); err == nil {
		t.Fatal("duplicate tool name must fail")
	}
	failing := func(*workspace.Workspace, SessionInfo) ([]tools.Tool, error) { return nil, fmt.Errorf("boom") }
	if _, err := RegistryForSession(ws, DefaultShellConfig(), SessionInfo{}, failing); err == nil {
		t.Fatal("provider error must fail the build")
	}
}

type recordedEmit struct {
	mu     sync.Mutex
	events []map[string]any
}

func (r *recordedEmit) emit(sessionID, typ string, payload map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := map[string]any{"_session": sessionID, "_type": typ}
	for k, v := range payload {
		cp[k] = v
	}
	r.events = append(r.events, cp)
}

func TestShellStreamsLiveOutputThroughCallContext(t *testing.T) {
	_, reg := testWorkspace(t)
	rec := &recordedEmit{}
	exec := tools.NewExecutor(reg, nil, 10*time.Second, nil, nil)
	exec.Emit = rec.emit
	res, err := exec.ExecuteCall(context.Background(), tools.Call{
		SessionID: "ses_1", TurnID: "trn_1", CallID: "call_9", Name: "execute_shell",
		Input: json.RawMessage(`{"command":"echo one; echo two >&2; printf partial"}`),
	})
	if err != nil || res.IsError {
		t.Fatalf("run: %+v %v", res, err)
	}
	// The buffered result is unchanged by streaming.
	// stdout and stderr share one pipe: the output in the order it was
	// written, as Claude Code's Bash tool reads it (TOOL-87).
	if res.Output != "one\ntwo\npartial" {
		t.Fatalf("buffered output = %q", res.Output)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var stdout, stderr string
	for _, ev := range rec.events {
		if ev["_type"] != ToolOutputEvent || ev["_session"] != "ses_1" || ev["call_id"] != "call_9" ||
			ev["turn_id"] != "trn_1" || ev["tool"] != "execute_shell" {
			t.Fatalf("bad event %+v", ev)
		}
		switch ev["stream"] {
		case "stdout":
			stdout += ev["chunk"].(string)
		case "stderr":
			stderr += ev["chunk"].(string)
		}
	}
	if stdout != "one\ntwo\npartial" || stderr != "" {
		t.Fatalf("streamed stdout=%q stderr=%q", stdout, stderr)
	}
}

// B8: execute_shell sees the daemon environment (HOME, PATH).
func TestShellInheritsDaemonEnvironment(t *testing.T) {
	t.Setenv("SXH_B8_PROBE", "visible")
	_, reg := testWorkspace(t)
	res := run(t, reg, "execute_shell", `{"command":"echo \"$SXH_B8_PROBE|$HOME\"; command -v sh"}`)
	if res.IsError {
		t.Fatalf("shell: %+v", res)
	}
	lines := strings.Split(res.Output, "\n")
	if !strings.HasPrefix(lines[0], "visible|") || strings.HasSuffix(lines[0], "|") {
		t.Fatalf("env not inherited: %q", res.Output)
	}
}

func TestLiveOutputCapsAndChunks(t *testing.T) {
	var n int
	var truncated bool
	l := newLiveOutput(func(_ string, p map[string]any) {
		if p["truncated"] == true {
			truncated = true
			return
		}
		if len(p["chunk"].(string)) > liveChunkMax {
			t.Fatalf("chunk too large: %d", len(p["chunk"].(string)))
		}
		n += len(p["chunk"].(string))
	})
	big := strings.Repeat("x", liveChunkMax*3+10) // no newline: split by size
	l.write("stdout", []byte(big))
	l.flush()
	if n != len(big) {
		t.Fatalf("emitted %d of %d", n, len(big))
	}
	for i := 0; i < liveCap/liveChunkMax+2; i++ {
		l.write("stdout", []byte(strings.Repeat("y", liveChunkMax)))
	}
	if !truncated {
		t.Fatal("live output must be capped with a truncated marker")
	}
}
