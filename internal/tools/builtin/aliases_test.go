package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/tools"
)

// stopRecorder stands in for TaskStop: it records its input.
type stopRecorder struct{ got json.RawMessage }

func (s *stopRecorder) Definition() tools.Definition {
	return tools.Definition{Name: "TaskStop", InputSchema: schema(`{"task_id":{"type":"string"}}`)}
}

func (s *stopRecorder) Execute(_ context.Context, in json.RawMessage) (tools.Result, error) {
	s.got = in
	return tools.Result{Output: "stopped"}, nil
}

// TOOL-63: Claude Code 2.1.337's legacy names (KillShell, KillBash for
// TaskStop) reach their tool; they are not listed to the model.
func TestClaudeCodeAliases(t *testing.T) {
	_, reg := testWorkspace(t)
	stop := &stopRecorder{}
	if err := reg.Register(stop); err != nil {
		t.Fatal(err)
	}
	RegisterClaudeCodeAliases(reg)
	for _, d := range reg.List() {
		if d.Name == "KillShell" || d.Name == "KillBash" {
			t.Fatalf("alias listed: %s", d.Name)
		}
	}
	exec := tools.NewExecutor(reg, nil, 5*time.Second, observability.NewNopLogger(), nil)
	for _, name := range []string{"TaskStop", "KillShell", "KillBash"} {
		res, err := exec.ExecuteCall(context.Background(), tools.Call{SessionID: "ses_1", Name: name, Input: json.RawMessage(`{"task_id":"prc_7"}`)})
		if err != nil || res.IsError || string(stop.got) != `{"task_id":"prc_7"}` {
			t.Fatalf("%s: %+v %v input %s", name, res, err, stop.got)
		}
	}
	if target, ok := ClaudeCodeTarget("Task"); !ok || target != "Agent" {
		t.Fatalf("Task -> %q %v", target, ok)
	}
	// A registry without TaskStop has no KillShell.
	_, bare := testWorkspace(t)
	RegisterClaudeCodeAliases(bare)
	if name, _ := bare.Resolve("KillShell", nil); name != "KillShell" {
		t.Fatalf("KillShell without TaskStop resolved to %s", name)
	}
}

// Read reads a daemon-kept file of the calling session outside the
// workspace (the output file a notice names), and nothing else there.
func TestReadFileSessionFiles(t *testing.T) {
	_, reg := testWorkspace(t)
	outside := t.TempDir()
	log := filepath.Join(outside, "prc_1.log")
	other := filepath.Join(outside, "secret.txt")
	for _, p := range []string{log, other} {
		if err := os.WriteFile(p, []byte("data of "+filepath.Base(p)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	SetSessionFiles(reg, func(_ context.Context, sessionID, path string) bool {
		return sessionID == "ses_1" && filepath.Base(path) == "prc_1.log"
	})
	read := func(session, path string) tools.Result {
		ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: session})
		in, _ := json.Marshal(map[string]string{"path": path})
		res, err := regGet(reg, "Read").Execute(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := read("ses_1", log); res.IsError || res.Output != "1\tdata of prc_1.log\n2\t" {
		t.Fatalf("session log: %+v", res)
	}
	if res := read("ses_2", log); !res.IsError {
		t.Fatalf("another session read the log: %+v", res)
	}
	if res := read("ses_1", other); !res.IsError || !strings.Contains(res.Output, "escapes workspace root") {
		t.Fatalf("outside file: %+v", res)
	}
	// A link named like a session file that leads elsewhere is refused.
	link := filepath.Join(outside, "x", "prc_1.log")
	_ = os.MkdirAll(filepath.Dir(link), 0o700)
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	if res := read("ses_1", link); !res.IsError {
		t.Fatalf("symlink followed: %+v", res)
	}
}
