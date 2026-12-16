package client_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// deltaSeen is what a consumer reads from a delta.
type deltaSeen struct {
	Type, TurnID, ItemID, Kind string
	Iteration, Attempt         int
}

// streamDeltas subscribes c and returns the deltas and their text per
// type once turn.completed and want bytes of text came (ephemeral and
// durable events travel apart: the last deltas may follow
// turn.completed).
func streamDeltas(t *testing.T, c *client.Client, sid string, want int, ready chan<- struct{}) (map[deltaSeen]bool, map[string]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := c.Subscribe(ctx, sid, 0, 4096)
	if err != nil {
		t.Error(err)
		close(ready)
		return nil, nil
	}
	defer s.Unsubscribe()
	close(ready)
	seen := map[deltaSeen]bool{}
	text := map[string]string{}
	completed := false
	for env := range s.C {
		switch env.Type {
		case "message.delta", "agent.thinking":
			var p struct {
				TurnID    string `json:"turn_id"`
				ItemID    string `json:"item_id"`
				Kind      string `json:"kind"`
				Delta     string `json:"delta"`
				Iteration int    `json:"iteration"`
				Attempt   int    `json:"attempt"`
			}
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				t.Error(err)
			}
			seen[deltaSeen{env.Type, p.TurnID, p.ItemID, p.Kind, p.Iteration, p.Attempt}] = true
			text[env.Type] += p.Delta
		case "turn.completed":
			completed = true
		}
		if completed && len(text["message.delta"]) >= want {
			return seen, text
		}
	}
	t.Error("the stream ended before turn.completed")
	return seen, text
}

// PERF-WIRE-14: a client with CompactDeltas reads the same deltas as one
// without (the SDK rebuilds them from the compact frames); a raw
// connection gets compact frames only when it asks for them.
func TestCompactDeltasDecodeAsFullEvents(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	admin := d.Client(t)
	sess, err := admin.SessionCreateWith(ctx, client.CreateOptions{Name: "compact", WorkspacePath: filepath.Join(d.Dir, "ws")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SessionAttach(ctx, sess.ID, "controller"); err != nil {
		t.Fatal(err)
	}
	full := d.Client(t, client.Options{ClientID: "full"})
	compact := d.Client(t, client.Options{ClientID: "compact", CompactDeltas: true})
	for _, c := range []*client.Client{full, compact} {
		if _, err := c.SessionAttach(ctx, sess.ID, "observer"); err != nil {
			t.Fatal(err)
		}
	}
	// Two raw readers: one asks for compact frames, one does not.
	raw := func(accept bool) (*bufio.Reader, net.Conn) {
		conn, err := net.Dial("unix", d.Socket)
		if err != nil {
			t.Fatal(err)
		}
		params := map[string]any{"session_id": sess.ID, "client_id": fmt.Sprintf("raw-%v", accept), "role": "observer"}
		if accept {
			params["accept"] = []string{"compact_delta"}
		}
		r := bufio.NewReaderSize(conn, 1<<20)
		for i, req := range []map[string]any{
			{"jsonrpc": "2.0", "id": 1, "method": "session.attach", "params": params},
			{"jsonrpc": "2.0", "id": 2, "method": "events.subscribe", "params": map[string]any{"session_id": sess.ID, "cursor": 0, "buffer": 4096}},
		} {
			b, _ := json.Marshal(req)
			if _, err := conn.Write(append(b, '\n')); err != nil {
				t.Fatal(err)
			}
			if _, err := r.ReadBytes('\n'); err != nil {
				t.Fatalf("request %d: %v", i, err)
			}
		}
		return r, conn
	}
	rawCompact, c1 := raw(true)
	defer c1.Close()
	rawFull, c2 := raw(false)
	defer c2.Close()
	countD := func(r *bufio.Reader, conn net.Conn, out chan<- [2]int) {
		dFrames, deltas, completed := 0, 0, false
		for {
			wait := time.Minute
			if completed {
				wait = 3 * time.Second // the last deltas may follow turn.completed
			}
			_ = conn.SetReadDeadline(time.Now().Add(wait))
			line, err := r.ReadBytes('\n')
			if err != nil {
				break
			}
			if strings.HasPrefix(string(line), `{"jsonrpc":"2.0","method":"d","params":[`) {
				dFrames++
			} else if strings.Contains(string(line), `"type":"message.delta"`) {
				deltas++
			}
			if strings.Contains(string(line), `"type":"turn.completed"`) {
				completed = true
			}
		}
		out <- [2]int{dFrames, deltas}
	}
	cc, cf := make(chan [2]int, 1), make(chan [2]int, 1)
	go countD(rawCompact, c1, cc)
	go countD(rawFull, c2, cf)

	type result struct {
		seen map[deltaSeen]bool
		text map[string]string
	}
	rf, rc := make(chan result, 1), make(chan result, 1)
	readyF, readyC := make(chan struct{}), make(chan struct{})
	var chunks []string
	for i := 0; i < 300; i++ {
		chunks = append(chunks, fmt.Sprintf("tok%d <&> é ", i))
	}
	wantLen := len(strings.Join(chunks, ""))
	go func() { s, x := streamDeltas(t, full, sess.ID, wantLen, readyF); rf <- result{s, x} }()
	go func() { s, x := streamDeltas(t, compact, sess.ID, wantLen, readyC); rc <- result{s, x} }()
	<-readyF
	<-readyC

	d.Fake().SetSteps(fake.ScriptStep{Reasoning: []string{"think ", "more"}, Text: chunks})
	if _, err := admin.TurnSubmit(ctx, sess.ID, "go", ""); err != nil {
		t.Fatal(err)
	}
	f, c := <-rf, <-rc
	if want := strings.Join(chunks, ""); f.text["message.delta"] != want || c.text["message.delta"] != want {
		t.Fatalf("streamed text: full %d B, compact %d B, want %d B", len(f.text["message.delta"]), len(c.text["message.delta"]), len(want))
	}
	if f.text["agent.thinking"] != "think more" || c.text["agent.thinking"] != "think more" {
		t.Errorf("thinking: full %q, compact %q", f.text["agent.thinking"], c.text["agent.thinking"])
	}
	if len(c.seen) == 0 || fmt.Sprint(c.seen) != fmt.Sprint(f.seen) {
		t.Errorf("delta fields differ:\nfull    %v\ncompact %v", f.seen, c.seen)
	}
	gc, gf := <-cc, <-cf
	if gc[0] == 0 || gf[0] != 0 {
		t.Errorf("compact frames: %d to the client that asked, %d to the one that did not", gc[0], gf[0])
	}
	t.Logf("raw reader with compact_delta: %d compact + %d full delta frames; without: %d full", gc[0], gc[1], gf[1])
}
