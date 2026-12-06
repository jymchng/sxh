package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

func shellRegistry(t *testing.T, cfg ShellConfig) (*workspace.Workspace, *tools.Registry) {
	t.Helper()
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := RegisterAll(reg, ws, cfg); err != nil {
		t.Fatal(err)
	}
	return ws, reg
}

func needBash(t *testing.T) {
	t.Helper()
	if shellenv.Detect("", os.Getenv("SHELL")).Kind == shellenv.Posix {
		t.Skip("neither bash nor zsh is installed")
	}
}

// The model's commands run in the user's shell, so bash syntax works
// (it fails in dash, which is /bin/sh on Debian and Ubuntu).
func TestShellRunsBashSyntax(t *testing.T) {
	if shellenv.Detect("", os.Getenv("SHELL")).Kind != shellenv.Bash {
		t.Skip("bash is not the detected shell")
	}
	_, reg := shellRegistry(t, DefaultShellConfig())
	res := run(t, reg, "execute_shell", `{"command":"set -o pipefail; a=(x y z); [[ ${#a[@]} -eq 3 ]] && echo \"last=${a[2]}\"; source /dev/null && echo sourced; false | true; echo \"pipe=$?\""}`)
	if res.IsError || res.Output != "last=z\nsourced\npipe=1" {
		t.Fatalf("bash syntax: %+v", res)
	}
	// A configured POSIX shell is honoured.
	_, reg = shellRegistry(t, ShellConfig{Shell: "/bin/sh"})
	if res = run(t, reg, "execute_shell", `{"command":"echo plain"}`); res.Output != "plain" {
		t.Fatalf("sh: %+v", res)
	}
}

func TestShellTimeoutPerCall(t *testing.T) {
	_, reg := shellRegistry(t, ShellConfig{Timeout: 20 * time.Second, MaxTimeout: 700*time.Millisecond + 20*time.Second})
	sh := regGet(reg, "execute_shell")

	// The call's own timeout applies instead of the default.
	start := time.Now()
	res := run(t, reg, "execute_shell", `{"command":"sleep 15","timeout":300}`)
	if !res.IsError || res.Data["timed_out"] != true || res.Data["timeout_ms"] != int64(300) || !strings.Contains(res.Output, "[command timed out]") {
		t.Fatalf("per-call timeout: %+v", res)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the command ran for %s", d)
	}
	// Without one the default applies.
	res = run(t, reg, "execute_shell", `{"command":"true"}`)
	if res.Data["timeout_ms"] != int64(20000) || res.Data["timeout_clamped"] != nil {
		t.Fatalf("default timeout: %+v", res.Data)
	}
	// A request above the maximum is clamped, and the model is told.
	res = run(t, reg, "execute_shell", `{"command":"echo ok","timeout":3600000}`)
	if res.IsError || res.Data["timeout_ms"] != int64(20700) || res.Data["timeout_clamped"] != true ||
		!strings.Contains(res.Output, "reduced to the maximum of 20.7s") || !strings.HasPrefix(res.Output, "ok\n") {
		t.Fatalf("clamped timeout: %+v", res)
	}
	if _, err := sh.Execute(context.Background(), json.RawMessage(`{"command":"true","timeout":-5}`)); err == nil {
		t.Fatal("a negative timeout must be rejected")
	}
	// The executor waits for the call's timeout, not its own.
	ct := sh.(tools.CallTimeouter)
	if d := ct.CallTimeout(json.RawMessage(`{"command":"x","timeout":5000}`)); d != 5*time.Second+timeoutGrace {
		t.Fatalf("CallTimeout = %s", d)
	}
	if d := ct.CallTimeout(json.RawMessage(`{"command":"x","timeout":9999999}`)); d != 20700*time.Millisecond+timeoutGrace {
		t.Fatalf("clamped CallTimeout = %s", d)
	}
	if d := ct.CallTimeout(json.RawMessage(`{"command":"x"}`)); d != 20*time.Second+timeoutGrace {
		t.Fatalf("default CallTimeout = %s", d)
	}
	// The schema tells the model about the parameter and its bounds.
	def := sh.Definition()
	if !strings.Contains(string(def.InputSchema), `"timeout":{"type":"integer","minimum":1,"maximum":20700`) ||
		!strings.Contains(string(def.InputSchema), `"description":{"type":"string"`) {
		t.Fatalf("schema = %s", def.InputSchema)
	}
}

// The executor's own timeout (shorter than the call's) must not cut a
// call that asked for more time.
func TestExecutorHonoursTheCallTimeout(t *testing.T) {
	_, reg := shellRegistry(t, ShellConfig{Timeout: time.Second, MaxTimeout: time.Minute})
	exec := tools.NewExecutor(reg, nil, 300*time.Millisecond, nil, nil)
	res, err := exec.ExecuteCall(context.Background(), tools.Call{
		SessionID: "ses_1", TurnID: "trn_1", CallID: "c1", Name: "execute_shell",
		Input: json.RawMessage(`{"command":"sleep 1.2; echo done","timeout":30000}`),
	})
	if err != nil || res.IsError || res.Output != "done" {
		t.Fatalf("long call: %+v %v", res, err)
	}
}

func TestShellDescriptionAndMetadataInEvents(t *testing.T) {
	ws, reg := shellRegistry(t, DefaultShellConfig())
	rec := &recordedEmit{}
	exec := tools.NewExecutor(reg, nil, 10*time.Second, nil, nil)
	exec.Emit = rec.emit
	res, err := exec.ExecuteCall(context.Background(), tools.Call{
		SessionID: "ses_1", TurnID: "trn_1", CallID: "call_d", Name: "execute_shell",
		Input: json.RawMessage(`{"command":"echo hi","description":"  Print a greeting  ","timeout":5000}`),
	})
	if err != nil || res.IsError || res.Output != "hi" {
		t.Fatalf("run: %+v %v", res, err)
	}
	if res.Data["description"] != "Print a greeting" || res.Data["cwd"] != ws.Root() {
		t.Fatalf("result data: %+v", res.Data)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var started, done, chunk bool
	for _, ev := range rec.events {
		if ev["description"] != "Print a greeting" || ev["cwd"] != ws.Root() || ev["timeout_ms"] != int64(5000) || ev["call_id"] != "call_d" {
			t.Fatalf("event without metadata: %+v", ev)
		}
		switch {
		case ev["started"] == true:
			started = ev["command"] == "echo hi" && ev["chunk"] == ""
		case ev["done"] == true:
			done = ev["exit_code"] == 0 && ev["chunk"] == ""
		case ev["chunk"] == "hi\n":
			chunk = true
		}
	}
	if !started || !done || !chunk {
		t.Fatalf("events started=%v done=%v chunk=%v: %+v", started, done, chunk, rec.events)
	}
}

// Past the limit the model gets Claude Code's <persisted-output> block:
// the path of a file that holds all of it, 500 characters of its start
// and 1500 of its end (TOOL-30).
func TestShellLargeOutputGoesToAFile(t *testing.T) {
	out := t.TempDir()
	_, reg := shellRegistry(t, ShellConfig{OutputLimit: 3000, Env: fixedShellEnv{outputDir: out}})
	exec := tools.NewExecutor(reg, nil, 30*time.Second, nil, nil)
	call := func(id, cmd string) tools.Result {
		t.Helper()
		in, _ := json.Marshal(map[string]any{"command": cmd})
		res, err := exec.ExecuteCall(context.Background(), tools.Call{SessionID: "ses_1", TurnID: "trn_1", CallID: id, Name: "execute_shell", Input: in})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := call("call_big", "seq 1 20000; echo warn >&2; echo END-OF-OUTPUT")
	path, _ := res.Data["output_file"].(string)
	if res.IsError || res.Data["truncated"] != true || path != filepath.Join(out, "call_big.log") {
		t.Fatalf("large output: %+v", res.Data)
	}
	if len(res.Output) > 2000+400 {
		t.Fatalf("the model would see %d bytes", len(res.Output))
	}
	// stdout and stderr are read from separate pipes, so "warn" may land
	// before or after the last stdout line: only the tail is checked.
	body := strings.TrimSuffix(res.Output, "\n</persisted-output>")
	tail := strings.TrimSuffix(strings.TrimSuffix(body, "warn"), "\n")
	head := "<persisted-output>\nOutput too large (" + formatFileSize(res.Data["output_bytes"].(int64)) + "). Full output saved to: " + path + "\nPreview (start and end):\n1\n2\n3\n"
	if !strings.HasPrefix(res.Output, head) || !strings.HasSuffix(tail, "END-OF-OUTPUT") ||
		!strings.Contains(res.Output, " omitted \u2026]\n") {
		t.Fatalf("excerpt:\n%.300s\n...\n%s", res.Output, res.Output[len(res.Output)-300:])
	}
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Data["output_bytes"] != int64(len(full)) || !strings.Contains(string(full), "\n12345\n") ||
		!strings.Contains(string(full), "warn\n") || !strings.Contains(string(full), "END-OF-OUTPUT\n") {
		t.Fatalf("file holds %d bytes, data %+v", len(full), res.Data)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("output file mode %v", fi.Mode())
	}
	// Short output stays inline and leaves no file.
	res = call("call_small", "seq 1 10")
	if res.Data["truncated"] != nil || res.Data["output_file"] != nil || res.Output != "1\n2\n3\n4\n5\n6\n7\n8\n9\n10" {
		t.Fatalf("small output: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(out, "call_small.log")); !os.IsNotExist(err) {
		t.Fatal("a short output must not leave a file")
	}
	// One long line without newlines is cut on a rune boundary.
	res = call("call_line", "head -c 9000 /dev/zero | tr '\\0' 'é'; printf 'é%.0s' $(seq 1 3000)")
	if res.Data["truncated"] != true || strings.ContainsRune(res.Output, '�') {
		t.Fatalf("long line: %+v", res.Data)
	}
}

// fixedShellEnv is a ShellEnv that runs commands in the detected shell
// and records what the tool asked for.
type fixedShellEnv struct {
	outputDir string
	got       *ShellPrepare
	reset     bool
}

func (f fixedShellEnv) PrepareShell(_ context.Context, req ShellPrepare) (*ShellRun, error) {
	if f.got != nil {
		*f.got = req
	}
	dir, _ := os.Getwd()
	argv := shellenv.Detect("", os.Getenv("SHELL")).Argv(shellenv.WrapOptions{Command: req.Command, Export: req.Env})
	run := &ShellRun{Argv: argv, Dir: dir, Root: dir, Env: req.Env, OutputDir: f.outputDir}
	if f.reset {
		run.Finish = func(context.Context) ShellCwd { return ShellCwd{Dir: "/elsewhere", Reset: true} }
	}
	return run, nil
}

// ExtraEnv (the settings env map) reaches the command with the highest
// precedence, and the ShellEnv learns the call and the workspace roots.
func TestShellExtraEnvAndPrepareRequest(t *testing.T) {
	needBash(t)
	_, reg := shellRegistry(t, ShellConfig{ExtraEnv: []string{"SXH_SETTING=from settings"}})
	if res := run(t, reg, "execute_shell", `{"command":"echo \"$SXH_SETTING\""}`); res.Output != "from settings" {
		t.Fatalf("ExtraEnv without a ShellEnv: %+v", res)
	}
	var got ShellPrepare
	ws, reg := shellRegistry(t, ShellConfig{ExtraEnv: []string{"SXH_SETTING=v2"}, Env: fixedShellEnv{got: &got, reset: true}})
	extra := t.TempDir()
	ws.SetExtraRoots([]string{extra})
	exec := tools.NewExecutor(reg, nil, 30*time.Second, nil, nil)
	res, err := exec.ExecuteCall(context.Background(), tools.Call{
		SessionID: "ses_1", TurnID: "trn_1", CallID: "c1", Name: "execute_shell",
		Input: json.RawMessage(`{"command":"echo \"$SXH_SETTING\""}`),
	})
	if err != nil || res.Output != "v2\n[cwd reset to /elsewhere: the command ended outside the session's workspace roots]" {
		t.Fatalf("with a ShellEnv: %+v %v", res, err)
	}
	if res.Data["cwd"] != "/elsewhere" || res.Data["cwd_reset"] != true {
		t.Fatalf("cwd data: %+v", res.Data)
	}
	if got.SessionID != "ses_1" || got.CallID != "c1" || !got.Track || len(got.Env) != 1 || len(got.Roots) != 1 {
		t.Fatalf("prepare request: %+v", got)
	}
}
