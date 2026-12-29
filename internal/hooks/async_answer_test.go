package hooks

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// OWN-122 (a-hook-async-context-order): a command hook whose first line
// of output is {"async": true} goes on in the background: the dispatch
// does not wait for it, and what it prints after that line is its
// answer, delivered through AsyncDone (Claude Code 2.1.358, live, parity
// runs oddhooks/pre-async-slow and pre-async-ctx). The hook waits for a
// file the test makes, so nothing depends on the machine's speed.
func TestCommandHookSaysAsync(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "go")
	done := make(chan Outcome, 1)
	r := &Runner{AsyncDone: func(_ string, _ Payload, o Outcome) { done <- o }}
	wait := `while [ ! -e "` + gate + `" ]; do sleep 0.02; done; `
	o := r.Run(context.Background(), Hook{Event: PreToolUse, Command: `echo '{"async": true}'; ` + wait + `echo '{"systemMessage": "later"}'`}, t.TempDir(), Payload{})
	if !o.Async || o.Blocked || o.ExitCode != 0 {
		t.Fatalf("the hook said async: %+v", o)
	}
	select {
	case o := <-done:
		t.Fatalf("the hook ended before it was let go: %+v", o)
	default:
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if o := <-done; o.SystemMessage != "later" || o.Async || !o.JSON || !o.Background {
		t.Errorf("what it said in the background: %+v", o)
	}
	r.Wait()

	// A hook that says nothing of the kind is waited for, as before:
	// its answer is the dispatch's.
	o = r.Run(context.Background(), Hook{Event: PreToolUse, Command: `echo '{"systemMessage": "now"}'`}, t.TempDir(), Payload{})
	if o.Async || o.SystemMessage != "now" {
		t.Errorf("a hook that does not say async: %+v", o)
	}
	// {"async": false} and a later line saying async change nothing.
	o = r.Run(context.Background(), Hook{Event: PreToolUse, Command: `echo plain; echo '{"async": true}'`}, t.TempDir(), Payload{})
	if o.Async {
		t.Errorf("async on a later line: %+v", o)
	}
	// A cancelled dispatch ends the hook it waits for.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	o = r.Run(ctx, Hook{Event: PreToolUse, Command: `sleep 30`}, t.TempDir(), Payload{})
	if o.Async {
		t.Errorf("a cancelled dispatch: %+v", o)
	}
	select {
	case o := <-done:
		t.Errorf("AsyncDone for a hook that never said async: %+v", o)
	default:
	}
}
