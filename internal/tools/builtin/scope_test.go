package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// recordGate records what the executor asks and answers allow (or deny
// for a path outside when deny is set).
type recordGate struct {
	reqs []tools.CheckRequest
	deny bool
}

func (g *recordGate) Check(_ context.Context, req tools.CheckRequest) (bool, string, error) {
	g.reqs = append(g.reqs, req)
	if g.deny && req.Path != nil && req.Path.Outside {
		return false, "outside", nil
	}
	return true, "ok", nil
}

// The file tools reach paths outside the workspace through the gate (as
// Claude Code's file tools do); without a gate they keep to the
// workspace.
func TestFileToolsOutsideThroughGate(t *testing.T) {
	ws, reg := testWorkspace(t)
	outside := t.TempDir()
	target := filepath.Join(outside, "notes.txt")
	if err := os.WriteFile(target, []byte("alpha\nbeta needle\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	gate := &recordGate{}
	ex := tools.NewExecutor(reg, gate, 0, nil, nil)
	call := func(name string, in map[string]any) tools.Result {
		raw, _ := json.Marshal(in)
		res, err := ex.ExecuteCall(context.Background(), tools.Call{SessionID: "ses_1", Name: name, Input: raw})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	last := func() tools.CheckRequest { return gate.reqs[len(gate.reqs)-1] }

	if res := call("read_file", map[string]any{"path": target}); res.IsError || res.Output != "1\talpha\n2\tbeta needle\n3\t" {
		t.Fatalf("read outside: %+v", res)
	}
	if p := last().Path; p == nil || !p.Outside || p.Abs != target || p.Write || len(last().WorkingDirs) == 0 || last().WorkingDirs[0] != ws.Root() {
		t.Fatalf("read scope: %+v %+v", p, last().WorkingDirs)
	}
	if res := call("edit_file", map[string]any{"path": target, "old_string": "alpha", "new_string": "gamma"}); res.IsError {
		t.Fatalf("edit outside: %+v", res)
	}
	if p := last().Path; p == nil || !p.Outside || !p.Write {
		t.Fatalf("edit scope: %+v", p)
	}
	if st, _ := os.Stat(target); st.Mode().Perm() != 0o640 {
		t.Fatalf("an edit changed the file mode to %v", st.Mode().Perm())
	}
	if res := call("write_file", map[string]any{"path": filepath.Join(outside, "new", "b.txt"), "content": "x"}); res.IsError {
		t.Fatalf("write outside: %+v", res)
	}
	if res := call("list_directory", map[string]any{"path": outside}); res.IsError || !strings.Contains(res.Output, "notes.txt\tfile") {
		t.Fatalf("list outside: %+v", res)
	}
	if res := call("search_files", map[string]any{"pattern": "*.txt", "path": outside}); res.IsError || !strings.Contains(res.Output, filepath.Join(outside, "new", "b.txt")) {
		t.Fatalf("search_files outside: %+v", res)
	}
	if res := call("search_text", map[string]any{"query": "needle", "path": outside}); res.IsError || res.Output != target+":2:beta needle" {
		t.Fatalf("search_text outside: %+v", res)
	}
	// Inside paths: not outside, relative names as before.
	if res := call("write_file", map[string]any{"path": "in.txt", "content": "needle"}); res.IsError {
		t.Fatal(res.Output)
	}
	if p := last().Path; p == nil || p.Outside || p.Abs != filepath.Join(ws.Root(), "in.txt") {
		t.Fatalf("inside scope: %+v", p)
	}
	if res := call("search_text", map[string]any{"query": "needle"}); res.IsError || res.Output != "in.txt:1:needle" {
		t.Fatalf("search_text inside: %+v", res)
	}
	// The gate's denial stops the call.
	gate.deny = true
	if res := call("read_file", map[string]any{"path": target}); !res.IsError || !strings.Contains(res.Output, "denied by permission policy: outside") {
		t.Fatalf("denied outside read: %+v", res)
	}
	// Without a gate the tools keep to the workspace.
	bare := tools.NewExecutor(reg, nil, 0, nil, nil)
	raw, _ := json.Marshal(map[string]any{"path": target})
	if res, _ := bare.ExecuteCall(context.Background(), tools.Call{Name: "read_file", Input: raw}); !res.IsError || !strings.Contains(res.Output, "escapes workspace root") {
		t.Fatalf("ungated outside read: %+v", res)
	}
}

// A link inside the workspace that leads outside is reported outside
// (the gate decides on where it lands); a write through a link inside
// the workspace writes the link's target.
func TestPathScopeSymlinks(t *testing.T) {
	ws, reg := testWorkspace(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	_ = os.WriteFile(secret, []byte("s"), 0o600)
	if err := os.Symlink(secret, filepath.Join(ws.Root(), "link.txt")); err != nil {
		t.Fatal(err)
	}
	sc := regGet(reg, "read_file").(tools.PathScoper).PathScope(context.Background(), json.RawMessage(`{"path":"link.txt"}`))
	if sc.Path == nil || !sc.Path.Outside || sc.Path.Abs != filepath.Join(ws.Root(), "link.txt") || sc.Path.Real != secret {
		t.Fatalf("link scope: %+v", sc.Path)
	}
	_ = os.WriteFile(filepath.Join(ws.Root(), "real.md"), []byte("old"), 0o644)
	if err := os.Symlink("real.md", filepath.Join(ws.Root(), "alias.md")); err != nil {
		t.Fatal(err)
	}
	ex := tools.NewExecutor(reg, &recordGate{}, 0, nil, nil)
	raw, _ := json.Marshal(map[string]any{"path": "alias.md", "content": "new"})
	if res, _ := ex.ExecuteCall(context.Background(), tools.Call{Name: "write_file", Input: raw}); res.IsError {
		t.Fatal(res.Output)
	}
	if b, _ := os.ReadFile(filepath.Join(ws.Root(), "real.md")); string(b) != "new" {
		t.Fatalf("target = %q", b)
	}
	if fi, _ := os.Lstat(filepath.Join(ws.Root(), "alias.md")); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a file")
	}
}

// A daemon-kept file of the session is Internal (read without asking).
func TestPathScopeSessionFile(t *testing.T) {
	_, reg := testWorkspace(t)
	outside := t.TempDir()
	log := filepath.Join(outside, "prc_1.log")
	_ = os.WriteFile(log, []byte("x"), 0o600)
	SetSessionFiles(reg, func(_ context.Context, sessionID, path string) bool {
		return sessionID == "ses_1" && filepath.Base(path) == "prc_1.log"
	})
	in, _ := json.Marshal(map[string]string{"path": log})
	ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_1"})
	sc := regGet(reg, "read_file").(tools.PathScoper).PathScope(ctx, in)
	if sc.Path == nil || sc.Path.Outside || !sc.Path.Internal {
		t.Fatalf("session file scope: %+v", sc.Path)
	}
	ctx2 := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_2"})
	if sc := regGet(reg, "read_file").(tools.PathScoper).PathScope(ctx2, in); !sc.Path.Outside || sc.Path.Internal {
		t.Fatalf("another session's file: %+v", sc.Path)
	}
}
