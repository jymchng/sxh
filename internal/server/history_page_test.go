package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// pagedSession is a session with a history of turns, items and
// approvals: turns with three items each, some turns without items
// (between the items of others), approvals of some turns (one still
// pending, far back) and one approval of no turn.
func pagedSession(t *testing.T, turns int) (*daemontest.Daemon, *client.Client, string) {
	t.Helper()
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := c.SessionCreate(ctx, "paged", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := s["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	db := d.App.DB().SQL()
	approval := func(turnID string, st permission.State) {
		now := time.Now().UTC()
		a := &permission.Request{ID: domain.NewApprovalID(), SessionID: sid, TurnID: turnID, Tool: "Bash",
			Operation: "execute", State: st, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
			Input: json.RawMessage(`{"command":"ls"}`), Summary: "ls"}
		if err := (sqlite.ApprovalRepo{}).InsertTx(ctx, db, a); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < turns; i++ {
		tr := turn.New(sid, fmt.Sprintf("task %d", i))
		tr.Status = turn.Completed
		if err := (sqlite.TurnRepo{}).InsertTx(ctx, db, tr); err != nil {
			t.Fatal(err)
		}
		if i%5 == 3 {
			continue // a turn that left no item
		}
		for k, typ := range []conversation.ItemType{"user_message", "assistant_message", "assistant_message"} {
			raw, _ := json.Marshal(map[string]any{"text": fmt.Sprintf("turn %d item %d", i, k)})
			it, err := conversation.New(sid, tr.ID, typ, raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.App.Events().CommitMessage(ctx, sid, tr.ID, it); err != nil {
				t.Fatal(err)
			}
		}
		switch {
		case i == 2:
			approval(tr.ID, permission.Pending)
		case i%4 == 1:
			approval(tr.ID, permission.Approved)
		}
	}
	approval("", permission.Denied)
	return d, c, sid
}

// rawList answers a list method and returns the named member's
// elements, raw.
func rawList(t *testing.T, c *client.Client, method string, params map[string]any, member string) []json.RawMessage {
	t.Helper()
	var out map[string]json.RawMessage
	if err := c.Do(context.Background(), method, params, &out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	var list []json.RawMessage
	if err := json.Unmarshal(out[member], &list); err != nil {
		t.Fatalf("%s %s: %v", method, member, err)
	}
	return list
}

func ids(t *testing.T, list []json.RawMessage) []string {
	t.Helper()
	out := make([]string, 0, len(list))
	for _, raw := range list {
		var v struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v.ID)
	}
	return out
}

func strs(list []json.RawMessage) []string {
	out := make([]string, len(list))
	for i, r := range list {
		out[i] = string(r)
	}
	return out
}

// snapshotOf answers session.snapshot with the given params.
func snapshotOf(t *testing.T, c *client.Client, params map[string]any) map[string]json.RawMessage {
	t.Helper()
	var out map[string]json.RawMessage
	if err := c.Do(context.Background(), "session.snapshot", params, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// PERF-WIRE-16 / PERF-HIST-01: session.snapshot {tail_items} is the
// attach call. Without tail_items the answer is the older one; with
// tail_items -1 it holds what conversation.history, turn.list,
// permission.list and session.get answer; with N its items are the last
// N of the history, and the turns and approvals they need.
func TestSnapshotTail(t *testing.T) {
	_, c, sid := pagedSession(t, 40)
	ctx := context.Background()
	caps, err := c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"session_snapshot_tail", "conversation_list_before"} {
		if !slices.Contains(caps.Features, f) {
			t.Errorf("feature %s is not advertised", f)
		}
	}
	history := rawList(t, c, "conversation.history", map[string]any{"session_id": sid}, "items")
	turns := rawList(t, c, "turn.list", map[string]any{"session_id": sid}, "turns")
	approvals := rawList(t, c, "permission.list", map[string]any{"session_id": sid}, "approvals")
	if len(history) != 32*3 || len(turns) != 40 || len(approvals) != 1+8+1 {
		t.Fatalf("seeded %d items, %d turns, %d approvals", len(history), len(turns), len(approvals))
	}

	// An older client: the answer has none of the new members.
	old := snapshotOf(t, c, map[string]any{"session_id": sid})
	for _, k := range []string{"items", "items_total", "turns", "approvals", "has_more", "first_seq"} {
		if _, ok := old[k]; ok {
			t.Errorf("session.snapshot without tail_items answers %s", k)
		}
	}
	var oldSess map[string]any
	_ = json.Unmarshal(old["session"], &oldSess)
	if _, ok := oldSess["socket_path"]; ok {
		t.Error("session.snapshot without tail_items changed its session member")
	}

	// The whole history: the records of the older attach calls.
	all := snapshotOf(t, c, map[string]any{"session_id": sid, "tail_items": -1})
	member := func(m map[string]json.RawMessage, k string) []json.RawMessage {
		var list []json.RawMessage
		if err := json.Unmarshal(m[k], &list); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		return list
	}
	if got := member(all, "items"); !reflect.DeepEqual(strs(got), strs(history)) {
		t.Errorf("tail_items -1: items differ from conversation.history (%d vs %d)", len(got), len(history))
	}
	if got := member(all, "turns"); !reflect.DeepEqual(strs(got), strs(turns)) {
		t.Errorf("tail_items -1: turns differ from turn.list")
	}
	if got := member(all, "approvals"); !reflect.DeepEqual(strs(got), strs(approvals)) {
		t.Errorf("tail_items -1: approvals differ from permission.list")
	}
	var sess json.RawMessage
	if err := c.Do(ctx, "session.get", map[string]any{"session_id": sid}, &sess); err != nil {
		t.Fatal(err)
	}
	if string(all["session"]) != string(sess) {
		t.Errorf("tail_items -1: session %s, session.get %s", all["session"], sess)
	}
	if string(all["items_total"]) != "96" || string(all["has_more"]) != "false" {
		t.Errorf("tail_items -1: items_total %s, has_more %s", all["items_total"], all["has_more"])
	}

	// A tail: the last N items, the turns they name and the turns of
	// their time, the approvals of those turns, the pending ones and
	// those of no turn.
	for _, n := range []int{1, 7, 30, 96, 500} {
		tail := snapshotOf(t, c, map[string]any{"session_id": sid, "tail_items": n})
		items := member(tail, "items")
		want := history[max(0, len(history)-n):]
		if !reflect.DeepEqual(strs(items), strs(want)) {
			t.Fatalf("tail_items %d: items are not the tail of the history (%d items)", n, len(items))
		}
		var first struct {
			Seq int64 `json:"seq"`
		}
		_ = json.Unmarshal(items[0], &first)
		if string(tail["first_seq"]) != fmt.Sprint(first.Seq) || string(tail["items_total"]) != "96" {
			t.Errorf("tail_items %d: first_seq %s (first item %d), items_total %s", n, tail["first_seq"], first.Seq, tail["items_total"])
		}
		if more := n < len(history); string(tail["has_more"]) != fmt.Sprint(more) {
			t.Errorf("tail_items %d: has_more %s", n, tail["has_more"])
		}
		tt := ids(t, member(tail, "turns"))
		for _, it := range items {
			var v struct {
				TurnID string `json:"turn_id"`
			}
			_ = json.Unmarshal(it, &v)
			if !slices.Contains(tt, v.TurnID) {
				t.Errorf("tail_items %d: the turn %s of a tail item is missing", n, v.TurnID)
			}
		}
		for _, a := range member(tail, "approvals") {
			var v struct {
				TurnID string `json:"turn_id"`
				State  string `json:"state"`
			}
			_ = json.Unmarshal(a, &v)
			if v.TurnID != "" && v.State != "PENDING" && !slices.Contains(tt, v.TurnID) {
				t.Errorf("tail_items %d: an approval of turn %s, which the tail does not hold", n, v.TurnID)
			}
		}
		pending := 0
		for _, a := range member(tail, "approvals") {
			var v struct {
				State string `json:"state"`
			}
			_ = json.Unmarshal(a, &v)
			if v.State == "PENDING" {
				pending++
			}
		}
		if pending != 1 {
			t.Errorf("tail_items %d: %d pending approvals, want 1", n, pending)
		}
	}
}

// PERF-HIST-02: conversation.list {before_seq} pages backwards from a
// snapshot's tail; the pages and the tail together are the whole
// history, and hold every turn and approval of the session.
func TestConversationListBefore(t *testing.T) {
	_, c, sid := pagedSession(t, 40)
	ctx := context.Background()
	history := rawList(t, c, "conversation.history", map[string]any{"session_id": sid}, "items")
	turns := ids(t, rawList(t, c, "turn.list", map[string]any{"session_id": sid}, "turns"))
	approvals := ids(t, rawList(t, c, "permission.list", map[string]any{"session_id": sid}, "approvals"))

	// An older client's conversation.list is unchanged.
	var plain map[string]json.RawMessage
	if err := c.Do(ctx, "conversation.list", map[string]any{"session_id": sid, "after_seq": 0, "limit": 5}, &plain); err != nil {
		t.Fatal(err)
	}
	if len(plain) != 1 || plain["items"] == nil {
		t.Errorf("conversation.list without before_seq answers %v", keysOf(plain))
	}

	for _, size := range []int{1, 10, 25, 200} {
		snap, err := c.SessionSnapshotTail(ctx, sid, size)
		if err != nil {
			t.Fatal(err)
		}
		if !snap.Tail || snap.ItemsTotal != 96 {
			t.Fatalf("SessionSnapshotTail: tail %v, items_total %d", snap.Tail, snap.ItemsTotal)
		}
		items := snap.Items
		gotTurns, gotApprovals := map[string]bool{}, map[string]bool{}
		for _, tr := range snap.Turns {
			gotTurns[tr.ID] = true
		}
		for _, a := range snap.Approvals {
			gotApprovals[a.ID] = true
		}
		more, before, pages := snap.HasMore, snap.FirstSeq, 0
		for more {
			page, err := c.ConversationBefore(ctx, sid, before, size)
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Items) == 0 || len(page.Items) > size {
				t.Fatalf("page of %d: %d items", size, len(page.Items))
			}
			items = append(slices.Clone(page.Items), items...)
			for _, tr := range page.Turns {
				gotTurns[tr.ID] = true
			}
			for _, a := range page.Approvals {
				gotApprovals[a.ID] = true
			}
			more, before = page.HasMore, page.FirstSeq
			pages++
		}
		if len(items) != len(history) {
			t.Fatalf("pages of %d: %d items, the history has %d", size, len(items), len(history))
		}
		for i := range items {
			raw, _ := json.Marshal(items[i])
			var a, b any
			_ = json.Unmarshal(raw, &a)
			_ = json.Unmarshal(history[i], &b)
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("pages of %d: item %d is %s, the history has %s", size, i, raw, history[i])
			}
		}
		if g := sortedKeys(gotTurns); !reflect.DeepEqual(g, sorted(turns)) {
			t.Errorf("pages of %d: %d turns, turn.list has %d", size, len(g), len(turns))
		}
		if g := sortedKeys(gotApprovals); !reflect.DeepEqual(g, sorted(approvals)) {
			t.Errorf("pages of %d: %d approvals, permission.list has %d", size, len(g), len(approvals))
		}
		t.Logf("pages of %d: tail + %d pages", size, pages)
	}
	if _, err := c.ConversationBefore(ctx, sid, 0, 10); err != nil {
		t.Fatal(err)
	}
	var bad map[string]any
	if err := c.Do(ctx, "conversation.list", map[string]any{"session_id": sid, "after_seq": 3, "before_seq": 9}, &bad); err == nil {
		t.Error("after_seq with before_seq was accepted")
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sorted(s []string) []string {
	out := slices.Clone(s)
	sort.Strings(out)
	return out
}
