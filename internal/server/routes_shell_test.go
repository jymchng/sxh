package server_test

// L3 tests of the shell area (SHELL-1): the working directory that
// carries over, per-call timeouts, descriptions, the launch environment
// and saved output, against a real daemon over the Unix socket.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

var shellTurnSeq int

// shell runs one user turn whose model response is a single
// Bash call and returns the tool result the model got back.
func (e *e1) shell(args map[string]any) string {
	e.t.Helper()
	return e.shellTool("Bash", args)
}

// shellTool runs one user turn whose model response is a single call of
// tool and returns the tool result the model got back.
func (e *e1) shellTool(tool string, args map[string]any) string {
	e.t.Helper()
	shellTurnSeq++
	name := fmt.Sprintf("sh%d", shellTurnSeq)
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: name, Match: "^" + name,
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_"+name, tool, args)}},
			{Text: []string{"ok"}},
		},
	}}})
	e.submit(name)
	reqs := e.d.Fake().RequestsFor(name)
	if len(reqs) != 2 {
		// A request the rule did not serve: say what its turn input was
		// (an automatic notice taken mid-turn, say).
		if all := e.d.Fake().Requests(); len(all) > 0 {
			r := all[len(all)-1]
			m := r.Messages[len(r.Messages)-1]
			e.t.Logf("last request: %d messages, last %s %q", len(r.Messages), m.Role, m.Text())
		}
		e.t.Fatalf("%s: %d provider requests", name, len(reqs))
	}
	// The result may be followed by notes (the Environment update after cd).
	for i := len(reqs[1].Messages) - 1; i >= 0; i-- {
		for _, blk := range reqs[1].Messages[i].Blocks {
			if v, ok := blk.(providers.ToolResultBlock); ok {
				return "\n" + v.Content
			}
		}
	}
	e.t.Fatalf("%s: no tool result in the second request", name)
	return ""
}

func (e *e1) run(cmd string) string { return e.shell(map[string]any{"command": cmd}) }

// lastShellResult is the content of the session's last tool_result item.
func (e *e1) lastShellResult() map[string]any {
	e.t.Helper()
	items, err := e.d.App.ConversationList(context.Background(), e.sid, 0, 1000)
	if err != nil {
		e.t.Fatal(err)
	}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == conversation.ToolResult {
			var c map[string]any
			if err := json.Unmarshal(items[i].Content, &c); err != nil {
				e.t.Fatal(err)
			}
			return c
		}
	}
	e.t.Fatal("no tool_result item")
	return nil
}

func (e *e1) session() *client.Session {
	e.t.Helper()
	s, err := e.c.SessionGet(context.Background(), e.sid)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func needUserShell(t *testing.T) {
	t.Helper()
	if shellenv.Detect("", os.Getenv("SHELL")).Kind == shellenv.Posix {
		t.Skip("neither bash nor zsh is installed")
	}
}

func TestShellCwdPersistsInsideRootsAndSurvivesRestart(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	root := e.session().WorkspacePath
	deep := filepath.Join(root, "sub", "deep")

	if out := e.run("mkdir -p sub/deep && cd sub/deep && pwd"); out != "\n"+deep {
		t.Fatalf("first command: %q", out)
	}
	// The next call starts where the previous one ended; variables do not
	// carry over.
	if out := e.run(`pwd; export CARRIED=1; echo "[$CARRIED]"`); out != "\n"+deep+"\n[1]" {
		t.Fatalf("second command: %q", out)
	}
	if out := e.run(`pwd; echo "[$CARRIED]"`); out != "\n"+deep+"\n[]" {
		t.Fatalf("environment must not persist: %q", out)
	}
	if got := e.session().Config[application.ConfigShellCwd]; got != deep {
		t.Fatalf("session.get shell.cwd = %q, want %q", got, deep)
	}
	st, err := e.c.ShellStatus(ctx, e.sid)
	if err != nil || st.Cwd != deep || st.Primary != root || st.Shell.Path == "" || st.DefaultTimeoutMS != 120000 || st.MaxTimeoutMS != 600000 || st.OutputLimit != 30000 {
		t.Fatalf("shell.status: %+v %v", st, err)
	}
	if n := e.eventTypes("shell.cwd_changed")["shell.cwd_changed"]; n != 1 {
		t.Fatalf("%d shell.cwd_changed events, want 1 (an unchanged directory writes nothing)", n)
	}

	// The directory survives a daemon restart.
	e.d.Restart(t)
	e.reconnect()
	if out := e.run("pwd"); out != "\n"+deep {
		t.Fatalf("after restart: %q", out)
	}

	// A background command starts there too and does not move it. It
	// waits for a gate the test opens after the turn: a command that ended
	// during the turn would have its exit notice taken by the turn at its
	// next tool round (BG-29, as in Claude Code), and this turn's script
	// answers its own prompt only.
	gate := filepath.Join(e.d.Dir, "bg.gate")
	out := e.shell(map[string]any{"command": "cd / && while [ ! -e " + gate + " ]; do sleep 0.02; done; pwd > " + filepath.Join(root, "bg.txt"), "run_in_background": true})
	if !strings.HasPrefix(strings.TrimSpace(out), "Command running in background with ID: ") {
		t.Fatalf("background: %q", out)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "the background command", func() bool {
		raw, _ := os.ReadFile(filepath.Join(root, "bg.txt"))
		return string(raw) == "/\n"
	})
	// Its exit notice runs as a turn of its own (no rule answers it):
	// wait for that turn to end, or the next turn would take the notice.
	waitUntil(t, 10*time.Second, "the exit notice's turn", func() bool {
		for _, tr := range e.turnsFrom("system") {
			if strings.Contains(tr.Input, "bg.gate") && tr.Status.Terminal() {
				return true
			}
		}
		return false
	})
	e.waitIdle()
	if got := e.session().Config[application.ConfigShellCwd]; got != deep {
		t.Fatalf("a background command moved the directory to %q", got)
	}

	// Leaving the roots resets to the primary root, and says so.
	outside := t.TempDir()
	out = e.run("cd " + outside + " && echo left")
	if out != "\nleft\nShell cwd was reset to "+root {
		t.Fatalf("leaving the roots: %q", out)
	}
	if out := e.run("pwd"); out != "\n"+root {
		t.Fatalf("after the reset: %q", out)
	}
	if _, set := e.session().Config[application.ConfigShellCwd]; set {
		t.Fatal("shell.cwd must be cleared at the primary root")
	}

	// An added root is inside.
	if _, err := e.c.SessionAddDir(ctx, e.sid, outside); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(outside)
	e.run("cd " + outside)
	if out := e.run("pwd"); out != "\n"+real {
		t.Fatalf("in the added root: %q", out)
	}

	// A directory that disappears resets before the next command.
	e.run("mkdir " + filepath.Join(root, "gone") + " && cd " + filepath.Join(root, "gone"))
	if err := os.Remove(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	out = e.run("pwd")
	if out != "\n"+root+"\nShell cwd was reset to "+root {
		t.Fatalf("a vanished directory: %q", out)
	}
}

func TestShellUserCommandsShareTheWorkingDirectory(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	root := e.session().WorkspacePath
	if err := os.MkdirAll(filepath.Join(root, "pkg", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The user's "!cd" moves the directory the model's commands use.
	res, err := e.c.SessionShell(ctx, e.sid, "cd pkg && pwd", client.ShellOptions{})
	if err != nil || strings.TrimSpace(res.Stdout) != filepath.Join(root, "pkg") {
		t.Fatalf("user shell: %+v %v", res, err)
	}
	if out := e.run("pwd"); out != "\n"+filepath.Join(root, "pkg") {
		t.Fatalf("the model's command: %q", out)
	}
	// session.cwd.set ("/cd"): relative to the current directory,
	// confined to the roots, controller only.
	got, err := e.c.SessionCwdSet(ctx, e.sid, "a")
	if err != nil || got.Cwd != filepath.Join(root, "pkg", "a") || !got.Changed {
		t.Fatalf("session.cwd.set: %+v %v", got, err)
	}
	if out := e.run("pwd"); out != "\n"+filepath.Join(root, "pkg", "a") {
		t.Fatalf("after session.cwd.set: %q", out)
	}
	for _, bad := range []string{"/", t.TempDir(), "missing", "~", ""} {
		if _, err := e.c.SessionCwdSet(ctx, e.sid, bad); rpcCode(err) != -32602 {
			t.Fatalf("session.cwd.set %q: %v", bad, err)
		}
	}
	if got, err = e.c.SessionCwdSet(ctx, e.sid, root); err != nil || got.Cwd != root {
		t.Fatalf("back to the root: %+v %v", got, err)
	}
	obs := e.d.Client(t)
	if _, err := obs.SessionAttach(ctx, e.sid, "observer"); err != nil {
		t.Fatal(err)
	}
	if _, err := obs.SessionCwdSet(ctx, e.sid, "pkg"); err == nil || !strings.Contains(err.Error(), "controller role required") {
		t.Fatalf("observer session.cwd.set: %v", err)
	}
	// session.configure cannot set the shell keys.
	for _, key := range []string{application.ConfigShellCwd, application.ConfigShellEnv} {
		var out map[string]any
		if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": e.sid, key: "/"}, &out); err == nil {
			t.Fatalf("session.configure accepted %s", key)
		}
	}
}

// BG-07: by default (Claude Code) a command still running at its timeout
// moves to the background; since 2.1.349 (D349-45/46) one that starts
// with sleep does too.
func TestShellTimeoutBackgroundsByDefaultSleepToo(t *testing.T) {
	e := startE1(t, nil)
	if out := e.shell(map[string]any{"command": "echo begun; sleep 30", "timeout": 300}); !strings.Contains(out, "Command did not complete within its 1s timeout and was moved to the background") {
		t.Fatalf("default at the timeout: %q", out)
	}
	if out := e.shell(map[string]any{"command": "sleep 3; echo late", "timeout": 300}); strings.Contains(out, "late") || !strings.Contains(out, "Command did not complete within its 1s timeout and was moved to the background") {
		t.Fatalf("sleep at the timeout: %q", out)
	}
}

func TestShellCallTimeoutIsClampedAndAutoBackgrounds(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Tools.ShellTimeout = config.Duration(20 * time.Second)
		c.Tools.ShellMaxTimeout = config.Duration(21 * time.Second)
		// At or above the default timeout: background at the timeout
		// instead of killing (BG-07).
		c.Processes.AutoBackgroundAfter = config.Duration(20 * time.Second)
	})
	ctx := context.Background()
	start := time.Now()
	out := e.shell(map[string]any{"command": "echo begun; sleep 30; echo ended", "timeout": 400, "description": "Wait a long time"})
	if !strings.Contains(out, "Command did not complete within its 1s timeout and was moved to the background (ID: ") || !strings.Contains(out, "begun") {
		t.Fatalf("timeout result: %q", out)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("the call took %s: its own timeout of 400ms did not apply", d)
	}
	list, err := e.c.ProcessList(ctx, client.ProcessListOptions{SessionID: e.sid})
	if err != nil || len(list) != 1 || !list[0].Running() || !list[0].Promoted || list[0].Name != "Wait a long time" {
		t.Fatalf("backgrounded process: %+v %v", list, err)
	}
	if _, err := e.c.ProcessStop(ctx, list[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	// Above the maximum: clamped silently, as Claude Code does (TOOL-87).
	out = e.shell(map[string]any{"command": "echo quick", "timeout": 86_400_000})
	if out != "\nquick" {
		t.Fatalf("clamped: %q", out)
	}
}

func TestShellTimeoutKillsWithoutAutoBackground(t *testing.T) {
	// Auto-background is on by default (Claude Code); negative turns it off.
	e := startE1(t, func(c *config.Config) { c.Processes.AutoBackgroundAfter = config.Duration(-1) })
	out := e.shell(map[string]any{"command": "echo begun; sleep 30", "timeout": 300})
	if out != "\nExit code 143\nCommand timed out after 300ms\nbegun" {
		t.Fatalf("timed out: %q", out)
	}
	// TOOL-86: without output the result is not empty either (the
	// Anthropic API rejects an empty error result).
	// (`exec sleep 30`: a silent command Claude Code 2.1.337 does not
	// block; a leading `sleep 30` is refused as a standalone sleep.)
	if out = e.shell(map[string]any{"command": "exec sleep 30", "timeout": 300}); out != "\nExit code 143\nCommand timed out after 300ms" {
		t.Fatalf("timed out without output: %q", out)
	}
	if res := e.lastShellResult(); res["timed_out"] != true || res["exit_code"] != float64(143) || res["is_error"] != true || res["timeout_ms"] != float64(300) {
		t.Fatalf("stored timeout result: %v", res)
	}
	// TOOL-87: SIGTERM first (a trap runs), exit code 143 whatever the
	// command makes of it, and stdout and stderr in the order written.
	// A stop before the trap is set (a slow start on a loaded machine)
	// ends the command without "begun": that attempt is retried.
	for attempt := 0; attempt < 5; attempt++ {
		out = e.shell(map[string]any{"command": "trap 'echo got-term >&2; exit 0' TERM; echo begun; sleep 30 & wait", "timeout": 300})
		if out != "\nExit code 143\nCommand timed out after 300ms" {
			break
		}
	}
	if out != "\nExit code 143\nCommand timed out after 300ms\nbegun" {
		t.Fatalf("SIGTERM at the timeout: %q", out)
	}
	if out = e.shell(map[string]any{"command": "echo e1 >&2; echo o1; echo e2 >&2; echo o2"}); out != "\ne1\no1\ne2\no2" {
		t.Fatalf("interleaved output: %q", out)
	}
	if list, _ := e.c.ProcessList(context.Background(), client.ProcessListOptions{SessionID: e.sid}); len(list) != 0 {
		t.Fatalf("a killed command left processes: %+v", list)
	}
}

func TestShellDescriptionInApprovalAndBackgroundNotice(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "ask"}}
	})
	ctx := context.Background()
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "bg", Match: "^start it",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_desc", "Bash", map[string]any{
				"command": "echo built; exit 3", "description": "Build the docs", "run_in_background": true,
			})}},
			{Text: []string{"started"}},
		},
	}, {
		// The exit notice, whether the turn takes it at its next tool
		// round (BG-29) or it runs as a turn of its own.
		Name: "notice", Match: `<summary>Background command "Build the docs"`,
		Steps: []fake.ScriptStep{{Text: []string{"noted"}}},
	}}})
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "start it", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var pending []client.Approval
	waitUntil(t, 10*time.Second, "the approval request", func() bool {
		pending, _ = apr.PermissionList(ctx, client.ApprovalListOptions{SessionID: e.sid, State: "PENDING"})
		return len(pending) == 1
	})
	// The approval carries the call's input, description included.
	var in struct {
		Command, Description string
	}
	if err := json.Unmarshal(pending[0].Input, &in); err != nil || in.Description != "Build the docs" || in.Command != "echo built; exit 3" {
		t.Fatalf("approval input: %s", pending[0].Input)
	}
	if pending[0].Resource != "echo built; exit 3" {
		t.Fatalf("the approval resource must stay the command: %+v", pending[0])
	}
	if _, err := apr.PermissionApprove(ctx, pending[0].ID, client.ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	// The exit notice names the command by its description.
	notice := e.waitNotice("system", `<summary>Background command "Build the docs" failed with exit code 3</summary>`)
	if !strings.Contains(notice.Input, "<tool-use-id>call_desc</tool-use-id>") {
		t.Fatalf("notice: %q", notice.Input)
	}
	list, _ := e.c.ProcessList(ctx, client.ProcessListOptions{SessionID: e.sid})
	if len(list) != 1 || list[0].Name != "Build the docs" || list[0].Command != "echo built; exit 3" {
		t.Fatalf("process record: %+v", list)
	}
}

func TestShellLaunchEnvironment(t *testing.T) {
	needUserShell(t)
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
		c.Auth.Tokens = map[string]string{"tok-ctl": "controller", "tok-apr": "approver"}
		c.Tools.ShellEnvAllow = []string{"MY_SITE_VAR"}
	}})
	ctx := context.Background()
	ws := filepath.Join(d.Dir, "ws")
	venv := filepath.Join(d.Dir, "venv", "bin")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(venv, 0o755); err != nil {
		t.Fatal(err)
	}
	// A "python3" that only the launch PATH reaches.
	if err := os.WriteFile(filepath.Join(venv, "python3"), []byte("#!/bin/sh\necho venv-python\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	auth := func(token string) *client.Client {
		t.Helper()
		c := d.Client(t)
		var out map[string]any
		if err := c.Do(ctx, "runtime.auth", map[string]any{"token": token}, &out); err != nil {
			t.Fatal(err)
		}
		return c
	}
	ctl, apr := auth("tok-ctl"), auth("tok-apr")
	launch := map[string]string{
		"PATH": venv + ":" + os.Getenv("PATH"), "VIRTUAL_ENV": filepath.Dir(venv),
		"MY_SITE_VAR": "site", "UNLISTED_SECRET": "s3cret", "LC_ALL": "C",
	}

	// A controller may create sessions, but not hand them an environment.
	if _, err := ctl.SessionCreateWithEnv(ctx, "x", ws, "", launch); rpcCode(err) != -32004 {
		t.Fatalf("controller session.create with env: %v", err)
	}
	if _, err := ctl.SessionCreate(ctx, "plain", ws, ""); err != nil {
		t.Fatalf("controller session.create without env: %v", err)
	}
	// Loader and shell-startup variables are refused, whoever asks.
	for _, k := range []string{"LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "BASH_ENV", "ENV", "PROMPT_COMMAND"} {
		if _, err := apr.SessionCreateWithEnv(ctx, "x", ws, "", map[string]string{"PATH": "/usr/bin", k: "/tmp/x"}); rpcCode(err) != -32602 || !strings.Contains(err.Error(), k) {
			t.Fatalf("%s: %v", k, err)
		}
	}
	created, err := apr.SessionCreateWithEnv(ctx, "env", ws, "", launch)
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	// session.get names the stored variables (the allow-list applied) and
	// hides their values; shell.status gives the values to the approver.
	sess, err := apr.SessionGet(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	shown := shellenv.DecodeEnv(sess.Config[application.ConfigShellEnv])
	if _, unlisted := shown["UNLISTED_SECRET"]; len(shown) != 4 || unlisted || shown["VIRTUAL_ENV"] != "<redacted>" || shown["MY_SITE_VAR"] != "<redacted>" || shown["PATH"] != "<redacted>" {
		t.Fatalf("environment in session.get: %v", shown)
	}

	e := &e1{t: t, d: d, c: apr, sid: sid, ws: ws}
	if _, err := apr.SessionAttach(ctx, sid, "approver"); err != nil {
		t.Fatal(err)
	}
	status, err := apr.ShellStatus(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	stored := status.Env
	if len(stored) != 4 || stored["VIRTUAL_ENV"] != filepath.Dir(venv) || stored["MY_SITE_VAR"] != "site" || stored["LC_ALL"] != "C" || stored["UNLISTED_SECRET"] != "" {
		t.Fatalf("stored environment: %v", stored)
	}
	out := e.run(`python3; echo "$VIRTUAL_ENV|$MY_SITE_VAR|[$UNLISTED_SECRET]"`)
	if out != "\nvenv-python\n"+filepath.Dir(venv)+"|site|[]" {
		t.Fatalf("command in the launch environment: %q", out)
	}

	// session.env.set: approver only; it replaces the environment.
	if _, err := ctl.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl.SessionEnvSet(ctx, sid, map[string]string{"PATH": "/evil"}); err == nil || !strings.Contains(err.Error(), "approver role required") {
		t.Fatalf("controller session.env.set: %v", err)
	}
	if _, err := apr.SessionEnvSet(ctx, sid, map[string]string{"LD_PRELOAD": "/x.so"}); rpcCode(err) != -32602 {
		t.Fatalf("session.env.set LD_PRELOAD: %v", err)
	}
	set, err := apr.SessionEnvSet(ctx, sid, map[string]string{"MY_SITE_VAR": "changed", "OTHER": "x"})
	if err != nil || len(set.Env) != 1 || set.Env["MY_SITE_VAR"] != "changed" || len(set.Ignored) != 1 || set.Ignored[0] != "OTHER" {
		t.Fatalf("session.env.set: %+v %v", set, err)
	}
	if out := e.run(`echo "$MY_SITE_VAR|[$VIRTUAL_ENV]"; python3 2>/dev/null | grep -c venv-python`); out != "\nchanged|[]\n0" {
		t.Fatalf("after session.env.set: %q", out)
	}
	// The durable event names the variables, never their values.
	evs, err := d.App.EventsReplay(ctx, sid, 0, 1000, []string{"shell.env_changed"})
	if err != nil || len(evs) != 1 || strings.Contains(string(evs[0].Payload), "changed\"") || !strings.Contains(string(evs[0].Payload), `"keys":["MY_SITE_VAR"]`) {
		t.Fatalf("shell.env_changed: %+v %v", evs, err)
	}
	if cleared, err := apr.SessionEnvSet(ctx, sid, nil); err != nil || len(cleared.Env) != 0 {
		t.Fatalf("clearing: %+v %v", cleared, err)
	}
	if s, _ := apr.SessionGet(ctx, sid); s.Config[application.ConfigShellEnv] != "" {
		t.Fatalf("shell.env not cleared: %v", s.Config)
	}
}

// The settings injection point: a registered provider's entries reach
// every command and win over the launch environment.
func TestShellEnvProviderWinsOverLaunchEnv(t *testing.T) {
	needUserShell(t)
	e := startE1(t, nil)
	ctx := context.Background()
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := apr.SessionEnvSet(ctx, e.sid, map[string]string{"LANG": "launch", "TZ": "UTC"}); err != nil {
		t.Fatal(err)
	}
	e.d.App.RegisterShellEnvProvider(func(_ context.Context, sessionID string) []string {
		if sessionID != e.sid {
			return nil
		}
		return []string{"LANG=settings", "FROM_SETTINGS=yes"}
	})
	if out := e.run(`echo "$LANG|$TZ|$FROM_SETTINGS"`); out != "\nsettings|UTC|yes" {
		t.Fatalf("model command: %q", out)
	}
	res, err := e.c.SessionShell(ctx, e.sid, `echo "$LANG|$FROM_SETTINGS"`, client.ShellOptions{})
	if err != nil || res.Stdout != "settings|yes\n" {
		t.Fatalf("user shell: %+v %v", res, err)
	}
	p, err := e.c.ProcessStart(ctx, e.sid, `echo "proc:$LANG|$FROM_SETTINGS"`, client.ProcessStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "the process output", func() bool {
		logs, err := e.c.ProcessLogs(ctx, p.ID, client.ProcessLogsOptions{})
		return err == nil && strings.Contains(logs.Chunk, "proc:settings|yes")
	})
}

func TestShellLargeOutputIsSavedForTheModel(t *testing.T) {
	e := startE1(t, func(c *config.Config) { c.Tools.ShellOutputLimit = 4000 })
	out := e.run("seq 1 30000; echo LAST-LINE")
	// Claude Code's <persisted-output> block (TOOL-30).
	if len(out) > 2500 || !strings.HasPrefix(out, "\n<persisted-output>\nOutput too large (") ||
		!strings.Contains(out, "\n\nPreview (first 2KB):\n1\n2\n3\n") || !strings.HasSuffix(out, "\n527\n...\n</persisted-output>") {
		t.Fatalf("excerpt of %d bytes: %.200q", len(out), out)
	}
	i := strings.Index(out, "Full output saved to: ")
	if i < 0 {
		t.Fatalf("no file path in %q", out[:300])
	}
	path := strings.SplitN(out[i+len("Full output saved to: "):], "\n", 2)[0]
	// Claude Code's place: projects/<slug>/<session>/tool-results/ (STORE-14).
	if !strings.HasPrefix(path, filepath.Join(e.d.Dir, "projects")+"/") || filepath.Base(filepath.Dir(path)) != "tool-results" ||
		filepath.Base(filepath.Dir(filepath.Dir(path))) != e.sid {
		t.Fatalf("output file %q is not under the session's output directory", path)
	}
	full, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(string(full), "29999\n30000\nLAST-LINE\n") || !strings.HasPrefix(string(full), "1\n2\n") {
		t.Fatalf("saved output: %d bytes, %v", len(full), err)
	}
	// The model can read the rest with a shell command.
	if out := e.run("sed -n '15000,15001p' " + path); out != "\n15000\n15001" {
		t.Fatalf("reading the saved output: %q", out)
	}
	// The tool_result item is not truncated again by the loop.
	items, err := e.d.App.ConversationList(context.Background(), e.sid, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if strings.Contains(string(it.Content), `"artifact"`) {
			t.Fatalf("the shell excerpt was stored as an artifact again: %.200s", it.Content)
		}
	}
	// Archiving the session removes its saved output.
	adm := e.d.Client(t)
	if _, err := adm.SessionAttach(context.Background(), e.sid, "admin"); err != nil {
		t.Fatal(err)
	}
	var arch map[string]any
	if err := adm.Do(context.Background(), "session.archive", map[string]any{"session_id": e.sid}, &arch); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "the saved output to be removed", func() bool {
		_, err := os.Stat(path)
		return os.IsNotExist(err)
	})
}

func TestShellStatusSnapshotAndCapabilities(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("alias hello='echo hello-from-rc'\nrcfn() { echo \"rcfn:$1\"; }\nexport RC_VAR=from-rc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if shellenv.Detect("", "/bin/bash").Kind != shellenv.Bash {
		t.Skip("bash is not installed")
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/bash")
	on := true
	e := startE1(t, func(c *config.Config) {
		c.Tools.ShellSnapshot = &on
		c.Tools.ShellSnapshotTimeout = config.Duration(60 * time.Second)
	})
	ctx := context.Background()
	// The first command waits for the capture that started with the
	// daemon, then sees the rc file's aliases, functions and exports.
	if out := e.run(`hello; rcfn x; echo "$RC_VAR"`); out != "\nhello-from-rc\nrcfn:x\nfrom-rc" {
		t.Fatalf("command with the snapshot: %q", out)
	}
	st, err := e.c.ShellStatus(ctx, "")
	if err != nil || st.Snapshot.State != "ready" || st.Snapshot.Aliases < 1 || st.Snapshot.Functions < 1 || st.Shell.Kind != "bash" || st.SessionID != "" {
		t.Fatalf("shell.status: %+v %v", st, err)
	}
	if !strings.HasPrefix(st.Snapshot.Path, filepath.Join(e.d.Dir, "shell-snapshots")+"/") {
		t.Fatalf("snapshot path %q", st.Snapshot.Path)
	}
	found := false
	for _, n := range st.EnvAllow {
		found = found || n == "VIRTUAL_ENV"
	}
	if !found {
		t.Fatalf("env_allow: %v", st.EnvAllow)
	}
	// On demand: a changed rc file is picked up by a refresh.
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("alias hello='echo hello-again'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err = e.c.ShellSnapshotRefresh(ctx); err != nil || st.Snapshot.State != "ready" {
		t.Fatalf("shell.snapshot.refresh: %+v %v", st, err)
	}
	if out := e.run(`hello; type rcfn >/dev/null 2>&1 || echo no-rcfn`); out != "\nhello-again\nno-rcfn" {
		t.Fatalf("after the refresh: %q", out)
	}
	// A broken rc file falls back to the login shell, which does not
	// read it: commands keep running, without the rc file's aliases.
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("exit 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err = e.c.ShellSnapshotRefresh(ctx); err != nil || st.Snapshot.State != "ready" || st.Snapshot.Mode != "login" {
		t.Fatalf("refresh with a broken rc file: %+v %v", st, err)
	}
	if out := e.run("type hello >/dev/null 2>&1 || echo no-alias; echo still-running"); out != "\nno-alias\nstill-running" {
		t.Fatalf("with a broken rc file: %q", out)
	}

	caps, err := e.c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"shell_user", "shell_snapshot", "shell_cwd", "shell_call_timeout", "shell_description", "shell_launch_env", "shell_output_file", "shell_one_stream"} {
		if !caps.Has(f) {
			t.Fatalf("feature %s is not advertised", f)
		}
	}
	for m, want := range map[string]string{
		"shell.status": "observer", "shell.snapshot.refresh": "observer", "session.env.set": "approver", "session.cwd.set": "controller",
	} {
		spec, ok := e.d.Server.Spec(m)
		if !ok || string(spec.Role) != want {
			t.Fatalf("%s: role %q, want %s", m, spec.Role, want)
		}
	}
	if spec, _ := e.d.Server.Spec("shell.snapshot.refresh"); string(spec.Transport) != "controller" {
		t.Fatalf("shell.snapshot.refresh transport = %q", spec.Transport)
	}
}

// TOOL-86 (the owner's captures): a command that ends its own shell with
// SIGTERM, as `pkill -f <words of its own command line>` does, has exit
// code 144, no output and no timeout. The model reads "Exit code 144",
// as from Claude Code 2.1.354 (captures cc-2.1.354/told/zsig), and the stored result holds the same
// text: an empty error result was rejected by the Anthropic API in every
// later request of the session.
func TestShellKilledWithoutOutputHasAText(t *testing.T) {
	needUserShell(t)
	e := startE1(t, nil)
	if out := e.shell(map[string]any{"command": "kill -TERM $$", "timeout": 90000}); out != "\nExit code 144" {
		t.Fatalf("self-killed command: %q", out)
	}
	res := e.lastShellResult()
	if res["output"] != "Exit code 144" || res["exit_code"] != float64(144) || res["is_error"] != true || res["timed_out"] != false || res["timeout_ms"] != float64(90000) {
		t.Fatalf("stored result: %v", res)
	}
	// pkill -f matches the shell that runs the command line (the marker
	// is unique to this run, so nothing else is matched).
	marker := fmt.Sprintf("sxh-own-line-%d-%d", os.Getpid(), time.Now().UnixNano())
	if out := e.run("pkill -f " + marker + "; echo not reached"); out != "\nExit code 144" {
		t.Fatalf("pkill of the own command line: %q", out)
	}
	// Other failures without output, and exit codes that are none.
	if out := e.run("exit 3"); out != "\nExit code 3" {
		t.Fatalf("exit 3: %q", out)
	}
	if out := e.run("grep sxh-no-such-text /dev/null"); out != "\n" {
		t.Fatalf("grep without a match: %q", out)
	}
	if res = e.lastShellResult(); res["is_error"] != false || res["exit_code"] != float64(1) || res["return_code_interpretation"] != "No matches found" {
		t.Fatalf("grep without a match, stored: %v", res)
	}
	// The session goes on.
	if out := e.run("echo alive"); out != "\nalive" {
		t.Fatalf("after the failures: %q", out)
	}
}
