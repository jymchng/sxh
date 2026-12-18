package agents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// HUB-03: a running turn without progress for agents.stall_after_seconds
// is marked stalled in session.overview and records session.stalled;
// progress records session.unstalled and clears the flag.
func TestStalledRunningTurn(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.StallAfterSeconds = 2 })
	if err := os.WriteFile(filepath.Join(h.ws, "notes.txt"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	readArgs, _ := json.Marshal(map[string]any{"path": "notes.txt"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "work", Match: "^work$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: readArgs}}, Hold: "stall-1"},
			{Text: []string{"done"}, Hold: "stall-2"},
		}},
	}})
	sid := h.session("slow", "controller")
	tid := h.submit(sid, "work")
	if err := h.d.Fake().WaitHeld(h.ctx, "stall-1"); err != nil {
		t.Fatal(err)
	}
	entry := func() client.OverviewEntry {
		ov, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{WorkspacePath: h.ws})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ov.Sessions {
			if e.SessionID == sid {
				return e
			}
		}
		t.Fatal("session missing from the overview")
		return client.OverviewEntry{}
	}
	if e := entry(); e.Stalled {
		t.Fatalf("stalled at once: %+v", e)
	}
	h.eventually("session.stalled", func() bool { return len(h.events(sid, "session.stalled")) == 1 })
	e := entry()
	if !e.Stalled || e.StalledSince == nil || e.Status != "running" {
		t.Fatalf("overview after the stall: %+v", e)
	}
	p := payload(h.events(sid, "session.stalled")[0])
	if p["turn_id"] != tid || p["since"] == nil || p["stalled_ms"].(float64) < 2000 {
		t.Fatalf("session.stalled payload %v", p)
	}
	// A stall event is not activity: last_activity_at does not move.
	if e.LastActivityAt.After(*e.StalledSince) {
		t.Fatalf("last_activity_at %v after the stall's last progress %v", e.LastActivityAt, *e.StalledSince)
	}

	// Progress (the tool call and its result) clears the stall; the next
	// model call is held again and stalls a second time.
	h.d.Fake().Release("stall-1")
	if err := h.d.Fake().WaitHeld(h.ctx, "stall-2"); err != nil {
		t.Fatal(err)
	}
	h.eventually("session.unstalled", func() bool { return len(h.events(sid, "session.unstalled")) == 1 })
	h.eventually("second stall", func() bool { return len(h.events(sid, "session.stalled")) == 2 })
	h.d.Fake().Release("stall-2")
	h.waitTurn(sid, tid, "COMPLETED")
	if e := entry(); e.Stalled || e.StalledSince != nil {
		t.Fatalf("finished turn still stalled: %+v", e)
	}
	// The turn's end records no session.unstalled. A second one may come
	// from the final text's progress when the check loop runs before the
	// turn ends (a slow machine, go test -race), never after the end.
	un := h.events(sid, "session.unstalled")
	ends := h.events(sid, "turn.completed")
	if len(un) > 2 || len(ends) != 1 || un[len(un)-1].Sequence > ends[0].Sequence {
		t.Fatalf("turn end recorded session.unstalled (%d)", len(un))
	}
	if caps, err := h.c.Capabilities(h.ctx); err != nil || !caps.Has("session_stall") {
		t.Fatalf("runtime.capabilities lacks session_stall (%v)", err)
	}
}
