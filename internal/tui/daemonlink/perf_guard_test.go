package daemonlink

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// floodChunks is the size of the flood of PERF-GUARD-04.
const floodChunks = 4000

// floodMaxLostPercent bounds the streamed text a reader that does not
// read during a 4,000-chunk flood loses (PERF-GUARD-04). The ephemeral
// queue of a connection holds server.EphemeralQueueFrames frames (1,024
// since PERF-WIRE-05, 256 before: about 82 % lost); everything past the
// queue and the socket buffers is dropped. Phase 2 (PERF-WIRE-13,
// lossless merged deltas) tightens this to 0.
const floodMaxLostPercent = 75

// TestFloodTextLossBound (PERF-GUARD-04): a 4,000-chunk flood streamed
// to a reader that only reads once the turn is over. Every frame the
// connection queued reaches it; the rest is the text lost. The TUI's
// own link, reading all along, is measured too (logged).
func TestFloodTextLossBound(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := c.SessionCreate(ctx, "flood", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := s["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}

	// The stalled reader: attach and subscribe, read both answers, then
	// stop reading.
	conn, err := net.Dial("unix", d.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for i, req := range []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "session.attach", "params": map[string]any{"session_id": sid, "client_id": "stalled", "role": "observer"}},
		{"jsonrpc": "2.0", "id": 2, "method": "events.subscribe", "params": map[string]any{"session_id": sid, "cursor": 0, "buffer": 1 << 16}},
	} {
		b, _ := json.Marshal(req)
		if _, err := conn.Write(append(b, '\n')); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	r := bufio.NewReaderSize(conn, 1<<20)
	for answered := 0; answered < 2; {
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			ID     *int            `json:"id"`
			Error  json.RawMessage `json:"error"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(line, &f)
		if f.ID != nil && f.Method == "" {
			if len(f.Error) > 0 {
				t.Fatalf("setup request failed: %s", line)
			}
			answered++
		}
	}

	// The TUI's link reads all along.
	link, err := Dial(ctx, Options{Socket: d.Socket, ClientID: "flood-tui"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = link.Close() }()
	snap, err := link.Attach(ctx, sid, RoleObserver)
	if err != nil {
		t.Fatal(err)
	}
	var tmu sync.Mutex
	var tuiText strings.Builder
	go func() {
		_ = link.Stream(ctx, sid, snap.Cursor, SenderFunc(func(m tea.Msg) {
			em, ok := m.(EventsMsg)
			if !ok {
				return
			}
			tmu.Lock()
			defer tmu.Unlock()
			for _, ev := range em.Events {
				if ev.Type == "message.delta" {
					var p struct{ Delta string }
					_ = json.Unmarshal(ev.Payload, &p)
					tuiText.WriteString(p.Delta)
				}
			}
		}))
	}()

	done := d.App.Bus().Subscribe(sid, subscription.Durable, 256)
	defer done.Unsubscribe()
	chunks := streamChunks(floodChunks)
	total := 0
	for _, ch := range chunks {
		total += len(ch)
	}
	d.Fake().SetSteps(fake.ScriptStep{Text: chunks})
	if _, err := c.TurnSubmit(ctx, sid, "flood", ""); err != nil {
		t.Fatal(err)
	}
	wctx, wcancel := context.WithTimeout(ctx, 3*time.Minute)
	defer wcancel()
	for {
		env, ok := done.Next(wctx)
		if !ok {
			t.Fatal("the flood turn did not complete")
		}
		if env.Type == "turn.completed" || env.Type == "turn.failed" {
			break
		}
	}

	// Read what the connection queued. Responses and durable frames go
	// first, so the read goes on past turn.completed until the
	// connection has been quiet for a while (that wait only ends the
	// read; the assertion counts frames, not time).
	deltas, text, completed := 0, 0, false
	for {
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		var f struct {
			Params struct {
				Envelope struct {
					Type    string          `json:"type"`
					Payload json.RawMessage `json:"payload"`
				} `json:"envelope"`
			} `json:"params"`
		}
		_ = json.Unmarshal(line, &f)
		switch f.Params.Envelope.Type {
		case "message.delta":
			var p struct{ Delta string }
			_ = json.Unmarshal(f.Params.Envelope.Payload, &p)
			deltas++
			text += len(p.Delta)
		case "turn.completed":
			completed = true
		}
	}
	if !completed {
		t.Fatal("the stalled reader never got turn.completed")
	}
	lost := 100 * (total - text) / total
	tmu.Lock()
	tui := tuiText.Len()
	tmu.Unlock()
	t.Logf("flood %d chunks (%d B): stalled reader got %d deltas, %d B (%d %% lost; queue %d frames); TUI link got %d B (%d %% lost)",
		floodChunks, total, deltas, text, lost, server.EphemeralQueueFrames, tui, 100*(total-tui)/total)
	if lost > floodMaxLostPercent {
		t.Fatalf("a stalled reader lost %d %% of the streamed text, bound %d %% (PERF-GUARD-04)", lost, floodMaxLostPercent)
	}
}

// TestStreamSendsBatchesWithoutHold (PERF-WIRE-03): a batch goes to the
// program as soon as the stream has nothing more queued, not after the
// coalescing window (here an hour).
func TestStreamSendsBatchesWithoutHold(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	link, err := Dial(ctx, Options{Socket: d.Socket, ClientID: "nohold", Coalesce: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = link.Close() }()
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "nohold", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := link.Attach(ctx, info.ID, RoleController)
	if err != nil {
		t.Fatal(err)
	}
	completed := make(chan string, 1)
	var once sync.Once
	var text strings.Builder
	var mu sync.Mutex
	go func() {
		_ = link.Stream(ctx, info.ID, snap.Cursor, SenderFunc(func(m tea.Msg) {
			em, ok := m.(EventsMsg)
			if !ok {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, ev := range em.Events {
				switch ev.Type {
				case "message.delta":
					var p struct{ Delta string }
					_ = json.Unmarshal(ev.Payload, &p)
					text.WriteString(p.Delta)
				case "turn.completed":
					once.Do(func() { completed <- text.String() })
				}
			}
		}))
	}()
	d.Fake().SetSteps(fake.ScriptStep{Text: []string{"one ", "two ", "three"}})
	if _, err := link.Submit(ctx, info.ID, "go", SubmitOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-completed:
		if got != "one two three" {
			t.Fatalf("streamed text %q", got)
		}
	case <-time.After(2 * time.Minute):
		t.Fatal("events were held back: turn.completed never reached the program")
	}
}
