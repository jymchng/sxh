package main

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-038 (knowledge 09:137): `--bg --exec <command>` is split as Claude
// Code 2.1.346 splits it (live).
func TestSplitBgExec(t *testing.T) {
	for _, c := range []struct {
		args    string
		command string
		name    string
		ignored string
		err     string
	}{
		{args: "--bg --exec echo hi-there", command: "echo hi-there"},
		{args: "--bg --name job1 --exec=echo named", command: "echo", name: "job1"},
		{args: "--bg -n job2 --exec make -j4 test", command: "make -j4 test", name: "job2"},
		{args: "--bg --model x --exec echo y", command: "echo y", ignored: "--model"},
		{args: "--background --exec ls -- -la", command: "ls -- -la"},
		{args: "--bg --exec", err: "--exec requires a command."},
		{args: "--bg --exec=", err: "--exec requires a command."},
		{args: "--bg hello --exec echo x", err: `--exec can't follow "hello", so nothing was started. Remove it, also if an alias adds it: sxh --bg --exec <command>`},
		{args: "--model x --bg --exec echo x", err: `--exec can't follow "--model", so nothing was started. Remove it, also if an alias adds it: sxh --bg --exec <command>`},
		{args: "--bg -p --exec echo x", err: bgPrintConflict},
	} {
		rest, x, err := splitBgExec(strings.Fields(c.args))
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%s: error %v, want %q", c.args, err, c.err)
			}
			continue
		}
		if err != nil || x == nil {
			t.Errorf("%s: %v %v", c.args, x, err)
			continue
		}
		if x.command != c.command || x.name != c.name || strings.Join(x.ignored, " ") != c.ignored {
			t.Errorf("%s: %+v", c.args, x)
		}
		if _, err := parseFlags(rest, &bytes.Buffer{}); err != nil {
			t.Errorf("%s: the rest %v does not parse: %v", c.args, rest, err)
		}
	}
	// Without --bg, --exec stays an unknown option, as in Claude Code.
	for _, args := range [][]string{{"--exec", "echo"}, {"--hard-fail"}, {"-m", "x"}, {"--routine", "r"}, {"--nested-model-access"}, {"--nested-model-call-budget", "5"},
		{"--bg", "--hard-fail", "hello"}, {"--bg", "--routine", "r"}} {
		rest, x, err := splitBgExec(args)
		if x != nil || err != nil || !reflect.DeepEqual(rest, args) {
			t.Errorf("%v: changed to %v %v %v", args, rest, x, err)
		}
		o, err := parseFlags(args, &bytes.Buffer{})
		flag := args[len(args)-1]
		for _, a := range args {
			if a != "--bg" && strings.HasPrefix(a, "-") {
				flag = a
			}
		}
		if args[0] == "--bg" {
			// With --bg the session is created and fails before it
			// starts (OWN-050, TestBgStartFailure).
			if err != nil || o == nil || !strings.HasPrefix(o.bgStartErrText, "error: unknown option '"+flag+"'") {
				t.Errorf("%v: %+v %v", args, o, err)
			}
			continue
		}
		if err == nil || !strings.HasPrefix(err.Error(), "error: unknown option '"+flag+"'") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// OWN-038: the shell job is started in a session of its own and the
// lines carry the name or the command.
func TestBackgroundExec(t *testing.T) {
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-9c1d2e3f"}}
	f.CallFn = func(string, any, any) error { return nil } // session.update, session.shell
	caps := daemonlink.Capabilities{Features: map[string]bool{"shell_async": true, "shell_terminal": true}}
	o, err := parseFlags([]string{"--bg", "--model", "x", "--exec", "echo", "hi"}, &bytes.Buffer{})
	if err != nil || o.bgExec == nil || !o.background {
		t.Fatalf("parse: %+v %v", o, err)
	}
	var out, errw bytes.Buffer
	if code := background(context.Background(), f, caps, o, t.TempDir(), &out, &errw); code != exitOK {
		t.Fatalf("code %d: %s", code, errw.String())
	}
	if errw.String() != "warning: --exec ignores --model (only --name composes)\n" {
		t.Errorf("stderr %q", errw.String())
	}
	if first := strings.SplitN(out.String(), "\n", 2)[0]; !strings.HasPrefix(first, "backgrounded · ") || !strings.HasSuffix(first, " · echo hi") {
		t.Errorf("stdout %q", out.String())
	}
	calls := f.CallsTo("session.shell")
	if len(calls) != 1 {
		t.Fatalf("session.shell calls: %v", calls)
	}
	raw, _ := json.Marshal(calls[0].Args)
	for _, want := range []string{`"command":"echo hi"`, `"async":true`, `"job":true`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("session.shell %s lacks %s", raw, want)
		}
	}
	if len(f.CallsTo("turn.submit")) != 0 {
		t.Error("no prompt is submitted for a shell job")
	}
	// A daemon without shell jobs.
	errw.Reset()
	if code := background(context.Background(), f, daemonlink.Capabilities{}, o, t.TempDir(), &out, &errw); code != exitError || !strings.Contains(errw.String(), "shell_async") {
		t.Errorf("old daemon: %d %q", code, errw.String())
	}
}

// OWN-038: `sxh self-hosted-runner` checks the nested-model options with
// Claude Code 2.1.346's texts (live), then stops at Anthropic's service.
func TestSelfHostedRunner(t *testing.T) {
	run := func(env map[string]string, args ...string) (int, string) {
		root := rootCommand()
		p, err := root.Parse(append([]string{"self-hosted-runner"}, args...))
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		var errw bytes.Buffer
		code := selfHostedRunner(p, func(k string) string { return env[k] }, &errw)
		return code, errw.String()
	}
	usage := "\nRun 'sxh self-hosted-runner --help' for usage.\n"
	for _, c := range []struct {
		env  map[string]string
		args string
		want string
	}{
		{nil, "", "error: " + runnerNoSecret + usage},
		{nil, "--nested-model-call-budget x", `error: --nested-model-call-budget must be a whole number from 0 to 999999999 (got: "x")` + usage},
		{nil, "--nested-model-call-budget 1000000000", `error: --nested-model-call-budget must be a whole number from 0 to 999999999 (got: "1000000000")` + usage},
		{map[string]string{"SELF_HOSTED_RUNNER_NESTED_MODEL_CALL_BUDGET": "-1"}, "", `error: SELF_HOSTED_RUNNER_NESTED_MODEL_CALL_BUDGET must be a whole number from 0 to 999999999 (got: "-1")` + usage},
		{nil, "--nested-model-call-budget 5", "error: " + runnerNoSecret + usage},
		{nil, "--nested-model-access", "error: " + runnerNeedsAllow + usage},
		{nil, "--nested-model-access --nested-model-allow m --proxy-authorization-file /x", "error: --nested-model-access cannot be combined with --proxy-authorization-command / --proxy-authorization-file: the runner might send nested model calls past that proxy. Remove one of the two." + usage},
		{map[string]string{"SELF_HOSTED_RUNNER_NESTED_MODEL_ALLOW": "m*"}, "--nested-model-access", "error: " + runnerNoSecret + usage},
		{map[string]string{"SELF_HOSTED_RUNNER_ENVIRONMENT_SECRET": "s"}, "--nested-model-access --nested-model-allow m --nested-model-call-budget 0", "error: " + runnerNotAvailable + usage},
	} {
		code, got := run(c.env, strings.Fields(c.args)...)
		if code != exitRunnerUsage || got != c.want {
			t.Errorf("%q %v:\n got %d %q\nwant %q", c.args, c.env, code, got, c.want)
		}
	}
}

// OWN-050: `sxh --bg` with an option the session program refuses is,
// as in Claude Code 2.1.346 (live), a background session that failed
// before it started: the refused options come out of the command line
// (with the value Claude Code's dispatcher reads for -m, --routine and
// --nested-model-call-budget) and the parser's error is the detail.
func TestBgStartFailure(t *testing.T) {
	for _, c := range []struct {
		args, rest, detail string
		ok                 bool
	}{
		{"--bg --hard-fail hello", "--bg hello", "exit 1 before init — error: unknown option '--hard-fail'", true},
		{"--bg -m x hello", "--bg hello", "exit 1 before init — error: unknown option '-m'", true},
		{"--bg --nested-model-access hello", "--bg hello", "exit 1 before init — error: unknown option '--nested-model-access'", true},
		{"--bg --nested-model-call-budget 5 hello", "--bg hello", "exit 1 before init — error: unknown option '--nested-model-call-budget'", true},
		{"--bg --routine nosuch", "--bg", "exit 1 before init — error: unknown option '--routine' (Did you mean --continue?)", true},
		{"--background --hard-fail --bogus x", "--background x", "exit 1 before init — error: unknown option '--hard-fail'", true},
		{"--hard-fail hello", "", "", false},
		{"--bg -- --hard-fail", "", "", false},
	} {
		args := strings.Fields(c.args)
		root := rootCommand()
		_, perr := root.Parse(args)
		rest, detail, ok := bgStartFailure(root, args, perr)
		if ok != c.ok || strings.Join(rest, " ") != c.rest || detail != c.detail {
			t.Errorf("%q: got %v %q %q, want %v %q %q", c.args, ok, rest, detail, c.ok, c.rest, c.detail)
		}
	}
}

// OWN-050: the session is created, marked failed before it started with
// the detail and the prompt, named after the prompt, and nothing is
// submitted; stdout has Claude Code's `backgrounded · <id>` lines. A
// daemon without feature session_start_error gets the error at once.
func TestBackgroundStartFailed(t *testing.T) {
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "9c1d2e3f-0000-4000-8000-000000000000"}}
	f.CallFn = func(string, any, any) error { return nil }
	caps := daemonlink.Capabilities{Features: map[string]bool{"session_start_error": true, "session_background": true}}
	o, err := parseFlags([]string{"--bg", "--hard-fail", "fix", "the", "bug"}, &bytes.Buffer{})
	if err != nil || !o.background || o.bgStartError == "" {
		t.Fatalf("parse: %+v %v", o, err)
	}
	var out, errw bytes.Buffer
	if code := background(context.Background(), f, caps, o, t.TempDir(), &out, &errw); code != exitOK {
		t.Fatalf("code %d: %s", code, errw.String())
	}
	if first := strings.SplitN(out.String(), "\n", 2)[0]; !strings.HasPrefix(first, "backgrounded · ") || strings.Contains(first, "idle") {
		t.Errorf("stdout %q", out.String())
	}
	upd := f.CallsTo("session.update")
	if len(upd) != 1 {
		t.Fatalf("session.update calls: %v", upd)
	}
	raw, _ := json.Marshal(upd[0].Args)
	for _, want := range []string{`"start_error":"exit 1 before init — error: unknown option '--hard-fail'"`, `"start_prompt":"fix the bug"`, `"background":"1"`, `"name":"fix the bug"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("session.update %s lacks %s", raw, want)
		}
	}
	if len(f.CallsTo("turn.submit")) != 0 {
		t.Error("nothing runs in a session that failed before it started")
	}
	// Without a prompt: Claude Code's idle suffix.
	o, _ = parseFlags([]string{"--bg", "--routine", "nosuch"}, &bytes.Buffer{})
	out.Reset()
	if code := background(context.Background(), f, caps, o, t.TempDir(), &out, &errw); code != exitOK {
		t.Fatalf("code %d: %s", code, errw.String())
	}
	if first := strings.SplitN(out.String(), "\n", 2)[0]; !strings.HasSuffix(first, " (idle — send a prompt to start)") {
		t.Errorf("idle stdout %q", out.String())
	}
	// An older daemon.
	errw.Reset()
	if code := background(context.Background(), f, daemonlink.Capabilities{}, o, t.TempDir(), &out, &errw); code != exitError ||
		errw.String() != "error: unknown option '--routine'\n(Did you mean --continue?)\n" {
		t.Errorf("old daemon: %d %q", code, errw.String())
	}
}
