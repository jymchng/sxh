package main

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// CONF-51: --bg marks the session with session config background
// ("true"), which drives worktree.bgIsolation (feature
// session_background).
func TestBackgroundConfigKey(t *testing.T) {
	o, err := parseFlags([]string{"--bg", "fix the parser"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	f := daemonlink.NewFake()
	f.Caps = daemonlink.CapabilitiesFrom("1", []string{"session.configure", "session.create", "session.update"}, []string{"session_background"})
	var out, errb bytes.Buffer
	if code := background(context.Background(), f, f.Caps, o, t.TempDir(), &out, &errb); code != exitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	found := false
	for _, c := range f.CallsTo("session.configure") {
		if m, ok := c.Args[1].(map[string]any); ok && m["background"] == "true" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no background key sent: %+v", f.CallsTo("session.configure"))
	}
}
