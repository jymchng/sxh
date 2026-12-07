package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// TOOL-83 (LAUNCH-07): against sxh-daemon with the shipped trust default,
// a run that cannot show the trust dialog (sxh -p, or stdout not a
// terminal) still gets its session, as Claude Code skips the dialog
// there; the workspace stays untrusted. An interactive launch is refused
// until the dialog was answered, and a folder somebody distrusted is
// refused for both.
func TestSelectSessionUntrustedWorkspace(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Workspace = config.Default().Workspace
	}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "untrusted-test", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	trustOf := func() (st struct {
		Trusted, Decided, Required bool
	}) {
		t.Helper()
		if err := link.Call(ctx, "workspace.trust.get", map[string]any{"path": ws}, &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := trustOf(); !st.Required || st.Trusted {
		t.Fatalf("trust.get with the default configuration: %+v", st)
	}

	// Interactive: refused with -32006 (the launcher then asks).
	sel := selection{workspace: ws, gate: caps.Gate}
	if _, _, err := selectSession(ctx, link, sel, nil, &bytes.Buffer{}); !untrusted(err) {
		t.Fatalf("interactive create in an untrusted workspace: %v", err)
	}
	// Non-interactive: created, nothing recorded.
	sel.untrustedOK = true
	sid, code, err := selectSession(ctx, link, sel, nil, &bytes.Buffer{})
	if err != nil || code != exitOK || sid == "" {
		t.Fatalf("non-interactive create: %q %d %v", sid, code, err)
	}
	if st := trustOf(); st.Trusted || st.Decided {
		t.Fatalf("the workspace became trusted: %+v", st)
	}
	// "Yes" for this run only (the home folder's dialog): the link
	// creates the sessions of that workspace as untrusted.
	link.AllowUntrusted(ws)
	if _, err := link.CreateSession(ctx, "again", ws, ""); err != nil {
		t.Fatalf("create after AllowUntrusted: %v", err)
	}
	// Somebody said no.
	if err := link.Call(ctx, "workspace.trust.set", map[string]any{"path": ws, "trusted": false}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := selectSession(ctx, link, sel, nil, &bytes.Buffer{}); !untrusted(err) {
		t.Fatalf("non-interactive create in a distrusted workspace: %v", err)
	}
}
