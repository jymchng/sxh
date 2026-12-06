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

// stopRecorder stands in for process_stop: it records its input.
type stopRecorder struct{ got json.RawMessage }

func (s *stopRecorder) Definition() tools.Definition {
	return tools.Definition{Name: "process_stop", InputSchema: schema(`{"process_id":{"type":"string"}}`)}
}

func (s *stopRecorder) Execute(_ context.Context, in json.RawMessage) (tools.Result, error) {
	s.got = in
	return tools.Result{Output: "stopped"}, nil
}

// BG-29 / COMP-19: the texts in Claude Code's words name TaskStop and
// Read; the registry answers to both as aliases of process_stop and
// read_file, not listed to the model.
func TestClaudeCodeAliases(t *testing.T) {
	ws, reg := testWorkspace(t)
	stop := &stopRecorder{}
	if err := reg.Register(stop); err != nil {
		t.Fatal(err)
	}
	RegisterClaudeCodeAliases(reg)
	for _, d := range reg.List() {
		if d.Name == "TaskStop" || d.Name == "Read" {
			t.Fatalf("alias listed: %s", d.Name)
		}
	}
	if err := os.WriteFile(filepath.Join(ws.Root(), "f.txt"), []byte("one\ntwo\nthree\nfour\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exec := tools.NewExecutor(reg, nil, 5*time.Second, observability.NewNopLogger(), nil)
	res, err := exec.ExecuteCall(context.Background(), tools.Call{SessionID: "ses_1", Name: "Read", Input: json.RawMessage(`{"file_path":"f.txt","offset":2,"limit":2}`)})
	if err != nil || res.IsError || res.Output != "2\ttwo\n3\tthree" {
		t.Fatalf("Read: %+v %v", res, err)
	}
	res, err = exec.ExecuteCall(context.Background(), tools.Call{SessionID: "ses_1", Name: "TaskStop", Input: json.RawMessage(`{"task_id":"prc_7"}`)})
	if err != nil || res.IsError || string(stop.got) != `{"process_id":"prc_7"}` {
		t.Fatalf("TaskStop: %+v %v input %s", res, err, stop.got)
	}
	if name, in := reg.Resolve("TaskStop", json.RawMessage(`{"shell_id":"prc_8"}`)); name != "process_stop" || string(in) != `{"process_id":"prc_8"}` {
		t.Fatalf("shell_id: %s %s", name, in)
	}
	// A registry without process_stop has no TaskStop.
	_, bare := testWorkspace(t)
	RegisterClaudeCodeAliases(bare)
	if name, _ := bare.Resolve("TaskStop", nil); name != "TaskStop" {
		t.Fatalf("TaskStop without process_stop resolved to %s", name)
	}
}

// read_file reads a daemon-kept file of the calling session outside the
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
		res, err := regGet(reg, "read_file").Execute(ctx, in)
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
