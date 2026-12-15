package repl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/codemode"
)

// fakeHost records the inner calls and answers them.
type fakeHost struct {
	mu     sync.Mutex
	calls  []string
	inputs []json.RawMessage
	dir    string
	answer func(name string, input json.RawMessage) CallResult
}

func (f *fakeHost) Call(ctx context.Context, name string, input json.RawMessage) CallResult {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.inputs = append(f.inputs, input)
	f.mu.Unlock()
	if f.answer != nil {
		return f.answer(name, input)
	}
	switch name {
	case "Bash":
		var in struct{ Command string }
		_ = json.Unmarshal(input, &in)
		if strings.Contains(in.Command, "false") {
			return CallResult{Output: "Exit code 1", IsError: true, Data: map[string]any{"exit_code": 1, "stdout": ""}}
		}
		return CallResult{Output: "out:" + in.Command, Data: map[string]any{"exit_code": 0, "stdout": "out:" + in.Command}}
	case "Edit":
		var in struct {
			FilePath  string `json:"file_path"`
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		}
		_ = json.Unmarshal(input, &in)
		b, _ := os.ReadFile(in.FilePath)
		_ = os.WriteFile(in.FilePath, []byte(strings.Replace(string(b), in.OldString, in.NewString, 1)), 0o644)
		return CallResult{Output: "The file " + in.FilePath + " has been updated."}
	case "Write":
		var in struct {
			FilePath string `json:"file_path"`
			Content  string `json:"content"`
		}
		_ = json.Unmarshal(input, &in)
		_ = os.WriteFile(in.FilePath, []byte(in.Content), 0o644)
		return CallResult{Output: "written"}
	case "Glob":
		return CallResult{Output: "a.go\nb.go", Data: map[string]any{"count": 2}}
	}
	return CallResult{Output: "ok"}
}

func (f *fakeHost) ReadFile(ctx context.Context, path string) (string, bool, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", true, nil
	}
	return string(b), false, err
}

func (f *fakeHost) Tools() []ToolInfo {
	return []ToolInfo{
		{Name: "Bash", Description: "Run a shell command", InputSchema: json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"timeout":{"type":"number"}},"required":["command"]}`)},
		{Name: "Glob", Description: "Find files by pattern", InputSchema: json.RawMessage(`{"type":"object","properties":{"pattern":{"type":"string"}},"required":["pattern"]}`)},
		{Name: "Edit", Description: "Edit a file"},
		{Name: "Write", Description: "Write a file"},
		{Name: "mcp__srv__echo", Description: "Echo a message", InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`)},
	}
}

func newRealm(t *testing.T) *Realm {
	t.Helper()
	r, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func run(t *testing.T, r *Realm, h Host, code string) codemode.Output {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return r.Run(ctx, Options{Code: code, Host: h})
}

func TestCodeModeVMPersistsAndReturnsLastExpression(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	out := run(t, r, h, "const a = 1\nlet {b, c: [d]} = {b: 2, c: [3]}\nfunction f(x) { return x * 10 }\nclass K { v() { return 7 } }\na + b + d")
	if out.Error != "" || out.Result != "6" {
		t.Fatalf("first run: %+v", out)
	}
	out = run(t, r, h, "f(a) + new K().v()")
	if out.Error != "" || out.Result != "17" {
		t.Fatalf("second run: %+v", out)
	}
	out = run(t, r, h, "let a2; a2 === undefined")
	if out.Result != "true" {
		t.Fatalf("let without value: %+v", out)
	}
}

func TestCodeModeVMTopLevelAwaitAndReturn(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	out := run(t, r, h, "const x = await Promise.resolve(5)\nif (x > 1) return {x, y: Promise.resolve(2)}\n0")
	if out.Error != "" || !strings.Contains(out.Result, `"x": 5`) || !strings.Contains(out.Result, `"y": 2`) {
		t.Fatalf("got %+v", out)
	}
}

func TestCodeModeVMSealed(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	for code, want := range map[string]string{
		"import fs from 'fs'":          "import and require",
		"const fs = require('fs')":     "import and require",
		"with (Math) { max(1) }":       "with block",
		"const __replStep = 1":         "reserved",
		"const $ = 1":                  "would overwrite `$`",
		"const Bash = 2":               "would overwrite `Bash`",
		"let x = (":                    "failed to parse",
		`const s = """hi"""`:           "triple-quoted",
		"eval('1+1')":                  "Code generation",
		"new Function('return 1')()":   "Code generation",
		"Object.isFrozen(Error)":       "",
		"const log = (x) => x; log(3)": "",
	} {
		out := run(t, r, h, code)
		if want == "" {
			if out.Error != "" {
				t.Errorf("%q: %s", code, out.Error)
			}
			continue
		}
		if !strings.Contains(out.Error, want) {
			t.Errorf("%q: error %q, want %q", code, out.Error, want)
		}
	}
	if len(h.calls) != 0 {
		t.Fatalf("calls made: %v", h.calls)
	}
}

func TestCodeModeVMToolGlobalsAndShell(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	out := run(t, r, h, "const {filenames} = await Glob({pattern: '*.go'})\nconst o = await $`echo ${\"it's\"} ${['a b', 'c']}`\nlog(o.stdout)\nconst n = await tools.Bash({command: 'x'})\n;({filenames, ec: o.exitCode, n: n.stdout, list: tools.list().length})")
	if out.Error != "" {
		t.Fatalf("error: %s", out.Error)
	}
	if !strings.Contains(out.Result, `"a.go"`) || !strings.Contains(out.Result, `"ec": 0`) || !strings.Contains(out.Result, `"list": 5`) {
		t.Fatalf("result: %s", out.Result)
	}
	if h.calls[1] != "Bash" || !strings.Contains(string(h.inputs[1]), `echo 'it'\\''s' 'a b' 'c'`) {
		t.Fatalf("shell call: %v %s", h.calls, h.inputs[1])
	}
	if out.Stdout != `out:echo 'it'\''s' 'a b' 'c'` {
		t.Fatalf("log: %q", out.Stdout)
	}
	if strings.Join(out.ToolsUsed, ",") != "Glob,Bash" {
		t.Fatalf("tools used: %v", out.ToolsUsed)
	}
	// A non-zero exit throws a ShellError; nothrow hands it back.
	out = run(t, r, h, "await $`false`")
	if !strings.Contains(out.Error, "ShellError: Command failed with exit code 1") {
		t.Fatalf("throws: %+v", out)
	}
	out = run(t, r, h, "(await $`false`.nothrow()).exitCode")
	if out.Result != "1" {
		t.Fatalf("nothrow: %+v", out)
	}
	out = run(t, r, h, "await $`ls`.cwd('/tmp').env({A: 'x y'}).text()")
	if !strings.Contains(out.Result, "cd '/tmp' && export A='x y'; ls") {
		t.Fatalf("cwd/env: %+v", out)
	}
}

func TestCodeModeVMMcpThrowsBuiltinResolvesError(t *testing.T) {
	r := newRealm(t)
	h := &fakeHost{answer: func(name string, _ json.RawMessage) CallResult {
		return CallResult{Output: `{"code":"bad"}`, IsError: true}
	}}
	out := run(t, r, h, "const b = await Bash({command: 'x'})\nlet caught\ntry { await mcp__srv__echo({text: 'x'}) } catch (e) { caught = e.name + ':' + e.detail.code }\n;({b: b.error, caught})")
	if out.Error != "" || !strings.Contains(out.Result, `"caught": "McpToolError:bad"`) || !strings.Contains(out.Result, `"b": "{\"code\":\"bad\"}"`) {
		t.Fatalf("got %+v", out)
	}
}

func TestCodeModeVMEditWriteFile(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(p, []byte("one two two"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := run(t, r, h, "const p = "+jsQuote(p)+"\nawait edit(p, 'one', 'ONE')\nconst e = await edit(p, 'two', 'x', {soft: true})\nlet thrown = ''\ntry { await edit(p, 'zzz', 'y') } catch (err) { thrown = err.message }\nawait write(p + '.new', 'hello')\n;({e, thrown, t: await file(p).text(), n: await file(p + '.new').text(), ex: await file(p + '.no').exists()})")
	if out.Error != "" {
		t.Fatalf("error: %s", out.Error)
	}
	for _, want := range []string{`"t": "ONE two two"`, `found 2 matches`, `text not found`, `"n": "hello"`, `"ex": false`} {
		if !strings.Contains(out.Result, want) {
			t.Errorf("result lacks %q: %s", want, out.Result)
		}
	}
	// Batch: every anchor is checked before anything is written.
	out = run(t, r, h, "await edit("+jsQuote(p)+", [['ONE', '1'], ['nope', '2']])")
	if !strings.Contains(out.Error, "edit 2 of 2: text not found") {
		t.Fatalf("batch: %+v", out)
	}
	if b, _ := os.ReadFile(p); string(b) != "ONE two two" {
		t.Fatalf("batch wrote: %q", b)
	}
}

func jsQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestCodeModeVMOwnTimeStopsAndTimersCleared(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	ctx := context.Background()
	out := r.Run(ctx, Options{Code: "while (true) {}", Host: h, TimeoutMs: 200})
	if !strings.Contains(out.Error, "synchronous run took") {
		t.Fatalf("own time: %+v", out)
	}
	out = run(t, r, h, "setTimeout(() => {}, 100000); setInterval(() => {}, 100000); 1")
	if !strings.Contains(out.Stderr, "2 sleep() or timer(s)") {
		t.Fatalf("timers: %+v", out)
	}
	out = run(t, r, h, "await sleep(20); console.log('x'); console.tail(1)")
	if out.Result != "x" || !strings.Contains(out.Stderr, "console ring") {
		t.Fatalf("sleep/console: %+v", out)
	}
	// The realm still works.
	if out := run(t, r, h, "1+1"); out.Result != "2" {
		t.Fatalf("after: %+v", out)
	}
}

func TestCodeModeVMStopAndRefusedCalls(t *testing.T) {
	r := newRealm(t)
	h := &fakeHost{answer: func(name string, input json.RawMessage) CallResult {
		if strings.Contains(string(input), "deny") {
			return CallResult{Output: "Permission to use Bash has been denied.", IsError: true, Refused: true}
		}
		if strings.Contains(string(input), "stop") {
			return CallResult{Output: "The user doesn't want to proceed", IsError: true, Refused: true, Stop: true}
		}
		return CallResult{Output: "ok", Data: map[string]any{"exit_code": 0}}
	}}
	out := run(t, r, h, "const a = await Bash({command: 'deny'})\nconst b = await Bash({command: 'fine'})\na.error")
	if out.Error != "" || !strings.Contains(out.RefusedCalls, codemode.RefusedWhileRan) || !strings.Contains(out.RefusedCalls, "has been denied") {
		t.Fatalf("refused: %+v", out)
	}
	out = run(t, r, h, "await Bash({command: 'fine'})\nawait Bash({command: 'stop'})\nlog('not reached')")
	if out.Cancelled != "person" || out.Stdout != "" || !strings.Contains(strings.Join(out.Notes, "\n"), codemode.StoppedPartway) {
		t.Fatalf("stop: %+v", out)
	}
	// Esc: the run's context ends.
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	out = r.Run(ctx, Options{Code: "await sleep(60000)", Host: h})
	if out.Cancelled != "person" {
		t.Fatalf("esc: %+v", out)
	}
}

func TestCodeModeVMAsyncLane(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	settled := make(chan codemode.Output, 1)
	out := r.Run(context.Background(), Options{Code: "await sleep(300); log('late'); 7", Host: h, Async: true,
		DispatchWait: 50 * time.Millisecond, OnSettle: func(o codemode.Output) { settled <- o }})
	if !out.Receipt || out.Eval == 0 {
		t.Fatalf("receipt: %+v", out)
	}
	if text, _ := out.Text(); text != "(dispatched #"+itoa(out.Eval)+")" {
		t.Fatalf("receipt text %q", text)
	}
	if ids := r.Wait(context.Background(), 5*time.Second); len(ids) != 0 {
		t.Fatalf("still running: %v", ids)
	}
	o := <-settled
	if o.Result != "7" || o.Stdout != "late" || !strings.HasPrefix(o.EventText(), `<event kind="repl-eval" eval="`) {
		t.Fatalf("settle: %+v %s", o, o.EventText())
	}
	// A fast script comes back as the call's own output.
	out = r.Run(context.Background(), Options{Code: "3", Host: h, Async: true, DispatchWait: time.Second})
	if out.Receipt || out.Result != "3" || out.Eval == 0 {
		t.Fatalf("fast: %+v", out)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestCodeModeVMSearchAndDescribe(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	out := run(t, r, h, "const s = await searchTools('shell command')\nconst d = await describeTool('Glob')\nconst e = await describeTool('Nope')\n;({s: s[0], d: d.name, e: e.error, empty: (await searchTools('')).error})")
	if out.Error != "" || !strings.Contains(out.Result, `"name": "Bash"`) || !strings.Contains(out.Result, `"input": "{command: string, timeout?: number}"`) ||
		!strings.Contains(out.Result, "describeTool: no such tool") || !strings.Contains(out.Result, "searchTools: pass the words") {
		t.Fatalf("got %+v", out)
	}
}

func TestCodeModeVMArgumentChecks(t *testing.T) {
	r, h := newRealm(t), &fakeHost{}
	out := run(t, r, h, "const o = {}; o.o = o\nconst a = await Bash(o)\nconst b = await Bash({command: Array(5000).fill('x')})\n;({a: a.error, b: b.error})")
	if out.Error != "" || !strings.Contains(out.Result, "REPL: the call was not made") || !strings.Contains(out.Result, "5000 items") {
		t.Fatalf("got %+v", out)
	}
	if len(h.calls) != 0 {
		t.Fatalf("calls made: %v", h.calls)
	}
}

func TestCodeModeEngineSelfCheck(t *testing.T) {
	if err := SelfCheck(); err != nil {
		t.Fatal(err)
	}
}

func TestCodeModeOutputText(t *testing.T) {
	o := codemode.Output{Stdout: "a<b\nc", Result: "{\"x\": 1}", ToolsUsed: []string{"Bash"}, RefusedCalls: "Tool calls that were refused while this script ran:\n- Bash: no"}
	text, _ := o.Text()
	want := "<repl-output>\n<tools>Bash</tools>\n<log>a&lt;b</log>\n<log>c</log>\n<result>{\"x\": 1}</result>\n</repl-output>\nTool calls that were refused while this script ran:\n- Bash: no"
	if text != want {
		t.Fatalf("got\n%s\nwant\n%s", text, want)
	}
	long := strings.Repeat("x", codemode.PartLimit+500)
	if s, cut := codemode.Cut(long, codemode.PartLimit); !cut || !strings.Contains(s, "chars elided") {
		t.Fatal("cut")
	}
}
