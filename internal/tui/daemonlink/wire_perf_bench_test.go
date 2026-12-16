package daemonlink

// Wire performance study (OWN-070, docs/perf/research/wire.md).
//
// TestWirePerfStream runs a real in-process daemon (daemontest) with the
// fake provider streaming a long answer and measures the daemon->TUI
// path three ways at once:
//
//   - the daemon's live bus (when each message.delta was published),
//   - a raw socket subscriber (bytes and frames on the wire, and when
//     each frame arrived),
//   - the TUI's own link (daemonlink.Client.Stream: when each EventsMsg
//     batch reached the program), with every RPC the link made counted
//     through a recording dialer.
//
// It only runs with SXH_PERF=1:
//
//	SXH_PERF=1 go test ./internal/tui/daemonlink -run TestWirePerfStream -v
//	SXH_PERF=1 SXH_PERF_CHUNKS=4000 SXH_PERF_DELAY_MS=1 go test ...
//	SXH_PERF=1 go test ./internal/tui/daemonlink -run TestWirePerfSnapshot -v
//
// The benchmarks run only with -bench:
//
//	go test ./internal/tui/daemonlink -run '^$' -bench 'Wire' -benchmem

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

func perfEnabled(t testing.TB) {
	if os.Getenv("SXH_PERF") != "1" {
		t.Skip("wire perf study: set SXH_PERF=1")
	}
}

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return v
	}
	return def
}

func pctl(ds []time.Duration, p float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[int(float64(len(s)-1)*p)]
}

func durs(ds []time.Duration) string {
	return fmt.Sprintf("n=%d p50=%s p95=%s p99=%s max=%s", len(ds),
		pctl(ds, .5).Round(time.Microsecond), pctl(ds, .95).Round(time.Microsecond),
		pctl(ds, .99).Round(time.Microsecond), pctl(ds, 1).Round(time.Microsecond))
}

// rpcStats records every request a client sent and how long its answer
// took (a recording connection under client.New).
type rpcStats struct {
	mu      sync.Mutex
	pending map[string]pendingReq
	count   map[string]int
	lat     map[string][]time.Duration
	bytesIn atomic.Int64 // daemon -> client
	framesIn,
	bytesOut atomic.Int64
}

type pendingReq struct {
	method string
	at     time.Time
}

func newRPCStats() *rpcStats {
	return &rpcStats{pending: map[string]pendingReq{}, count: map[string]int{}, lat: map[string][]time.Duration{}}
}

func (r *rpcStats) reset() {
	r.mu.Lock()
	r.count = map[string]int{}
	r.lat = map[string][]time.Duration{}
	r.mu.Unlock()
	r.bytesIn.Store(0)
	r.bytesOut.Store(0)
	r.framesIn.Store(0)
}

func (r *rpcStats) report() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ms := make([]string, 0, len(r.count))
	for m := range r.count {
		ms = append(ms, m)
	}
	sort.Strings(ms)
	var b strings.Builder
	for _, m := range ms {
		fmt.Fprintf(&b, "    %-28s %4d  %s\n", m, r.count[m], durs(r.lat[m]))
	}
	return b.String()
}

// recConn wraps the client side of a Unix socket connection.
type recConn struct {
	net.Conn
	st  *rpcStats
	buf []byte
}

func (c *recConn) Write(p []byte) (int, error) {
	c.st.bytesOut.Add(int64(len(p)))
	for _, line := range strings.Split(strings.TrimSpace(string(p)), "\n") {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal([]byte(line), &req) == nil && req.Method != "" {
			c.st.mu.Lock()
			c.st.count[req.Method]++
			if len(req.ID) > 0 {
				c.st.pending[fmt.Sprintf("%p/%s", c, req.ID)] = pendingReq{req.Method, time.Now()}
			}
			c.st.mu.Unlock()
		}
	}
	return c.Conn.Write(p)
}

func (c *recConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.st.bytesIn.Add(int64(n))
	from := len(c.buf)
	c.buf = append(c.buf, p[:n]...)
	for {
		i := bytes.IndexByte(c.buf[from:], '\n')
		if i < 0 {
			break
		}
		i += from
		line := c.buf[:i]
		c.buf = c.buf[i+1:]
		from = 0
		c.st.framesIn.Add(1)
		if len(line) > 0 && !bytes.Contains(line[:min(len(line), 40)], []byte(`"method"`)) {
			var resp struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(line, &resp) == nil && len(resp.ID) > 0 {
				k := fmt.Sprintf("%p/%s", c, resp.ID)
				c.st.mu.Lock()
				if pr, ok := c.st.pending[k]; ok {
					delete(c.st.pending, k)
					c.st.lat[pr.method] = append(c.st.lat[pr.method], time.Since(pr.at))
				}
				c.st.mu.Unlock()
			}
		}
	}
	return n, err
}

// recordingDial dials through a recording proxy socket (one per dial):
// the SDK client has no constructor over a net.Conn. The proxy adds one
// local hop to every frame (see the raw tap for the direct numbers).
// SXH_PERF_RECORD=0 dials directly.
func recordingDial(st *rpcStats) func(ctx context.Context, socket string, o client.Options) (*client.Client, error) {
	return func(ctx context.Context, socket string, o client.Options) (*client.Client, error) {
		if os.Getenv("SXH_PERF_RECORD") == "0" {
			return client.DialUnix(ctx, socket, o)
		}
		dir, err := os.MkdirTemp("", "sxp")
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, "p.sock")
		ln, err := net.Listen("unix", path)
		if err != nil {
			return nil, err
		}
		go func() {
			defer ln.Close()
			defer os.RemoveAll(dir)
			down, err := ln.Accept()
			if err != nil {
				return
			}
			var d net.Dialer
			up, err := d.DialContext(context.Background(), "unix", socket)
			if err != nil {
				_ = down.Close()
				return
			}
			rc := &recConn{Conn: up, st: st}
			go func() { _, _ = io.Copy(rc, down); _ = up.Close() }()
			_, _ = io.Copy(down, rc)
			_ = down.Close()
		}()
		return client.DialUnix(ctx, path, o)
	}
}

// rawTap is a raw protocol subscriber: it counts frames and bytes per
// event type and when each message.delta (by index) arrived.
type rawTap struct {
	mu       sync.Mutex
	frames   map[string]int
	bytes    map[string]int
	arrived  map[string]time.Time
	maxFrame int
}

func startRawTap(t testing.TB, socket, sid string) *rawTap {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	tap := &rawTap{frames: map[string]int{}, bytes: map[string]int{}, arrived: map[string]time.Time{}}
	w := func(id int, method string, params map[string]any) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := conn.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	w(1, "session.attach", map[string]any{"session_id": sid, "client_id": "raw-tap", "role": "observer"})
	w(2, "events.subscribe", map[string]any{"session_id": sid, "cursor": 0, "buffer": 1 << 16})
	go func() {
		r := bufio.NewReaderSize(conn, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			now := time.Now()
			var f struct {
				Method string `json:"method"`
				Params struct {
					Envelope struct {
						Type    string          `json:"type"`
						Payload json.RawMessage `json:"payload"`
					} `json:"envelope"`
				} `json:"params"`
			}
			_ = json.Unmarshal(line, &f)
			typ := f.Params.Envelope.Type
			if f.Method != "event" {
				typ = "(" + f.Method + ")"
			}
			tap.mu.Lock()
			tap.frames[typ]++
			tap.bytes[typ] += len(line)
			if len(line) > tap.maxFrame {
				tap.maxFrame = len(line)
			}
			if typ == "message.delta" {
				var p struct {
					ItemID string `json:"item_id"`
					Index  int    `json:"index"`
				}
				_ = json.Unmarshal(f.Params.Envelope.Payload, &p)
				tap.arrived[fmt.Sprintf("%s/%d", p.ItemID, p.Index)] = now
			}
			tap.mu.Unlock()
		}
	}()
	return tap
}

// streamChunks builds n token-sized chunks of a markdown answer with
// code blocks (about 4 bytes each, as a model streams).
func streamChunks(n int) []string {
	words := strings.Fields("The quick brown fox jumps over the lazy dog and then writes some Go code : ``` func main ( ) { fmt . Println ( x ) } ``` - item one - item two")
	out := make([]string, n)
	for i := range out {
		w := words[i%len(words)]
		if i%17 == 16 {
			w += "\n"
		} else {
			w = " " + w
		}
		out[i] = w
	}
	return out
}

// TestWirePerfStream measures one long streamed answer end to end.
func TestWirePerfStream(t *testing.T) {
	perfEnabled(t)
	chunks := envInt("SXH_PERF_CHUNKS", 4000)
	delay := envInt("SXH_PERF_DELAY_MS", 0)
	d := daemontest.Start(t, daemontest.Options{SessionSockets: os.Getenv("SXH_PERF_NO_SESSION_SOCKETS") != "1"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newRPCStats()
	link, err := Dial(ctx, Options{Socket: d.Socket, ClientID: "perf-tui", Dial: recordingDial(st)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = link.Close() }()
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	info, err := link.CreateSession(ctx, "perf", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := info.ID
	snap, err := link.Attach(ctx, sid, RoleController)
	if err != nil {
		t.Fatal(err)
	}

	// The daemon's bus: when each delta was published.
	bus := d.App.Bus().Subscribe(sid, subscription.Ephemeral, 1<<17)
	defer bus.Unsubscribe()
	var pmu sync.Mutex
	published := map[string]time.Time{}
	go func() {
		for {
			env, ok := bus.Next(ctx)
			if !ok {
				return
			}
			if env.Type == "message.delta" {
				var p struct {
					ItemID string `json:"item_id"`
					Index  int    `json:"index"`
				}
				_ = json.Unmarshal(env.Payload, &p)
				pmu.Lock()
				published[fmt.Sprintf("%s/%d", p.ItemID, p.Index)] = time.Now()
				pmu.Unlock()
			}
		}
	}()
	tap := startRawTap(t, d.Socket, sid)

	// The TUI link's stream.
	var bmu sync.Mutex
	type batchRec struct {
		at     time.Time
		n      int
		deltas []string // keys of the (coalesced) deltas in the batch
		bytes  int
	}
	var batches []batchRec
	var text strings.Builder
	done := make(chan struct{})
	var doneOnce sync.Once
	sender := SenderFunc(func(m tea.Msg) {
		em, ok := m.(EventsMsg)
		if !ok {
			return
		}
		rec := batchRec{at: time.Now(), n: len(em.Events)}
		for _, ev := range em.Events {
			rec.bytes += len(ev.Payload)
			switch ev.Type {
			case "message.delta":
				var p struct {
					ItemID string `json:"item_id"`
					Index  int    `json:"index"`
					Delta  string `json:"delta"`
				}
				_ = json.Unmarshal(ev.Payload, &p)
				rec.deltas = append(rec.deltas, fmt.Sprintf("%s/%d", p.ItemID, p.Index))
				text.WriteString(p.Delta)
			case "turn.completed":
				doneOnce.Do(func() { close(done) })
			}
		}
		bmu.Lock()
		batches = append(batches, rec)
		bmu.Unlock()
	})
	go func() { _ = link.Stream(ctx, sid, snap.Cursor, sender) }()
	time.Sleep(200 * time.Millisecond) // subscriptions settle

	d.Fake().SetSteps(fake.ScriptStep{Text: streamChunks(chunks), ChunkDelayMS: delay})
	st.reset()
	start := time.Now()
	if _, err := link.Submit(ctx, sid, "write a long answer", SubmitOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(120 * time.Second):
		t.Fatal("turn did not complete")
	}
	elapsed := time.Since(start)
	time.Sleep(100 * time.Millisecond)

	// Latencies: provider publish -> raw socket; publish -> TUI batch
	// (the batch's first delta carries the earliest key of its merge).
	pmu.Lock()
	tap.mu.Lock()
	bmu.Lock()
	var rawLat, tuiLat []time.Duration
	for k, at := range tap.arrived {
		if p, ok := published[k]; ok {
			rawLat = append(rawLat, at.Sub(p))
		}
	}
	deltaBatches, totalEvents := 0, 0
	for _, b := range batches {
		totalEvents += b.n
		if len(b.deltas) > 0 {
			deltaBatches++
		}
		for _, k := range b.deltas {
			if p, ok := published[k]; ok {
				tuiLat = append(tuiLat, b.at.Sub(p))
			}
		}
	}
	var types []string
	for k := range tap.frames {
		types = append(types, k)
	}
	sort.Strings(types)
	var wire strings.Builder
	totalFrames, totalBytes := 0, 0
	for _, k := range types {
		fmt.Fprintf(&wire, "    %-26s frames=%6d bytes=%9d avg=%5d\n", k, tap.frames[k], tap.bytes[k], tap.bytes[k]/tap.frames[k])
		totalFrames += tap.frames[k]
		totalBytes += tap.bytes[k]
	}
	t.Logf("stream: %d chunks, chunk delay %d ms, turn wall time %s, text received by TUI %d bytes", chunks, delay, elapsed.Round(time.Millisecond), text.Len())
	t.Logf("deltas published on bus: %d; raw socket frames %d bytes %d (largest frame %d B)\n%s", len(published), totalFrames, totalBytes, tap.maxFrame, wire.String())
	t.Logf("latency publish->raw socket reader: %s", durs(rawLat))
	t.Logf("latency publish->TUI EventsMsg (first delta of each merged run): %s", durs(tuiLat))
	t.Logf("TUI link: %d EventsMsg batches (%d carrying deltas), %d state.Events; ephemeral frames dropped by SDK stream n/a", len(batches), deltaBatches, totalEvents)
	t.Logf("TUI link RPCs during the turn (wire in %d B / %d frames, out %d B):\n%s", st.bytesIn.Load(), st.framesIn.Load(), st.bytesOut.Load(), st.report())
	bmu.Unlock()
	tap.mu.Unlock()
	pmu.Unlock()
	if out := os.Getenv("SXH_PERF_OUT"); out != "" {
		_ = os.WriteFile(out, []byte(fmt.Sprintf("raw %s\ntui %s\n", durs(rawLat), durs(tuiLat))), 0o600)
	}
}

// seedHistory appends n conversation items to a session (a long session:
// user prompts, assistant markdown, tool calls and tool results).
func seedHistory(t testing.TB, d *daemontest.Daemon, sid string, n int) {
	ctx := context.Background()
	md := strings.Repeat("Some **markdown** text with `code` and a list:\n- one\n- two\n```go\nfunc f() int { return 42 }\n```\n", 6)
	out := strings.Repeat("line of tool output 0123456789 abcdefghijklmnopqrstuvwxyz\n", 30)
	for i := 0; i < n; i++ {
		turn := fmt.Sprintf("turn_%06d", i/4)
		var typ conversation.ItemType
		var content any
		switch i % 4 {
		case 0:
			typ, content = "user_message", map[string]any{"text": fmt.Sprintf("please do task number %d", i)}
		case 1:
			typ, content = "tool_call", map[string]any{"call_id": fmt.Sprintf("call_%d", i), "name": "Bash", "arguments": map[string]any{"command": "ls -la && go test ./..."}}
		case 2:
			typ, content = "tool_result", map[string]any{"call_id": fmt.Sprintf("call_%d", i-1), "content": out}
		default:
			typ, content = "assistant_message", map[string]any{"text": md}
		}
		raw, _ := json.Marshal(content)
		it, err := conversation.New(sid, turn, typ, raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.App.Events().CommitMessage(ctx, sid, turn, it); err != nil {
			t.Fatal(err)
		}
	}
}

// TestWirePerfSnapshot measures attaching to long sessions: the TUI
// link's Attach (5 RPCs, whole history), session.snapshot, and paging.
func TestWirePerfSnapshot(t *testing.T) {
	perfEnabled(t)
	for _, n := range []int{1000, 5000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
			ctx := context.Background()
			st := newRPCStats()
			link, err := Dial(ctx, Options{Socket: d.Socket, ClientID: "perf-tui", Dial: recordingDial(st)})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = link.Close() }()
			ws := filepath.Join(d.Dir, "ws")
			_ = os.MkdirAll(ws, 0o755)
			info, err := link.CreateSession(ctx, "perf", ws, "")
			if err != nil {
				t.Fatal(err)
			}
			seedStart := time.Now()
			seedHistory(t, d, info.ID, n)
			seed := time.Since(seedStart)
			var attach []time.Duration
			var items int
			for i := 0; i < 5; i++ {
				st.reset()
				s := time.Now()
				snap, err := link.Attach(ctx, info.ID, RoleController)
				if err != nil {
					t.Fatal(err)
				}
				attach = append(attach, time.Since(s))
				items = len(snap.Items)
			}
			t.Logf("%d items (seeded in %s): link.Attach %s, items %d, last attach wire in %d B / %d frames\n%s",
				n, seed.Round(time.Millisecond), durs(attach), items, st.bytesIn.Load(), st.framesIn.Load(), st.report())

			c := d.Client(t)
			if _, err := c.SessionAttach(ctx, info.ID, "observer"); err != nil {
				t.Fatal(err)
			}
			var raw json.RawMessage
			var snapT, histT, histRawT, pageT []time.Duration
			for i := 0; i < 5; i++ {
				s := time.Now()
				if err := c.Do(ctx, "session.snapshot", map[string]any{"session_id": info.ID}, &raw); err != nil {
					t.Fatal(err)
				}
				snapT = append(snapT, time.Since(s))
				s = time.Now()
				var h struct {
					Items []state.Item `json:"items"`
				}
				if err := c.Do(ctx, "conversation.history", map[string]any{"session_id": info.ID}, &h); err != nil {
					t.Fatal(err)
				}
				histT = append(histT, time.Since(s))
				s = time.Now()
				var hr json.RawMessage
				if err := c.Do(ctx, "conversation.history", map[string]any{"session_id": info.ID}, &hr); err != nil {
					t.Fatal(err)
				}
				histRawT = append(histRawT, time.Since(s))
				s = time.Now()
				if err := c.Do(ctx, "conversation.list", map[string]any{"session_id": info.ID, "after_seq": n - 200, "limit": 200}, &hr); err != nil {
					t.Fatal(err)
				}
				pageT = append(pageT, time.Since(s))
			}
			// Raw socket: time to the first byte and to the whole line of
			// conversation.history (no SDK decode).
			rc, err := net.Dial("unix", d.Socket)
			if err != nil {
				t.Fatal(err)
			}
			defer rc.Close()
			rr := bufio.NewReaderSize(rc, 1<<20)
			send := func(id int, method string, params map[string]any) {
				b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
				_, _ = rc.Write(append(b, '\n'))
			}
			send(1, "session.attach", map[string]any{"session_id": info.ID, "client_id": "raw-hist", "role": "observer"})
			if _, err := rr.ReadBytes('\n'); err != nil {
				t.Fatal(err)
			}
			var ttfb, full []time.Duration
			for i := 0; i < 5; i++ {
				s := time.Now()
				send(2+i, "conversation.history", map[string]any{"session_id": info.ID})
				if _, err := rr.Peek(1); err != nil {
					t.Fatal(err)
				}
				ttfb = append(ttfb, time.Since(s))
				if _, err := rr.ReadBytes('\n'); err != nil {
					t.Fatal(err)
				}
				full = append(full, time.Since(s))
			}
			t.Logf("raw conversation.history: first byte %s; whole line %s", durs(ttfb), durs(full))
			t.Logf("session.snapshot: %s (%d B)", durs(snapT), len(raw))
			t.Logf("conversation.history into []state.Item: %s", durs(histT))
			t.Logf("conversation.history into json.RawMessage: %s", durs(histRawT))
			t.Logf("conversation.list last 200: %s", durs(pageT))

			// The tail attach (PERF-WIRE-16, PERF-HIST-01): the daemon's
			// answer and the SDK's one decode, and a page before it.
			var tailT, tailBefore []time.Duration
			var tailBytes int
			for i := 0; i < 5; i++ {
				s := time.Now()
				var tr json.RawMessage
				if err := c.Do(ctx, "session.snapshot", map[string]any{"session_id": info.ID, "tail_items": 200}, &tr); err != nil {
					t.Fatal(err)
				}
				tailBytes = len(tr)
				s = time.Now()
				snap, err := c.SessionSnapshotTail(ctx, info.ID, 200)
				if err != nil {
					t.Fatal(err)
				}
				tailT = append(tailT, time.Since(s))
				if len(snap.Items) != 200 || snap.ItemsTotal != int64(n) {
					t.Fatalf("tail snapshot: %d items of %d", len(snap.Items), snap.ItemsTotal)
				}
				s = time.Now()
				if _, err := c.ConversationBefore(ctx, info.ID, snap.FirstSeq, 200); err != nil {
					t.Fatal(err)
				}
				tailBefore = append(tailBefore, time.Since(s))
			}
			t.Logf("session.snapshot tail_items 200 (SDK SessionSnapshotTail, daemon + one decode): %s (%d B)", durs(tailT), tailBytes)
			t.Logf("conversation.list before_seq, 200 items (SDK ConversationBefore): %s", durs(tailBefore))

			// Server side only: the handler + encode, no socket.
			h := d.Server
			req := &jsonrpc.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "conversation.history", Params: json.RawMessage(fmt.Sprintf(`{"session_id":%q}`, info.ID))}
			var handleT, encT []time.Duration
			var size int
			for i := 0; i < 5; i++ {
				s := time.Now()
				resp := h.Handle(context.Background(), nil, req)
				handleT = append(handleT, time.Since(s))
				s = time.Now()
				b, _ := jsonrpc.Encode(resp)
				encT = append(encT, time.Since(s))
				size = len(b)
			}
			t.Logf("server conversation.history handler (SQL+DTO): %s; jsonrpc.Encode: %s; response %d B (%.1f KiB/item)", durs(handleT), durs(encT), size, float64(size)/1024/float64(n))
		})
	}
}

// ---- micro benchmarks ----

func deltaEnvelope(i int) events.Envelope {
	p, _ := json.Marshal(map[string]any{
		"turn_id": "turn_01JABCDEFGHJKMNPQRSTVWXYZ", "iteration": 1, "item_id": "item_01JABCDEFGHJKMNPQRSTVWXYZ",
		"kind": "text", "index": i, "attempt": 1, "delta": " fox",
	})
	return events.Envelope{ID: "evt_01JABCDEFGHJKMNPQRSTVWXYZ", Type: "message.delta", Version: 1,
		SessionID: "ses_0123456789abcdef0123456789abcdef", OccurredAt: time.Now().UTC(), Payload: p}
}

// BenchmarkWireEncodeDelta is the daemon's cost per message.delta frame
// (application.EventService.Ephemeral's payload marshal is separate).
func BenchmarkWireEncodeDelta(b *testing.B) {
	env := deltaEnvelope(7)
	b.ReportAllocs()
	var n int
	for i := 0; i < b.N; i++ {
		raw, err := jsonrpc.NewNotification("event", dto.EventFrame{SubscriptionID: 3, SessionID: env.SessionID, Kind: string(env.Kind()), Envelope: env})
		if err != nil {
			b.Fatal(err)
		}
		n = len(raw)
	}
	b.ReportMetric(float64(n), "B/frame")
}

// BenchmarkWirePayloadDelta is the agent loop's map payload marshal per
// delta (internal/runtime/agent/loop.go base()).
func BenchmarkWirePayloadDelta(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m := map[string]any{"turn_id": "turn_01JABCDEFGHJKMNPQRSTVWXYZ", "iteration": 1, "item_id": "item_01JABCDEFGHJKMNPQRSTVWXYZ",
			"kind": "text", "index": i, "attempt": 1, "delta": " fox"}
		if _, err := json.Marshal(m); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWireDecodeDelta is pkg/client readLoop's decode per frame
// (probe, then the frame again).
func BenchmarkWireDecodeDelta(b *testing.B) {
	env := deltaEnvelope(7)
	raw, _ := jsonrpc.NewNotification("event", dto.EventFrame{SubscriptionID: 3, SessionID: env.SessionID, Kind: "ephemeral", Envelope: env})
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var probe struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			b.Fatal(err)
		}
		var frame struct {
			SubscriptionID uint64          `json:"subscription_id"`
			Kind           string          `json:"kind"`
			Envelope       events.Envelope `json:"envelope"`
		}
		if err := json.Unmarshal(probe.Params, &frame); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWireCoalesce is daemonlink's batch.appendEphemeral for one
// batch holding n consecutive deltas of one message, merged payload
// built (seal) included. Before PERF-WIRE-03 every merge decoded both
// payloads into maps and re-encoded the growing result; now each delta
// is decoded once into a struct and its text appended to a buffer.
func BenchmarkWireCoalesce(b *testing.B) {
	for _, n := range []int{16, 128, 1024} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			evs := make([]state.Event, n)
			for i := range evs {
				evs[i] = state.Event{Envelope: deltaEnvelope(i)}
			}
			b.ReportAllocs()
			cpu := cpuNow()
			for i := 0; i < b.N; i++ {
				var bt batch
				for _, ev := range evs {
					bt.appendEphemeral(ev)
				}
				bt.seal()
				if len(bt.events) != 1 {
					b.Fatalf("merged into %d events", len(bt.events))
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(n), "ns/delta")
			b.ReportMetric(float64(cpuNow()-cpu)/float64(b.N)/float64(n), "cpu-ns/delta")
		})
	}
}

// cpuNow is the process CPU time (user + system): the primary measure
// on a shared machine.
func cpuNow() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// BenchmarkWireClientDoHistory compares pkg/client.Do's result decode
// (Result any -> re-marshal -> unmarshal) with one direct unmarshal of a
// conversation.history response of n items.
func BenchmarkWireClientDoHistory(b *testing.B) {
	for _, n := range []int{1000, 5000} {
		items := make([]dto.Item, n)
		md := strings.Repeat("Some **markdown** text with `code`\n```go\nfunc f() int { return 42 }\n```\n", 12)
		for i := range items {
			c, _ := json.Marshal(map[string]any{"text": md})
			items[i] = dto.Item{ID: fmt.Sprintf("item_%06d", i), SessionID: "ses_x", TurnID: "turn_x", Type: "assistant_message", Content: c, Seq: int64(i + 1), CreatedAt: time.Now()}
		}
		resp, _ := jsonrpc.Encode(jsonrpc.NewResult(json.RawMessage("9"), map[string]any{"items": items}))
		b.Run(fmt.Sprintf("sdk/%d", n), func(b *testing.B) {
			b.SetBytes(int64(len(resp)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				// What Client.Do does with the response line.
				var r jsonrpc.Response
				if err := json.Unmarshal(resp, &r); err != nil {
					b.Fatal(err)
				}
				buf, _ := json.Marshal(r.Result)
				var out struct {
					Items []state.Item `json:"items"`
				}
				if err := json.Unmarshal(buf, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("direct/%d", n), func(b *testing.B) {
			b.SetBytes(int64(len(resp)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var r struct {
					Result struct {
						Items []state.Item `json:"items"`
					} `json:"result"`
				}
				if err := json.Unmarshal(resp, &r); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkWireBusPublish is the live bus's publish with s subscribers
// of the session (TUIs, hub views, raw taps) and a cross-session tap.
func BenchmarkWireBusPublish(b *testing.B) {
	for _, subs := range []int{1, 4, 16} {
		b.Run(strconv.Itoa(subs), func(b *testing.B) {
			bus := subscription.NewBus()
			defer bus.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			for i := 0; i < subs; i++ {
				s := bus.Subscribe("ses_a", subscription.Ephemeral, 4096)
				go func() {
					for {
						if _, ok := s.Next(ctx); !ok {
							return
						}
					}
				}()
			}
			env := deltaEnvelope(1)
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					bus.Publish("ses_a", subscription.Ephemeral, env)
				}
			})
		})
	}
}

// BenchmarkWireCalibrate is a machine-speed reference for the numbers
// above (SHA-256 of 1 KiB): compare runs on different machines by it.
func BenchmarkWireCalibrate(b *testing.B) {
	buf := make([]byte, 1024)
	for i := 0; i < b.N; i++ {
		sha256.Sum256(buf)
	}
}

// TestWirePerfHandlers times the requests the TUI repeats around every
// turn (measured from the TUI through scripts/perf/wire-tui-rpc.sh) on
// an idle daemon, with their response sizes. Every one of them runs in
// order on its connection (none is a Concurrent route).
func TestWirePerfHandlers(t *testing.T) {
	perfEnabled(t)
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	s, err := c.SessionCreate(ctx, "perf", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := s["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	calls := []struct {
		method string
		params map[string]any
	}{
		{"runtime.health", map[string]any{}},
		{"session.get", map[string]any{"session_id": sid}},
		{"session.context", map[string]any{"session_id": sid}},
		{"session.overview", map[string]any{}},
		{"model.list", map[string]any{"session_id": sid}},
		{"commands.list", map[string]any{"session_id": sid}},
		{"settings.get", map[string]any{"session_id": sid}},
		{"session.presence", map[string]any{"session_id": sid}},
		{"runtime.capabilities", map[string]any{}},
	}
	for _, cl := range calls {
		var ds []time.Duration
		var size int
		for i := 0; i < 7; i++ {
			var raw json.RawMessage
			st := time.Now()
			if err := c.Do(ctx, cl.method, cl.params, &raw); err != nil {
				t.Logf("%s: %v", cl.method, err)
				break
			}
			ds = append(ds, time.Since(st))
			size = len(raw)
		}
		t.Logf("%-22s %7d B  %s", cl.method, size, durs(ds))
	}
}

// TestWirePerfHeadOfLine measures W1 (PERF-WIRE-01): the latency of
// runtime.health (about 1 ms alone) sent on the same SDK connection
// while a slow read of a 5,000-item session runs (SXH_PERF_SLOW,
// default session.context: slow on the daemon, small answer).
func TestWirePerfHeadOfLine(t *testing.T) {
	perfEnabled(t)
	n := envInt("SXH_PERF_ITEMS", 5000)
	slowMethod := os.Getenv("SXH_PERF_SLOW")
	if slowMethod == "" {
		slowMethod = "session.context"
	}
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	s, err := c.SessionCreate(ctx, "hol", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := s["id"].(string)
	seedHistory(t, d, sid, n)
	var alone, behind []time.Duration
	for i := 0; i < 10; i++ {
		st := time.Now()
		if _, err := c.Health(ctx); err != nil {
			t.Fatal(err)
		}
		alone = append(alone, time.Since(st))
	}
	var slow []time.Duration
	for round := 0; round < 5; round++ {
		done := make(chan time.Duration, 1)
		go func() {
			st := time.Now()
			var raw json.RawMessage
			_ = c.Do(ctx, slowMethod, map[string]any{"session_id": sid}, &raw)
			done <- time.Since(st)
		}()
		time.Sleep(2 * time.Millisecond) // the slow read goes first
	health:
		for {
			st := time.Now()
			if _, err := c.Health(ctx); err != nil {
				t.Fatal(err)
			}
			behind = append(behind, time.Since(st))
			select {
			case dd := <-done:
				slow = append(slow, dd)
				break health
			default:
			}
		}
	}
	t.Logf("runtime.health alone: %s", durs(alone))
	t.Logf("%s (%d items): %s", slowMethod, n, durs(slow))
	t.Logf("runtime.health behind it on the same connection: %s", durs(behind))
}
