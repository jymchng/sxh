package server_test

// L3 tests of user "!" commands as Claude Code 2.1.336 runs them
// (docs/cc-parity/midturn-queue.md §6, feature shell_respond): one output
// stream, the model turn that answers the command, Esc (cancel).

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// lastTwoUserTexts returns the last two user text blocks of a request.
func lastTwoUserTexts(t *testing.T, texts []string) (string, string) {
	t.Helper()
	if len(texts) < 2 {
		t.Fatalf("user texts: %q", texts)
	}
	return texts[len(texts)-2], texts[len(texts)-1]
}

func TestShellRespondStartsAnsweringTurn(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")

	cases := []struct {
		command, stdout, stderr string
	}{
		// Success: the merged output, trailing newline trimmed, as stdout.
		{"echo OK-A; echo ERR-B >&2", "OK-A\nERR-B", ""},
		// A quiet success.
		{"true", "(Bash completed with no output)", ""},
		// Failure: the output, untrimmed, as stderr; no exit code.
		{"echo OUT-1; echo ERR-1 >&2; exit 3", "", "OUT-1\nERR-1\n"},
	}
	for _, tc := range cases {
		res, err := c.SessionShell(ctx, sid, tc.command, client.ShellOptions{Respond: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ReplyTurnID == "" || res.Deferred || res.Interrupted {
			t.Fatalf("%s: result %+v", tc.command, res)
		}
		waitTurn(t, d, sid, res.ReplyTurnID, "COMPLETED")
		in, out := lastTwoUserTexts(t, userTexts(lastRequest(t, d)))
		if in != "<bash-input>"+tc.command+"</bash-input>" {
			t.Fatalf("%s: input block %q", tc.command, in)
		}
		if want := "<bash-stdout>" + tc.stdout + "</bash-stdout><bash-stderr>" + tc.stderr + "</bash-stderr>"; out != want {
			t.Fatalf("%s: output block %q, want %q", tc.command, out, want)
		}
		tr, err := d.App.TurnGet(ctx, sid, res.ReplyTurnID)
		if err != nil || tr.Metadata["source"] != "shell" {
			t.Fatalf("reply turn: %+v %v", tr, err)
		}
		// The answering turn has no prompt of its own.
		for _, it := range listItems(t, c, sid) {
			if it.TurnID == res.ReplyTurnID && it.Type == "user_message" {
				t.Fatalf("%s: the reply turn stored a user message: %s", tc.command, it.Content)
			}
		}
	}

	// Without respond nothing follows the command.
	before := len(d.Fake().Requests())
	res, err := c.SessionShell(ctx, sid, "echo quiet", client.ShellOptions{})
	if err != nil || res.ReplyTurnID != "" {
		t.Fatalf("no respond: %+v %v", res, err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(d.Fake().Requests()); n != before {
		t.Fatalf("a model call followed a command without respond (%d → %d)", before, n)
	}
}

func TestShellCancelRecordsNothing(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	col := collect(t, c, sid)

	type outcome struct {
		res *client.ShellResult
		err error
	}
	done := make(chan outcome, 1)
	start := time.Now()
	go func() {
		res, err := c.SessionShell(ctx, sid, "sleep 30; echo late", client.ShellOptions{IdempotencyKey: "esc-1", Respond: true})
		done <- outcome{res, err}
	}()
	waitFor(t, "the command to start", func() bool {
		for _, p := range col.of("process.output") {
			if p["started"] == true {
				return true
			}
		}
		return false
	})
	if ok, err := c.SessionShellCancel(ctx, sid, "", "esc-1"); err != nil || !ok {
		t.Fatalf("cancel: %v %v", ok, err)
	}
	var o outcome
	select {
	case o = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the cancelled command did not return")
	}
	if o.err != nil || !o.res.Interrupted || o.res.ItemID != "" || o.res.ReplyTurnID != "" || time.Since(start) > 10*time.Second {
		t.Fatalf("cancelled result: %+v %v", o.res, o.err)
	}
	if n := len(itemsOfType(listItems(t, c, sid), "user_shell")); n != 0 {
		t.Fatalf("an interrupted command was recorded (%d items)", n)
	}
	waitFor(t, "process.output ended", func() bool {
		for _, p := range col.of("process.output") {
			if p["ended"] == true && p["interrupted"] == true {
				return true
			}
		}
		return false
	})
	if ok, _ := c.SessionShellCancel(ctx, sid, "", "esc-1"); ok {
		t.Fatal("cancelling a finished command reported a running one")
	}
	if len(d.Fake().Requests()) != 0 {
		t.Fatal("a model call followed an interrupted command")
	}
}

func TestShellRespondWhileTurnActiveRunsAfterIt(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	turnID := heldTurn(t, d, c, sid)

	res, err := c.SessionShell(ctx, sid, "echo during", client.ShellOptions{Respond: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Deferred || res.ReplyTurnID == "" {
		t.Fatalf("result: %+v", res)
	}
	waitTurn(t, d, sid, res.ReplyTurnID, "QUEUED")
	d.Fake().Release("g")
	waitTurn(t, d, sid, turnID, "COMPLETED")
	d.Fake().SetScript(nil)
	waitTurn(t, d, sid, res.ReplyTurnID, "COMPLETED")
	in, out := lastTwoUserTexts(t, userTexts(lastRequest(t, d)))
	if in != "<bash-input>echo during</bash-input>" || !strings.HasPrefix(out, "<bash-stdout>during</bash-stdout>") {
		t.Fatalf("reply request: %q %q", in, out)
	}
}
