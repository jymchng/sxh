package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// OWN-122, Claude Code 2.1.358 (live, -p runs on the stub): --session-id
// names the new session, a second run with the same UUID is refused
// `Error: Session ID <uuid> is already in use.`, --resume <uuid> opens
// it, and --resume <uuid> --session-id <other> --fork-session gives the
// fork the other UUID. Before, the flag was parsed and never applied.
func TestSessionIDFlagIsApplied(t *testing.T) {
	const u1, u2 = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	ws := t.TempDir()
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "sid-test", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sel := func(args ...string) selection {
		o, err := parseFlags(append(args, "--workspace", ws), &bytes.Buffer{})
		if err != nil {
			t.Fatal(err)
		}
		return printSelection(o, ws, caps.Gate)
	}
	first, code, err := selectSession(ctx, link, sel("-p", "--session-id", u1), nil, &bytes.Buffer{})
	if err != nil || code != exitOK {
		t.Fatalf("new session: %d %v", code, err)
	}
	if _, code, err := selectSession(ctx, link, sel("-p", "--session-id", u1), nil, &bytes.Buffer{}); err == nil || code != exitError ||
		err.Error() != "Error: Session ID "+u1+" is already in use." {
		t.Fatalf("the same UUID again: %d %v", code, err)
	}
	if got, _, err := selectSession(ctx, link, sel("-p", "--resume", u1), nil, &bytes.Buffer{}); err != nil || got != first {
		t.Fatalf("--resume <uuid>: %q %v, want %q", got, err, first)
	}
	fork, code, err := selectSession(ctx, link, sel("-p", "--resume", u1, "--session-id", u2, "--fork-session"), nil, &bytes.Buffer{})
	if err != nil || code != exitOK || fork == first {
		t.Fatalf("fork: %q %d %v", fork, code, err)
	}
	if got, _, err := selectSession(ctx, link, sel("-p", "--resume", u2), nil, &bytes.Buffer{}); err != nil || got != fork {
		t.Fatalf("--resume <fork's uuid>: %q %v, want %q", got, err, fork)
	}
	if _, code, err := selectSession(ctx, link, sel("-p", "--resume", u1, "--session-id", u2, "--fork-session"), nil, &bytes.Buffer{}); err == nil || code != exitError ||
		err.Error() != "Error: Session ID "+u2+" is already in use." {
		t.Fatalf("a fork under a used UUID: %d %v", code, err)
	}
}
