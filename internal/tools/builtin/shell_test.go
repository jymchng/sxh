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
	res := run(t, reg, "Bash", `{"command":"set -o pipefail; a=(x y z); [[ ${#a[@]} -eq 3 ]] && echo \"last=${a[2]}\"; source /dev/null && echo sourced; false | true; echo \"pipe=$?\""}`)
	if res.IsError || res.Output != "last=z\nsourced\npipe=1" {
		t.Fatalf("bash syntax: %+v", res)
	}
	// A configured POSIX shell is honoured.
	_, reg = shellRegistry(t, ShellConfig{Shell: "/bin/sh"})
	if res = run(t, reg, "Bash", `{"command":"echo plain"}`); res.Output != "plain" {
		t.Fatalf("sh: %+v", res)
	}
}

func TestShellTimeoutPerCall(t *testing.T) {
	_, reg := shellRegistry(t, ShellConfig{Timeout: 20 * time.Second, MaxTimeout: 700*time.Millisecond + 20*time.Second})
	sh := regGet(reg, "Bash")

	// The call's own timeout applies instead of the default.
	start := time.Now()
	res := run(t, reg, "Bash", `{"command":"sleep 15","timeout":300}`)
	if !res.IsError || res.Data["timed_out"] != true || res.Data["timeout_ms"] != int64(300) || res.Output != "Exit code 143\nCommand timed out after 300ms" {
		t.Fatalf("per-call timeout: %+v", res)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the command ran for %s", d)
	}
	// Without one the default applies.
	res = run(t, reg, "Bash", `{"command":"true"}`)
	if res.Data["timeout_ms"] != int64(20000) || res.Data["timeout_clamped"] != nil {
		t.Fatalf("default timeout: %+v", res.Data)
	}
	// A request above the maximum is clamped, silently for the model as
	// in Claude Code 2.1.337; clients read timeout_clamped (TOOL-87).
	res = run(t, reg, "Bash", `{"command":"echo ok","timeout":3600000}`)
	if res.IsError || res.Data["timeout_ms"] != int64(20700) || res.Data["timeout_clamped"] != true || res.Output != "ok" {
		t.Fatalf("clamped timeout: %+v", res)
	}
	// Claude Code 2.1.358 (live, OWN-122): a negative timeout is the
	// default one.
	if res, err := sh.Execute(context.Background(), json.RawMessage(`{"command":"true","timeout":-5}`)); err != nil || res.IsError {
		t.Fatalf("a negative timeout: %+v, %v", res, err)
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
	if !strings.Contains(string(def.InputSchema), `"timeout":{"description":"Optional timeout in milliseconds (max 20700 for a foreground command)","type":"number"}`) ||
		!strings.Contains(string(def.InputSchema), `"description":{"description":"Clear, concise description`) {
		t.Fatalf("schema = %s", def.InputSchema)
	}
}

// The executor's own timeout (shorter than the call's) must not cut a
// call that asked for more time.
func TestExecutorHonoursTheCallTimeout(t *testing.T) {
	_, reg := shellRegistry(t, ShellConfig{Timeout: time.Second, MaxTimeout: time.Minute})
	exec := tools.NewExecutor(reg, nil, 300*time.Millisecond, nil, nil)
	res, err := exec.ExecuteCall(context.Background(), tools.Call{
		SessionID: "ses_1", TurnID: "trn_1", CallID: "c1", Name: "Bash",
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
		SessionID: "ses_1", TurnID: "trn_1", CallID: "call_d", Name: "Bash",
		Input: json.RawMessage(`{"command":"echo hi","description":"  Print a greeting  ","timeout":5000}`),
	})
	if err != nil || res.IsError || res.Output != "hi" {
		t.Fatalf("run: %+v %v", res, err)
	}
	if res.Data["description"] != "  Print a greeting  " || res.Data["cwd"] != ws.Root() {
		t.Fatalf("result data: %+v", res.Data)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var started, done, chunk bool
	for _, ev := range rec.events {
		if ev["description"] != "  Print a greeting  " || ev["cwd"] != ws.Root() || ev["timeout_ms"] != int64(5000) || ev["call_id"] != "call_d" {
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
		res, err := exec.ExecuteCall(context.Background(), tools.Call{SessionID: "ses_1", TurnID: "trn_1", CallID: id, Name: "Bash", Input: in})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := call("call_big", "seq 1 20000; echo warn >&2; echo END-OF-OUTPUT")
	path, _ := res.Data["output_file"].(string)
	if res.IsError || res.Data["truncated"] != true || path != filepath.Join(out, "call_big.txt") {
		t.Fatalf("large output: %+v", res.Data)
	}
	if len(res.Output) > 2000+400 {
		t.Fatalf("the model would see %d bytes", len(res.Output))
	}
	// Claude Code 2.1.339 shows the start only, then "...".
	head := "<persisted-output>\nOutput too large (" + formatFileSize(res.Data["output_bytes"].(int64)) + "). Full output saved to: " + path + "\n\nPreview (first 2KB):\n1\n2\n3\n"
	if !strings.HasPrefix(res.Output, head) || !strings.HasSuffix(res.Output, "\n527\n...\n</persisted-output>") {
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
	if _, err := os.Stat(filepath.Join(out, "call_small.txt")); !os.IsNotExist(err) {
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
	if res := run(t, reg, "Bash", `{"command":"echo \"$SXH_SETTING\""}`); res.Output != "from settings" {
		t.Fatalf("ExtraEnv without a ShellEnv: %+v", res)
	}
	var got ShellPrepare
	ws, reg := shellRegistry(t, ShellConfig{ExtraEnv: []string{"SXH_SETTING=v2"}, Env: fixedShellEnv{got: &got, reset: true}})
	extra := t.TempDir()
	ws.SetExtraRoots([]string{extra})
	exec := tools.NewExecutor(reg, nil, 30*time.Second, nil, nil)
	res, err := exec.ExecuteCall(context.Background(), tools.Call{
		SessionID: "ses_1", TurnID: "trn_1", CallID: "c1", Name: "Bash",
		Input: json.RawMessage(`{"command":"echo \"$SXH_SETTING\""}`),
	})
	if err != nil || res.Output != "v2\nShell cwd was reset to /elsewhere" {
		t.Fatalf("with a ShellEnv: %+v %v", res, err)
	}
	if res.Data["cwd"] != "/elsewhere" || res.Data["cwd_reset"] != true {
		t.Fatalf("cwd data: %+v", res.Data)
	}
	if got.SessionID != "ses_1" || got.CallID != "c1" || !got.Track || len(got.Env) != 1 || len(got.Roots) != 1 {
		t.Fatalf("prepare request: %+v", got)
	}
}

// TOOL-86: a failed command's result starts with "Exit code N", then its
// output, as Claude Code 2.1.337's Bash result does; a command that
// failed without output is "Exit code N" alone and never empty (the
// Anthropic API rejects an empty error result). The texts in the
// comments are Claude Code's, captured for the same commands.
func TestShellFailedResultStartsWithExitCode(t *testing.T) {
	needBash(t)
	ws, reg := shellRegistry(t, DefaultShellConfig())
	if err := ws.WriteFile("fa", []byte("a\n")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		command string
		want    string
		code    int
	}{
		// The command kills its own shell: Claude Code 2.1.354 (live,
		// zsig); 143 after SIGTERM in the owner's older capture.
		{`kill -TERM $$`, "Exit code 144", 144},
		{`kill -9 $$`, "Exit code 1", 1},
		{`kill -INT $$`, "Exit code 1", 1},
		{`exit 143`, "Exit code 143", 143},
		{`exit 3`, "Exit code 3", 3},                                    // "Exit code 3"
		{`false`, "Exit code 1", 1},                                     // "Exit code 1"
		{`printf '  \n\n'; exit 5`, "Exit code 5", 5},                   // "Exit code 5"
		{`echo only-stderr >&2; exit 7`, "Exit code 7\nonly-stderr", 7}, // the same
		{`echo out-text; exit 4`, "Exit code 4\nout-text", 4},
		{`grep zzzqqq fa; echo tail-text; false`, "Exit code 1\ntail-text", 1}, // the same
		// Exit code 2 of grep is a failure (1 is "no match").
		{`grep zzzqqq /nonexistent-file-of-sxh 2>/dev/null`, "Exit code 2", 2},
	} {
		res := run(t, reg, "Bash", `{"command":`+jsonString(tc.command)+`}`)
		if !res.IsError || res.Output != tc.want || res.Data["exit_code"] != tc.code {
			t.Errorf("%s: output %q, is_error %v, exit_code %v; want %q, %d", tc.command, res.Output, res.IsError, res.Data["exit_code"], tc.want, tc.code)
		}
		if res.Data["return_code_interpretation"] != nil {
			t.Errorf("%s: a failure has no interpretation: %v", tc.command, res.Data)
		}
	}
	// Both streams follow the exit code line, in the order they were
	// written (TOOL-87): Claude Code's "Exit code 4\nout-text\nerr-text".
	res := run(t, reg, "Bash", `{"command":"echo out-text; echo err-text >&2; exit 4"}`)
	if !res.IsError || res.Output != "Exit code 4\nout-text\nerr-text" {
		t.Errorf("both streams: %+v", res)
	}
	res = run(t, reg, "Bash", `{"command":"echo e1 >&2; echo o1; echo e2 >&2; exit 4"}`)
	if !res.IsError || res.Output != "Exit code 4\ne1\no1\ne2" {
		t.Errorf("interleaved streams: %+v", res)
	}
	// A command stopped at its timeout, without and with output, as
	// Claude Code stops it (SIGTERM, exit code 143): its "Exit code
	// 143\nCommand timed out after 700ms" and "Exit code 143\nCommand
	// timed out after 1s\nbegun\nerr-begun".
	res = run(t, reg, "Bash", `{"command":"sleep 15","timeout":300}`)
	if !res.IsError || res.Output != "Exit code 143\nCommand timed out after 300ms" || res.Data["exit_code"] != 143 || res.Data["timed_out"] != true {
		t.Errorf("timeout: %q %v", res.Output, res.Data)
	}
	res = run(t, reg, "Bash", `{"command":"echo begun; echo err-begun >&2; sleep 15","timeout":1500}`)
	if !res.IsError || res.Output != "Exit code 143\nCommand timed out after 1s\nbegun\nerr-begun" || res.Data["timed_out"] != true {
		t.Errorf("timeout with output: %q %v", res.Output, res.Data)
	}
	// The timeout sends SIGTERM first: a trap runs; the exit code is 143
	// whatever the command makes of it, and what it writes once stopped
	// is not in the result. Claude Code, for this command with a
	// timeout of 1000: "Exit code 143\nCommand timed out after 1s\nbegun".
	// A stop before the trap is set (a slow start on a loaded machine)
	// ends the command without "begun" (the output stops at the stop):
	// that attempt is retried.
	for attempt := 0; attempt < 5; attempt++ {
		res = run(t, reg, "Bash", `{"command":"trap 'echo got-term; echo x > term.mark; exit 0' TERM; echo begun; sleep 15 & wait","timeout":300}`)
		if res.Output != "Exit code 143\nCommand timed out after 300ms" {
			break
		}
	}
	if !res.IsError || res.Output != "Exit code 143\nCommand timed out after 300ms\nbegun" || res.Data["exit_code"] != 143 {
		t.Errorf("SIGTERM trap at the timeout: %q %v", res.Output, res.Data)
	}
	marked := func() bool { _, err := os.Stat(filepath.Join(ws.Root(), "term.mark")); return err == nil }
	deadline := time.Now().Add(5 * time.Second)
	for !marked() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !marked() {
		t.Errorf("the SIGTERM trap did not run")
	}
	// Success is unchanged.
	if res = run(t, reg, "Bash", `{"command":"true"}`); res.IsError || res.Output != "" || res.Data["exit_code"] != 0 {
		t.Errorf("true: %+v", res)
	}
}

// TOOL-86: exit code 1 of grep, rg, find, diff, test and [ (the last
// command of the line) is no failure, as in Claude Code 2.1.337: the
// result is not an error and carries what the code means for clients.
func TestShellExitCodeThatIsNoFailure(t *testing.T) {
	needBash(t)
	ws, reg := shellRegistry(t, DefaultShellConfig())
	for name, content := range map[string]string{"fa": "a\n", "fb": "b\n"} {
		if err := ws.WriteFile(name, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ command, want, note string }{
		{`grep zzzqqq fa`, "", "No matches found"},              // "(Bash completed with no output)"
		{`echo a | grep zzz`, "", "No matches found"},           // the same
		{`test -f /nonexistent-file`, "", "Condition is false"}, // the same
		{`[ 1 = 2 ]`, "", "Condition is false"},                 //
		{`diff fa fb`, "1c1\n< a\n---\n> b", "Files differ"},    // "1c1\n< a\n---\n> b"
		{`echo before; grep zzzqqq fa`, "before", "No matches found"},
	} {
		res := run(t, reg, "Bash", `{"command":`+jsonString(tc.command)+`}`)
		if res.IsError || res.Output != tc.want || res.Data["exit_code"] != 1 || res.Data["return_code_interpretation"] != tc.note {
			t.Errorf("%s: output %q, is_error %v, data %v; want %q, %q", tc.command, res.Output, res.IsError, res.Data, tc.want, tc.note)
		}
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestShellSandboxSchema: with the sandbox on the Bash tool is Claude
// Code 2.1.351's (live, docs/cc-parity/captures/cc-2.1.351/sandbox/
// bash-tool.json): nothing about the sandbox in the description (the
// "## Bash command sandbox" section of the system message says it),
// dangerouslyDisableSandbox always in the schema, allowed_domains only
// while the sandbox is on.
func TestShellSandboxSchema(t *testing.T) {
	off := (&executeShell{cfg: ShellConfig{Runner: stubRunner{}}}).Definition()
	for name, sb := range map[string]ShellSandbox{"escape": {Enabled: true, AllowEscape: true}, "strict": {Enabled: true}} {
		on := (&executeShell{cfg: ShellConfig{Runner: stubRunner{}, Sandbox: sb}}).Definition()
		if on.Description != off.Description {
			t.Fatalf("%s: the sandbox changes the description", name)
		}
		if strings.Contains(on.Description, "# Sandbox") {
			t.Fatalf("%s: the description has a sandbox section", name)
		}
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
				MaxItems    int    `json:"maxItems"`
				Items       struct {
					MaxLength int `json:"maxLength"`
				} `json:"items"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(on.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		if _, ok := schema.Properties["dangerouslyDisableSandbox"]; !ok {
			t.Fatalf("%s: dangerouslyDisableSandbox left the schema: %s", name, on.InputSchema)
		}
		ad, ok := schema.Properties["allowed_domains"]
		if !ok || ad.MaxItems != 100 || ad.Items.MaxLength != 260 || !strings.HasPrefix(ad.Description, "Hosts this sandboxed command needs to reach that the sandbox's network allowlist does not already cover") {
			t.Fatalf("%s: allowed_domains = %+v", name, ad)
		}
	}
	if strings.Contains(string(off.InputSchema), "allowed_domains") {
		t.Fatalf("allowed_domains without a sandbox: %s", off.InputSchema)
	}
	if !strings.Contains(string(off.InputSchema), "dangerouslyDisableSandbox") {
		t.Fatalf("dangerouslyDisableSandbox missing without a sandbox: %s", off.InputSchema)
	}
}

// D354-65: a NUL byte in a command's output reaches the model as a space
// (Claude Code 2.1.354, live, capture cc-2.1.354/nul-output); it ended
// the conversation at gateways that refuse one.
func TestShellNULBytesAreSpaces(t *testing.T) {
	_, reg := shellRegistry(t, DefaultShellConfig())
	for cmd, want := range map[string]string{
		`printf 'a\0b\0\0c\0'`:         "a b  c",
		`printf 'e\0rr' >&2; exit 3`:   "Exit code 3\ne rr",
		`printf '\0'`:                  "", // the request says "(Bash completed with no output)"
		`printf 'x\001y\0' ; printf z`: "x\x01y z",
	} {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		res := run(t, reg, "Bash", string(in))
		if got := strings.TrimSpace(res.Output); got != want {
			t.Errorf("%s: %q, want %q", cmd, res.Output, want)
		}
	}
}
