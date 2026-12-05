package server_test

// L3 tests of user "!" commands moved to the background and of large
// outputs, as Claude Code 2.1.336 handles them
// (docs/cc-parity/midturn-queue.md §7, feature shell_background).

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// COMP-19, BG-06: Ctrl+B (session.shell_background) moves a running
// command to the background: the session.shell call returns the report,
// the model is told so behind Claude Code's caveat and no turn answers
// it; when the command ends, the process manager's exit notice starts
// the turn that tells the model.
func TestShellBackgroundByUser(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	col := collect(t, c, sid)

	if p, err := c.SessionShellBackground(ctx, sid, "", "nothing-runs"); err != nil || p != nil {
		t.Fatalf("no running command: %+v %v", p, err)
	}
	const cmd = "echo early; sleep 1.5; echo BG-DONE"
	type outcome struct {
		res *client.ShellResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := c.SessionShell(ctx, sid, cmd, client.ShellOptions{IdempotencyKey: "bg-1", Respond: true})
		done <- outcome{res, err}
	}()
	waitFor(t, "the command's first output", func() bool {
		for _, p := range col.of("process.output") {
			if s, _ := p["chunk"].(string); strings.Contains(s, "early") {
				return true
			}
		}
		return false
	})
	before := len(d.Fake().Requests())
	p, err := c.SessionShellBackground(ctx, sid, "", "bg-1")
	if err != nil || p == nil || p.ID == "" || p.Status != "running" {
		t.Fatalf("shell_background: %+v %v", p, err)
	}
	var o outcome
	select {
	case o = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("session.shell did not return after Ctrl+B")
	}
	report := "Command was manually backgrounded by user with ID: " + p.ID + ". Output is being written to: " + p.LogPath + "."
	if o.err != nil || o.res.Background != "user" || o.res.ProcessID != p.ID || o.res.ReplyTurnID != "" || o.res.Stdout != report {
		t.Fatalf("result after Ctrl+B: %+v %v", o.res, o.err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(d.Fake().Requests()); n != before {
		t.Fatalf("a model call followed the move to the background (%d → %d)", before, n)
	}

	// The exit notice starts the turn that tells the model.
	waitFor(t, "the exit notice's model call", func() bool { return len(d.Fake().Requests()) > before })
	texts := userTexts(lastRequest(t, d))
	joined := strings.Join(texts, "\n")
	for _, want := range []string{
		"<local-command-caveat>The command below was run directly in Claude Code, not sent to you as a request, and its output goes straight to the user. It's recorded here as context for later messages.</local-command-caveat>",
		"<bash-input>" + cmd + "</bash-input>",
		"<bash-stdout>" + report + "</bash-stdout><bash-stderr></bash-stderr>",
		`Background command "` + cmd + `" completed (exit code 0)`,
		"BG-DONE",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("the model was not told %q:\n%s", want, joined)
		}
	}
	// Order: caveat, input, report, then the notice.
	if i, j := strings.Index(joined, "<local-command-caveat>"), strings.Index(joined, "<bash-input>"+cmd); i < 0 || j < i {
		t.Fatalf("caveat after the input:\n%s", joined)
	}
}

// COMP-19: a command still running at its timeout moves to the
// background with the output read so far (Claude Code: "Command did not
// complete within its 120s timeout and was moved to the background");
// no turn answers it.
func TestShellTimeoutMovesToBackground(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	before := len(d.Fake().Requests())
	res, err := c.SessionShell(ctx, sid, "echo START; sleep 30; echo T-END", client.ShellOptions{Timeout: time.Second, Respond: true})
	if err != nil || res.Background != "timeout" || res.ReplyTurnID != "" || res.TimedOut {
		t.Fatalf("timeout: %+v %v", res, err)
	}
	if !strings.HasPrefix(res.Stdout, "START\nCommand did not complete within its 1s timeout and was moved to the background (ID: "+res.ProcessID+"). Output is being written to: ") ||
		!strings.HasSuffix(res.Stdout, "If it is no longer needed, stop it with process_stop. To check interim output, use read_file on that file path.") {
		t.Fatalf("report: %q", res.Stdout)
	}
	pr, err := c.ProcessGet(ctx, res.ProcessID)
	if err != nil || pr.Status != "running" || !pr.Promoted || pr.StartedBy != "user" {
		t.Fatalf("process: %+v %v", pr, err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(d.Fake().Requests()); n != before {
		t.Fatalf("a model call followed (%d → %d)", before, n)
	}
	if _, err := c.ProcessStop(ctx, res.ProcessID, ""); err != nil {
		t.Fatal(err)
	}
}

// COMP-19: the output of a successful command above 30000 characters is
// saved to a file; the model gets Claude Code's <persisted-output>
// preview (checked against a live 2.1.336 capture of `! seq 1 20000`).
// A failed command's output is cut to its first 30000 characters with no
// note.
func TestShellLargeOutputPersisted(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")

	res, err := c.SessionShell(ctx, sid, "seq 1 20000", client.ShellOptions{Respond: true})
	if err != nil || res.OutputFile == "" || res.ReplyTurnID == "" {
		t.Fatalf("result: %+v %v", res, err)
	}
	want, _ := exec.Command("seq", "1", "20000").Output()
	if data, err := os.ReadFile(res.OutputFile); err != nil || string(data) != string(want) {
		t.Fatalf("saved file: %d bytes, want %d (%v)", len(data), len(want), err)
	}
	waitTurn(t, d, sid, res.ReplyTurnID, "COMPLETED")
	_, out := lastTwoUserTexts(t, userTexts(lastRequest(t, d)))
	var preview []string
	for i := 1; i <= 527; i++ {
		preview = append(preview, strconv.Itoa(i))
	}
	exp := "<bash-stdout><persisted-output>\nOutput too large (106.3KB). Full output saved to: " + res.OutputFile +
		"\n\nPreview (first 2KB):\n" + strings.Join(preview, "\n") + "\n...\n</persisted-output></bash-stdout><bash-stderr></bash-stderr>"
	if out != exp {
		t.Fatalf("model text:\n got %.300q…\nwant %.300q…", out, exp)
	}
	if !strings.HasPrefix(res.OutputFile, d.Dir) || !strings.HasSuffix(res.OutputFile, res.ShellID+".txt") {
		t.Fatalf("file location %s", res.OutputFile)
	}

	// Angle brackets in the preview are escaped, with Claude Code's note.
	res, err = c.SessionShell(ctx, sid, `for i in $(seq 1 3000); do echo "<a>$i</a> x>y"; done`, client.ShellOptions{Respond: true})
	if err != nil || res.OutputFile == "" {
		t.Fatalf("result: %+v %v", res, err)
	}
	waitTurn(t, d, sid, res.ReplyTurnID, "COMPLETED")
	_, out = lastTwoUserTexts(t, userTexts(lastRequest(t, d)))
	if !strings.Contains(out, "Output too large (45.8KB)") || !strings.Contains(out, "\n<\\a\\>1<\\/a\\> x\\>y\n<\\a\\>2<\\/a\\> x\\>y\n") ||
		!strings.HasSuffix(out, "\n...\nThe backslash after each opening angle bracket and before each closing one in this preview was added by Claude Code; it is not in the output or the saved file.\n</persisted-output></bash-stdout><bash-stderr></bash-stderr>") {
		t.Fatalf("escaped preview: %q", out[max(len(out)-400, 0):])
	}

	// A failure is sent inline, cut to 30000 characters, no note.
	res, err = c.SessionShell(ctx, sid, "seq 1 20000; false", client.ShellOptions{Respond: true})
	if err != nil || res.OutputFile != "" {
		t.Fatalf("failure: %+v %v", res, err)
	}
	waitTurn(t, d, sid, res.ReplyTurnID, "COMPLETED")
	_, out = lastTwoUserTexts(t, userTexts(lastRequest(t, d)))
	if exp := "<bash-stdout></bash-stdout><bash-stderr>" + string(want[:30000]) + "</bash-stderr>"; out != exp {
		t.Fatalf("failed output: %d chars, ends %q", len(out), out[max(len(out)-60, 0):])
	}
}
