package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// HUB-12 (Claude Code 2.1.341, live): Ctrl+X twice on the session an
// agents view was opened from removes it from the view but keeps the
// conversation, which `--resume` opens again. sxh-daemon records it with
// session.update {merge_metadata: {hub_removed_at}} (its own clock):
// session.overview flags the session removed until it runs a newer turn,
// and the session can still be attached and prompted.
func TestOverviewRemovedSessionStaysResumable(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.submit("first prompt")
	e.waitIdle()
	removed := func() bool {
		ov, err := e.c.SessionOverview(ctx, client.OverviewOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range ov.Sessions {
			if s.SessionID == e.sid {
				return s.Removed
			}
		}
		t.Fatalf("session %s not in the overview", e.sid)
		return false
	}
	if removed() {
		t.Fatal("removed before the update")
	}
	if err := e.c.Do(ctx, "session.update", map[string]any{"session_id": e.sid, "merge_metadata": map[string]string{"hub_removed_at": "1"}}, nil); err != nil {
		t.Fatal(err)
	}
	if !removed() {
		t.Fatal("not removed after session.update hub_removed_at")
	}
	var s struct {
		Metadata map[string]string `json:"metadata"`
	}
	if err := e.c.Do(ctx, "session.get", map[string]any{"session_id": e.sid}, &s); err != nil {
		t.Fatal(err)
	}
	if at, err := time.Parse(time.RFC3339Nano, s.Metadata["hub_removed_at"]); err != nil || time.Since(at) > time.Minute {
		t.Fatalf("hub_removed_at = %q (%v): want the daemon's time", s.Metadata["hub_removed_at"], err)
	}
	// Resumed: attached again and given a prompt, it is listed again.
	if err := e.c.Do(ctx, "session.detach", map[string]any{"session_id": e.sid}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionAttach(ctx, e.sid, "controller"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	e.submit("after resume")
	e.waitIdle()
	if removed() {
		t.Fatal("still removed after a newer turn")
	}
}
