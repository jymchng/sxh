package server_test

// L3 tests of a shell job's terminal: session.shell_output and
// session.shell_input (feature shell_terminal), as Claude Code 2.1.337
// attaches to a `!` job of its agents view
// (docs/cc-parity/agents-hub-parity.md §10).

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// readShell reads the job's output from 0 until cond holds.
func readShell(t *testing.T, c *client.Client, sid, what string, cond func(o *client.ShellOutput, all string) bool) (*client.ShellOutput, string) {
	t.Helper()
	var all strings.Builder
	var off int64
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		o, err := c.SessionShellOutput(context.Background(), sid, "", off, 500*time.Millisecond)
		if err != nil {
			t.Fatalf("session.shell_output (%s): %v", what, err)
		}
		if o.Offset != off {
			t.Fatalf("offset %d, asked %d", o.Offset, off)
		}
		all.Write(o.Data)
		off = o.NextOffset
		if cond(o, all.String()) {
			return o, all.String()
		}
	}
	t.Fatalf("timed out waiting for %s; output %q", what, all.String())
	return nil, ""
}

// HUB-30: the job runs on a terminal; its raw output is read from an
// offset, a reply is its input, and the output stays readable after the
// end.
func TestShellTerminalOutputAndInput(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	res, err := c.SessionShell(ctx, sid, `test -t 1 && echo tty; read x; echo "got $x"; stty size`, client.ShellOptions{Async: true})
	if err != nil || !res.Async {
		t.Fatalf("async session.shell: %+v %v", res, err)
	}
	o, _ := readShell(t, c, sid, "the first line", func(o *client.ShellOutput, all string) bool { return strings.Contains(all, "tty\r\n") })
	if o.State != "running" || o.ShellID != res.ShellID {
		t.Fatalf("running output: %+v", o)
	}
	// A wait with nothing new returns empty at the deadline.
	start := time.Now()
	idle, err := c.SessionShellOutput(ctx, sid, res.ShellID, o.NextOffset, 300*time.Millisecond)
	if err != nil || len(idle.Data) != 0 || idle.State != "running" || time.Since(start) < 250*time.Millisecond {
		t.Fatalf("idle wait: %+v %v after %s", idle, err, time.Since(start))
	}
	if err := c.SessionShellInput(ctx, sid, "", "", 91, 33); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if err := c.SessionShellInput(ctx, sid, res.ShellID, "hello\r", 0, 0); err != nil {
		t.Fatalf("input: %v", err)
	}
	o, all := readShell(t, c, sid, "the end", func(o *client.ShellOutput, all string) bool { return o.State != "running" })
	if o.State != "done" || o.ExitCode != 0 {
		t.Fatalf("end: %+v", o)
	}
	if want := "tty\r\nhello\r\ngot hello\r\n33 91\r\n"; all != want {
		t.Fatalf("output %q, want %q", all, want)
	}
	// The overview's last line and the recorded item have plain lines.
	waitFor(t, "the finished row", func() bool { return overviewOf(t, c, sid).Activity == "33 91" })
	// Still readable after the end, from any offset; input is refused.
	again, err := c.SessionShellOutput(ctx, sid, "", 5, 0)
	if err != nil || string(again.Data) != all[5:] || again.State != "done" {
		t.Fatalf("after the end: %+v %v", again, err)
	}
	if err := c.SessionShellInput(ctx, sid, "", "x\r", 0, 0); rpcCode(err) != -32002 {
		t.Fatalf("input to an ended job: %v, want a conflict", err)
	}
	// A session that never ran a job has no output.
	other := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if _, err := c.SessionShellOutput(ctx, other, "", 0, 0); rpcCode(err) != -32001 {
		t.Fatalf("output of a session without a job: %v, want not found", err)
	}
	if _, err := c.SessionShellOutput(ctx, sid, "sh_other", 0, 0); rpcCode(err) != -32001 {
		t.Fatalf("output of another shell id: %v, want not found", err)
	}
}

// HUB-30: Ctrl+C typed into the job's terminal interrupts it: the job is
// stopped (Claude Code lists a job that SIGINT ended as stopped) and its
// output is gone; a job stopped by session.shell_cancel loses it too.
func TestShellTerminalInterrupt(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if res, err := c.SessionShell(ctx, sid, "echo up; sleep 60", client.ShellOptions{Async: true}); err != nil || !res.Async {
		t.Fatalf("async session.shell: %+v %v", res, err)
	}
	readShell(t, c, sid, "the first line", func(o *client.ShellOutput, all string) bool { return strings.Contains(all, "up") })
	// A ^C typed while the shell forks sleep can be lost: the child gets
	// the SIGINT before execve, still under the shell's handler, and
	// execve forgets it; the shell then waits for a sleep that runs on.
	// That is the shells' own race (dash and bash alike, seen in about 1
	// run of 60 when ^C follows "up" at once), not sxh's; a user's second
	// ^C stops the job, so the test types it again until it stops.
	stopped := func() bool { return overviewOf(t, c, sid).Status == "stopped" }
	for i := 0; ; i++ {
		if err := c.SessionShellInput(ctx, sid, "", "\x03", 0, 0); err != nil {
			t.Fatalf("^C: %v", err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for !stopped() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if stopped() {
			break
		}
		if i == 4 {
			t.Fatal("timed out waiting for the stopped row")
		}
	}
	if e := overviewOf(t, c, sid); e.Activity != "stopped" || e.Shell == nil || e.Shell.State != "stopped" {
		t.Fatalf("interrupted job: %+v shell %+v", e, e.Shell)
	}
	if _, err := c.SessionShellOutput(ctx, sid, "", 0, 0); rpcCode(err) != -32001 {
		t.Fatalf("output of a stopped job: %v, want not found", err)
	}
	if n := len(itemsOfType(listItems(t, c, sid), "user_shell")); n != 0 {
		t.Fatalf("an interrupted job recorded %d items", n)
	}

	sid2 := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	res, err := c.SessionShell(ctx, sid2, "echo up; sleep 60", client.ShellOptions{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	readShell(t, c, sid2, "the first line", func(o *client.ShellOutput, all string) bool { return strings.Contains(all, "up") })
	if ok, err := c.SessionShellCancel(ctx, sid2, res.ShellID, ""); err != nil || !ok {
		t.Fatalf("shell_cancel: %v %v", ok, err)
	}
	waitFor(t, "the cancelled row", func() bool { return overviewOf(t, c, sid2).Status == "stopped" })
	if _, err := c.SessionShellOutput(ctx, sid2, "", 0, 0); rpcCode(err) != -32001 {
		t.Fatalf("output of a cancelled job: %v, want not found", err)
	}
	// Input to a session without a running job is a conflict (Claude
	// Code: `That session isn't running`).
	if err := c.SessionShellInput(ctx, sid2, "", "x\r", 0, 0); rpcCode(err) != -32002 {
		t.Fatalf("input to a stopped command: %v, want a conflict", err)
	}

	// A shell job session (session.shell {job}) whose output is gone
	// answers input with not found: Claude Code's `Output no longer
	// available` for a reply to a stopped job.
	sid3 := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	res, err = c.SessionShell(ctx, sid3, "echo up; sleep 60", client.ShellOptions{Async: true, Job: true})
	if err != nil {
		t.Fatal(err)
	}
	readShell(t, c, sid3, "the first line", func(o *client.ShellOutput, all string) bool { return strings.Contains(all, "up") })
	if e := overviewOf(t, c, sid3); !e.ShellJob {
		t.Fatalf("a job session is not marked: %+v", e)
	}
	if ok, err := c.SessionShellCancel(ctx, sid3, res.ShellID, ""); err != nil || !ok {
		t.Fatalf("shell_cancel: %v %v", ok, err)
	}
	waitFor(t, "the cancelled job", func() bool { return overviewOf(t, c, sid3).Status == "stopped" })
	if err := c.SessionShellInput(ctx, sid3, "", "x\r", 0, 0); rpcCode(err) != -32001 {
		t.Fatalf("input to a stopped job session: %v, want not found", err)
	}
}

// HUB-35: a running job that stopped at an unfinished line for 2 s (a
// prompt) needs input, as Claude Code's blocked job; its input makes it
// work again.
func TestShellJobWaitingForInput(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	res, err := c.SessionShell(ctx, sid, `read -p 'name? ' x; echo "got $x"; sleep 30`, client.ShellOptions{Async: true, Job: true})
	if err != nil || !res.Async {
		t.Fatalf("async session.shell: %+v %v", res, err)
	}
	readShell(t, c, sid, "the prompt", func(o *client.ShellOutput, all string) bool { return strings.Contains(all, "name? ") })
	waitFor(t, "the job to wait for input", func() bool {
		e := overviewOf(t, c, sid)
		return e.Status == "needs_input" && e.Shell != nil && e.Shell.Waiting && e.Shell.State == "running" && e.Activity == "name?"
	})
	if err := c.SessionShellInput(ctx, sid, res.ShellID, "bob\r", 0, 0); err != nil {
		t.Fatalf("input: %v", err)
	}
	waitFor(t, "the job to work again", func() bool {
		e := overviewOf(t, c, sid)
		return e.Status == "running" && e.Shell != nil && !e.Shell.Waiting && e.Activity == "got bob"
	})
	// A job that prints whole lines and then sleeps never waits.
	time.Sleep(2500 * time.Millisecond)
	if e := overviewOf(t, c, sid); e.Status != "running" || e.Shell.Waiting {
		t.Fatalf("a quiet job after a whole line: status %q shell %+v", e.Status, e.Shell)
	}
	if ok, err := c.SessionShellCancel(ctx, sid, res.ShellID, ""); err != nil || !ok {
		t.Fatalf("shell_cancel: %v %v", ok, err)
	}
	waitFor(t, "the stopped row", func() bool { return overviewOf(t, c, sid).Status == "stopped" })
	caps, err := c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, "overview_shell_waiting") {
		t.Fatalf("overview_shell_waiting is not advertised: %v %v", caps, err)
	}
}

// HUB-30: the feature is advertised.
func TestShellTerminalCapability(t *testing.T) {
	d, _ := startWS(t)
	c := d.Client(t)
	caps, err := c.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(caps.Features, "shell_terminal") || !slices.Contains(caps.Methods, "session.shell_output") || !slices.Contains(caps.Methods, "session.shell_input") {
		t.Fatalf("shell_terminal is not advertised: %v", caps.Features)
	}
}
