package agents_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// session.overview: one entry per session with hub status, needs-input,
// usage only when recorded, workspace filter and archived handling.
func TestOverviewContents(t *testing.T) {
	h := start(t)
	shell, _ := json.Marshal(map[string]any{"command": "echo hi"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "run", Match: "^run$", Steps: []fake.ScriptStep{{Text: []string{"x"}, Hold: "ov-hold", Usage: &fake.UsageSpec{Input: 3, Output: 1}}}},
		{Name: "ask", Match: "^ask$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "s1", Name: "execute_shell", Args: shell}), text("ok")}},
		{Name: "fail", Match: "^fail$", Steps: []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "bad_request", Message: "boom"}}}},
		{Name: "done", Match: "^done$", Steps: []fake.ScriptStep{{Text: []string{"fine"}, Usage: &fake.UsageSpec{Input: 7, Output: 2}}}},
	}})
	idle := h.session("idle", "approver")
	running := h.session("running", "approver")
	asking := h.session("asking", "approver")
	failed := h.session("failed", "approver")
	done := h.session("done", "approver")
	archived := h.session("archived", "approver")
	otherWS := filepath.Join(h.d.Dir, "other")
	if err := os.MkdirAll(otherWS, 0o755); err != nil {
		t.Fatal(err)
	}
	created, err := h.c.SessionCreate(h.ctx, "elsewhere", otherWS, "")
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := created["id"].(string)

	h.waitTurn(done, h.submit(done, "done"), "COMPLETED")
	h.waitTurn(failed, h.submit(failed, "fail"), "FAILED")
	h.waitTurn(asking, h.submit(asking, "ask"), "WAITING_FOR_APPROVAL")
	rt := h.submit(running, "run")
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "ov-hold"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.d.App.SessionArchive(h.ctx, archived); err != nil {
		t.Fatal(err)
	}

	ov, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{WorkspacePath: h.ws})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]client.OverviewEntry{}
	for _, e := range ov.Sessions {
		byID[e.SessionID] = e
	}
	if _, ok := byID[elsewhere]; ok {
		t.Fatal("workspace filter ignored")
	}
	if _, ok := byID[archived]; ok {
		t.Fatal("archived session listed without include_archived")
	}
	check := func(id, status string, needs bool) client.OverviewEntry {
		t.Helper()
		e, ok := byID[id]
		if !ok {
			t.Fatalf("session %s missing", id)
		}
		if e.Status != status || e.NeedsInput != needs || e.Kind != "primary" || e.RootSessionID != id || e.Depth != 0 {
			t.Fatalf("entry %s: %+v", id, e)
		}
		return e
	}
	if e := check(idle, "idle", false); e.Usage != nil || e.TurnID != "" || e.AttachedClients != 1 {
		t.Fatalf("idle entry %+v", e)
	}
	// attached_clients counts distinct clients attached now (HUB-05).
	other := h.d.Client(t, client.Options{ClientID: "second"})
	if _, err := other.SessionAttach(h.ctx, idle, "observer"); err != nil {
		t.Fatal(err)
	}
	if ov2, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{WorkspacePath: h.ws}); err != nil {
		t.Fatal(err)
	} else {
		for _, e := range ov2.Sessions {
			if e.SessionID == idle && e.AttachedClients != 2 {
				t.Fatalf("two clients attached, overview says %d", e.AttachedClients)
			}
		}
	}
	// A dropped connection keeps its attachment (to resume) but is not
	// counted as attached now.
	_ = other.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		ov3, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{WorkspacePath: h.ws})
		if err != nil {
			t.Fatal(err)
		}
		n := -1
		for _, e := range ov3.Sessions {
			if e.SessionID == idle {
				n = e.AttachedClients
			}
		}
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the second client left, attached_clients = %d", n)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if e := check(asking, "needs_input", true); e.PendingApprovals != 1 || e.TurnStatus != "WAITING_FOR_APPROVAL" {
		t.Fatalf("asking entry %+v", e)
	}
	check(failed, "failed", false)
	if e := check(done, "idle", false); e.Usage == nil || e.Usage.InputTokens != 7 || e.Usage.ModelCalls != 1 {
		t.Fatalf("done usage %+v", e.Usage)
	}
	if e := check(running, "running", false); e.Activity == "" || e.TurnID != rt {
		t.Fatalf("running entry %+v", e)
	}
	all, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, e := range all.Sessions {
		seen[e.SessionID] = e.Status
	}
	if seen[archived] != "archived" || seen[elsewhere] != "idle" {
		t.Fatalf("include_archived: %v", seen)
	}
	h.d.Fake().Release("ov-hold")
	h.waitTurn(running, rt, "COMPLETED")
}

// HUB-22, feature session_name_source: the name given at creation has no
// name_source; session.update with a name records "user", a later
// metadata-only update (a stale copy without the key) keeps it, and the
// overview entry carries it.
func TestOverviewNameSource(t *testing.T) {
	h := start(t)
	id := h.session("derived", "approver")
	source := func() string {
		t.Helper()
		ov, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{WorkspacePath: h.ws})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ov.Sessions {
			if e.SessionID == id {
				return e.NameSource
			}
		}
		t.Fatalf("session %s missing", id)
		return ""
	}
	if got := source(); got != "" {
		t.Fatalf("name given at creation: name_source %q", got)
	}
	if err := h.c.Do(h.ctx, "session.update", map[string]any{"session_id": id, "name": "mine"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := source(); got != "user" {
		t.Fatalf("after a rename: name_source %q", got)
	}
	if err := h.c.Do(h.ctx, "session.update", map[string]any{"session_id": id, "metadata": map[string]string{"color": "red"}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := source(); got != "user" {
		t.Fatalf("after a metadata update: name_source %q", got)
	}
	var caps struct {
		Features []string `json:"features"`
	}
	if err := h.c.Do(h.ctx, "runtime.capabilities", map[string]any{}, &caps); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(caps.Features, "session_name_source") {
		t.Fatalf("feature not advertised: %v", caps.Features)
	}
}

// events.subscribe_all delivers lifecycle events of several sessions on
// one subscription, never conversation content, and honours kinds.
func TestSubscribeAllReceivesEventsOfTwoSessions(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "any", Match: ".", Steps: []fake.ScriptStep{text("hi")}, Then: "repeat_last"},
	}})
	feed, err := h.c.SubscribeAll(h.ctx, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()
	turnsOnly, err := h.c.SubscribeAll(h.ctx, []string{"turn.*"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer turnsOnly.Close()
	if _, err := h.c.SubscribeAll(h.ctx, []string{"message.delta"}, 0); err == nil {
		t.Fatal("ephemeral kind accepted")
	}
	if _, err := h.c.SubscribeAll(h.ctx, []string{"message.created"}, 0); err == nil {
		t.Fatal("conversation content accepted")
	}

	a := h.session("a", "controller")
	b := h.session("b", "controller")
	ta, tb := h.submit(a, "one"), h.submit(b, "two")
	h.waitTurn(a, ta, "COMPLETED")
	h.waitTurn(b, tb, "COMPLETED")

	completed := map[string]bool{}
	created := 0
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	for len(completed) < 2 || created < 2 {
		env, ok := feed.Next(ctx)
		if !ok {
			t.Fatalf("feed ended: %v (completed %v, created %d)", feed.Err(), completed, created)
		}
		if strings.HasPrefix(env.Type, "message.") && env.Type != "message.received" && env.Type != "message.delivered" {
			t.Fatalf("conversation event on the global feed: %s", env.Type)
		}
		switch env.Type {
		case "turn.completed":
			completed[env.SessionID] = true
		case "session.created":
			created++
		}
	}
	if !completed[a] || !completed[b] {
		t.Fatalf("completed %v", completed)
	}
	// The turn.* subscription sees only turn events, in per-session order.
	last := map[string]int64{}
	got := 0
	for got < 4 {
		env, ok := turnsOnly.Next(ctx)
		if !ok {
			t.Fatalf("turn feed ended: %v", turnsOnly.Err())
		}
		if !strings.HasPrefix(env.Type, "turn.") {
			t.Fatalf("turn.* delivered %s", env.Type)
		}
		if env.Sequence <= last[env.SessionID] {
			t.Fatalf("out of order for %s: %d after %d", env.SessionID, env.Sequence, last[env.SessionID])
		}
		last[env.SessionID] = env.Sequence
		got++
	}
	feed.Close()
	select {
	case <-feed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("closed feed did not end")
	}
	if feed.Err() != nil {
		t.Fatalf("Close set an error: %v", feed.Err())
	}
}
