package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// OWN-106 (D354-97): a session created with no_persistence is not
// listed, and deleting it removes the logs of its background commands.
func TestSessionWithoutPersistence(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	kept := newSession(t, c, ws, "admin")
	var made struct {
		ID string `json:"id"`
	}
	if err := c.Do(ctx, "session.create", map[string]any{"name": "x", "workspace_path": ws, "no_persistence": true}, &made); err != nil {
		t.Fatal(err)
	}
	attach(t, c, made.ID, "admin")
	var raw json.RawMessage
	if err := c.Do(ctx, "session.list", map[string]any{}, &raw); err != nil {
		t.Fatal(err)
	}
	if s := string(raw); !strings.Contains(s, kept) || strings.Contains(s, made.ID) {
		t.Fatalf("session.list: %s", s)
	}
	var logs []string
	for _, sid := range []string{kept, made.ID} {
		p, err := c.ProcessStart(ctx, sid, "echo out", client.ProcessStartOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if b, _ := os.ReadFile(p.LogPath); len(b) > 0 {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("no output in %q", p.LogPath)
			}
		}
		logs = append(logs, p.LogPath)
	}
	for _, m := range []string{"session.archive", "session.delete"} {
		if err := c.Do(ctx, m, map[string]any{"session_id": made.ID}, nil); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}
	if _, err := os.Stat(logs[0]); err != nil {
		t.Errorf("the other session's log: %v", err)
	}
	if _, err := os.Stat(logs[1]); !os.IsNotExist(err) {
		t.Errorf("the log of the deleted session is left: %v", err)
	}
}
