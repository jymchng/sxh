package client_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// waitTurn polls turn.get until the turn is terminal.
func waitTurn(t *testing.T, c *client.Client, sid, turnID string) *client.Turn {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		tr, err := c.TurnGet(ctx, sid, turnID)
		if err == nil {
			switch tr.Status {
			case "COMPLETED", "FAILED", "CANCELLED", "INTERRUPTED":
				return tr
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("turn %s did not finish", turnID)
	return nil
}

// collector drains a SessionStream in the background.
type collector struct {
	ch chan client.Envelope
}

func collect(s *client.SessionStream) *collector {
	c := &collector{ch: make(chan client.Envelope, 4096)}
	go func() {
		for env := range s.C {
			c.ch <- env
		}
		close(c.ch)
	}()
	return c
}

// until reads envelopes until pred matches one, returning everything
// read (including the match).
func (c *collector) until(t *testing.T, what string, pred func(client.Envelope) bool) []client.Envelope {
	t.Helper()
	var out []client.Envelope
	timeout := time.After(15 * time.Second)
	for {
		select {
		case env, ok := <-c.ch:
			if !ok {
				t.Fatalf("stream ended waiting for %s after %d events", what, len(out))
			}
			out = append(out, env)
			if pred(env) {
				return out
			}
		case <-timeout:
			var types []string
			for _, e := range out {
				types = append(types, fmt.Sprintf("%s#%d", e.Type, e.Sequence))
			}
			t.Fatalf("timed out waiting for %s; read %v", what, types)
		}
	}
}

func isType(typ string) func(client.Envelope) bool {
	return func(e client.Envelope) bool { return e.Type == typ }
}

func TestSessionStreamSurvivesDaemonRestart(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"one"}})

	admin := d.Client(t)
	sess, err := admin.SessionCreateWith(ctx, client.CreateOptions{Name: "r", WorkspacePath: filepath.Join(d.Dir, "ws")})
	if err != nil {
		t.Fatal(err)
	}
	opts := client.Options{ClientID: "tui-fixed", RequestTimeout: 10 * time.Second}
	// Redials wait for the gate, so turn 2 below commits while the
	// stream is disconnected.
	gate := make(chan struct{})
	dials := 0
	dial := func(ctx context.Context) (*client.Client, error) {
		if dials++; dials > 1 {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return client.UnixDialer(d.Socket, opts)(ctx)
	}
	s, err := client.OpenSessionStream(ctx, nil, client.SessionStreamOptions{
		SessionID: sess.ID, Role: "controller", Reconnect: true, Dial: dial,
		Backoff: client.Backoff{Initial: 10 * time.Millisecond, Max: 100 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	col := collect(s)

	// Turn 1 through the stream's own (controller) connection.
	var tr client.Turn
	if err := s.Do(ctx, "turn.submit", map[string]any{"session_id": sess.ID, "input": "first"}, &tr); err != nil {
		t.Fatal(err)
	}
	before := col.until(t, "turn 1 completed", isType(client.EventTurnCompleted))

	d.Restart(t)

	// While the stream waits to redial, a second client runs turn 2.
	other := d.Client(t)
	if _, err := other.Attach(ctx, sess.ID, "controller"); err != nil {
		t.Fatal(err)
	}
	tr2, err := other.TurnSubmitWith(ctx, sess.ID, "second", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, other, sess.ID, tr2.ID)
	latest, _, err := other.EventsLatest(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	close(gate)

	after := col.until(t, "backfill", isType(client.EventClientBackfilled))
	all := append(before, after...)

	// Synthetic events in order: disconnected, reconnected, backfilled.
	var synth []string
	for _, e := range all {
		if e.Sequence == 0 && len(e.Type) > 7 && e.Type[:7] == "client." {
			synth = append(synth, e.Type)
		}
	}
	if len(synth) != 3 || synth[0] != client.EventClientDisconnected || synth[1] != client.EventClientReconnected ||
		synth[2] != client.EventClientBackfilled {
		t.Fatalf("synthetic events = %v", synth)
	}
	var bf client.ClientEvent
	if err := client.DecodePayload(after[len(after)-1], &bf); err != nil {
		t.Fatal(err)
	}
	if bf.To < latest || bf.Count <= 0 {
		t.Fatalf("backfilled = %+v (latest %d)", bf, latest)
	}

	// No lost or duplicated durable events: the stream delivered exactly
	// the store's sequence 1..latest.
	var seqs []int64
	for _, e := range all {
		if e.Sequence > 0 {
			seqs = append(seqs, e.Sequence)
		}
	}
	for i, seq := range seqs {
		if seq != int64(i+1) {
			t.Fatalf("durable sequences %v: index %d is %d", seqs, i, seq)
		}
	}
	if int64(len(seqs)) < latest {
		t.Fatalf("delivered %d durable events, store has %d", len(seqs), latest)
	}
	page, err := other.EventsReplay(ctx, sess.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range page.Events[:len(seqs)] {
		if e.Sequence != seqs[i] {
			t.Fatalf("store event %d has sequence %d, stream %d", i, e.Sequence, seqs[i])
		}
	}

	// The stream re-attached as controller with the same client id and
	// keeps working: it can submit on the new connection.
	if s.Reconnects() != 1 {
		t.Fatalf("reconnects = %d", s.Reconnects())
	}
	var tr3 client.Turn
	if err := s.Do(ctx, "turn.submit", map[string]any{"session_id": sess.ID, "input": "third"}, &tr3); err != nil {
		t.Fatalf("submit after reconnect: %v", err)
	}
	col.until(t, "turn 3 completed", func(e client.Envelope) bool {
		if e.Type != client.EventTurnCompleted {
			return false
		}
		var te client.TurnEvent
		_ = client.DecodePayload(e, &te)
		return te.TurnID == tr3.ID
	})
}

func TestTypedDecodingOfRealTraffic(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Match: "go", Steps: []fake.ScriptStep{
		{Reasoning: []string{"thinking"}, ToolCalls: []fake.ToolCall{{Name: "list_directory", Args: json.RawMessage(`{"path":"."}`)}},
			Usage: &fake.UsageSpec{Input: 10, Output: 2}},
		{Text: []string{"done"}, Usage: &fake.UsageSpec{Input: 12, Output: 3}},
	}}}})
	c := d.Client(t)
	sess, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "typed", WorkspacePath: filepath.Join(d.Dir, "ws")})
	if err != nil {
		t.Fatal(err)
	}
	if att, err := c.Attach(ctx, sess.ID, "controller"); err != nil || att.Role != "controller" || att.ClientID != c.ClientID() {
		t.Fatalf("attach = %+v (%v)", att, err)
	}
	st, err := c.Subscribe(ctx, sess.ID, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Unsubscribe()
	tr, err := c.TurnSubmitWith(ctx, sess.ID, "go", client.SubmitOptions{Effort: client.EffortHigh})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Metadata["effort"] != "high" {
		t.Fatalf("turn metadata = %v", tr.Metadata)
	}

	seen := map[string]bool{}
	nctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for !seen[client.EventTurnCompleted] {
		env, ok := st.Next(nctx)
		if !ok {
			t.Fatalf("stream ended: %v (seen %v)", st.Err(), seen)
		}
		v, err := client.DecodeEvent(env)
		if err != nil {
			t.Fatalf("decode %s: %v", env.Type, err)
		}
		seen[env.Type] = true
		switch p := v.(type) {
		case *client.TurnEvent:
			if p.TurnID != tr.ID {
				t.Fatalf("%s turn = %q", env.Type, p.TurnID)
			}
		case *client.UsageRecordedEvent:
			if p.Model != "sxh-fake-1" || p.InputTokens == 0 || p.SessionTotals.Requests == 0 || p.Priced {
				t.Fatalf("usage = %+v", p)
			}
		case *client.DeltaEvent:
			if p.ItemID == "" || p.Delta == "" {
				t.Fatalf("%s = %+v", env.Type, p)
			}
		case *client.ToolExecutionEvent:
			if p.Tool != "list_directory" || p.CallID == "" {
				t.Fatalf("%s = %+v", env.Type, p)
			}
		case *client.MessageCreatedEvent:
			if p.ItemID == "" || p.Type == "" {
				t.Fatalf("message.created = %+v", p)
			}
		case *client.AgentEvent:
			if env.Type == client.EventAgentStarted && (p.Provider != "fake" || p.Model != "sxh-fake-1") {
				t.Fatalf("agent.started = %+v", p)
			}
		}
	}
	for _, want := range []string{
		client.EventTurnStarted, client.EventMessageCreated, client.EventAgentThinking, client.EventMessageDelta,
		client.EventToolExecutionStarted, client.EventToolExecutionCompleted, client.EventUsageRecorded,
		client.EventAgentStarted, client.EventAgentCompleted,
	} {
		if !seen[want] {
			t.Fatalf("never saw %s (seen %v)", want, seen)
		}
	}

	// Typed helpers over the same session.
	caps, err := c.Capabilities(ctx)
	if err != nil || !caps.Has("usage") || !caps.HasMethod("model.list") || len(caps.EffortLevels) == 0 {
		t.Fatalf("capabilities = %+v (%v)", caps, err)
	}
	if h, err := c.RuntimeHealth(ctx); err != nil || h.Status == "" {
		t.Fatalf("health = %+v (%v)", h, err)
	}
	if rs, err := c.RuntimeStatus(ctx); err != nil || len(rs.Providers) == 0 {
		t.Fatalf("status = %+v (%v)", rs, err)
	}
	turns, err := c.TurnList(ctx, sess.ID, 10)
	if err != nil || len(turns) != 1 || turns[0].Status != "COMPLETED" {
		t.Fatalf("turns = %+v (%v)", turns, err)
	}
	items, err := c.ConversationHistory(ctx, sess.ID)
	if err != nil || len(items) < 4 {
		t.Fatalf("history = %d (%v)", len(items), err)
	}
	if it, err := c.ConversationGet(ctx, items[0].ID); err != nil || it.Type != "user_message" {
		t.Fatalf("item = %+v (%v)", it, err)
	}
	if page, err := c.ConversationList(ctx, sess.ID, items[0].Seq, 2); err != nil || len(page) != 2 {
		t.Fatalf("conversation.list = %d (%v)", len(page), err)
	}
	page, err := c.EventsReplay(ctx, sess.ID, 0, 0, client.EventUsageRecorded)
	if err != nil || len(page.Events) != 2 || page.Cursor != page.Events[1].Sequence {
		t.Fatalf("replay = %+v (%v)", page, err)
	}
	if tools, err := c.ToolsList(ctx); err != nil || len(tools) == 0 || tools[0].Name == "" {
		t.Fatalf("tools = %v (%v)", tools, err)
	}
	if ws, err := c.WorkerList(ctx); err != nil || ws == nil {
		t.Fatalf("workers = %v (%v)", ws, err)
	}
	if _, err := c.PermissionList(ctx, sess.ID, ""); err != nil {
		t.Fatalf("approvals: %v", err)
	}
}

func TestRequestTimeoutBoundsCalls(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	c := d.Client(t, client.Options{RequestTimeout: time.Nanosecond})
	err := c.Do(context.Background(), "runtime.health", map[string]any{}, nil)
	if err != context.DeadlineExceeded {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	// An explicit context deadline wins over the default.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.RuntimeHealth(ctx); err != nil {
		t.Fatalf("explicit deadline: %v", err)
	}
}
