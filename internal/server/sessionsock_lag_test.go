package server_test

// The session socket lag measurement (docs/cc-parity/session-sockets.md):
// session A floods large durable events while a client measures the
// latency of session B's events and RPC responses. In "shared" mode one
// connection carries both sessions (sxh before session sockets); in
// "per-session" mode each session's traffic rides its own socket.
//
//	go test ./internal/server -run TestSessionSocketLag -v
//	go test ./internal/server -run '^$' -bench SessionSocketLag

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// lagResult is one measurement.
type lagResult struct {
	Mode            string
	Flooded         int // events of A delivered during the run
	RPC, Event      []time.Duration
	RPCP50, RPCP99  time.Duration
	EvP50, EvP99    time.Duration
	RPCMax, EventMx time.Duration
	// Pipeline is the p99 time from commit to the daemon's bus (the same
	// in every mode: not socket traffic).
	Pipeline time.Duration
}

func (r lagResult) String() string {
	return fmt.Sprintf("%-11s flood=%5d  B rpc p50=%7s p99=%7s max=%7s  B event p50=%7s p99=%7s max=%7s  (commit->bus p99 %s)",
		r.Mode, r.Flooded, r.RPCP50.Round(10*time.Microsecond), r.RPCP99.Round(10*time.Microsecond), r.RPCMax.Round(10*time.Microsecond),
		r.EvP50.Round(10*time.Microsecond), r.EvP99.Round(10*time.Microsecond), r.EventMx.Round(10*time.Microsecond), r.Pipeline.Round(10*time.Microsecond))
}

func pct(ds []time.Duration, p float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := int(float64(len(s)-1) * p)
	return s[i]
}

// lagDial returns the connections the client uses for sessions A and B
// (the same connection in shared mode).
type lagDial func(t testing.TB, d *daemontest.Daemon, ctl *client.Client, a, b string) (ca, cb *client.Client)

func sharedDial(_ testing.TB, _ *daemontest.Daemon, ctl *client.Client, _, _ string) (*client.Client, *client.Client) {
	return ctl, ctl
}

// measureLag runs one measurement: A floods floodN durable events of
// payload bytes; meanwhile B gets probes RPCs and probes durable events,
// one every gap.
func measureLag(t testing.TB, mode string, dial lagDial, floodN, payload, probes int, gap time.Duration) lagResult {
	d := daemontest.Start(t, daemontest.Options{SessionSockets: mode == "per-session"})
	ctx := context.Background()
	ctl := d.Client(t)
	mk := func(name string) string {
		ws := filepath.Join(d.Dir, name)
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		s, err := ctl.SessionCreate(ctx, name, ws, "")
		if err != nil {
			t.Fatal(err)
		}
		id := s["id"].(string)
		if _, err := ctl.SessionAttach(ctx, id, "controller"); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := mk("flooder"), mk("quiet")
	ca, cb := dial(t, d, ctl, a, b)

	sa, err := ca.Subscribe(ctx, a, 0, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	sb, err := cb.Subscribe(ctx, b, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	// Drain A (the flood the client must read through).
	var flooded int
	var fmu sync.Mutex
	go func() {
		for env := range sa.C {
			if env.Type == "test.flood" {
				fmu.Lock()
				flooded++
				fmu.Unlock()
			}
		}
	}()
	// B's probe events: when each was committed, when the daemon's bus
	// published it, and when the client received it. The socket's share
	// of the latency is received - published.
	committed, published, received := map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}
	var smu sync.Mutex
	keyOf := func(raw []byte) string {
		var p struct {
			K string `json:"k"`
		}
		_ = json.Unmarshal(raw, &p)
		return p.K
	}
	busSub := d.App.Bus().Subscribe(b, subscription.Durable, 1024)
	defer busSub.Unsubscribe()
	go func() {
		for {
			env, ok := busSub.Next(ctx)
			if !ok {
				return
			}
			if env.Type == "test.probe" {
				smu.Lock()
				published[keyOf(env.Payload)] = time.Now()
				smu.Unlock()
			}
		}
	}()
	evDone := make(chan struct{})
	go func() {
		defer close(evDone)
		for env := range sb.C {
			if env.Type != "test.probe" {
				continue
			}
			smu.Lock()
			received[keyOf(env.Payload)] = time.Now()
			n := len(received)
			smu.Unlock()
			if n >= probes {
				return
			}
		}
	}()

	ev := d.App.Events()
	blob := strings.Repeat("x", payload)
	floodDone := make(chan struct{})
	go func() {
		defer close(floodDone)
		// A few writers: the store, not the socket, must not be the
		// bottleneck of the flood.
		var wg sync.WaitGroup
		for w := 0; w < 4; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < floodN/4; i++ {
					_ = ev.Durable(ctx, a, "test.flood", map[string]any{"i": i, "blob": blob})
				}
			}()
		}
		wg.Wait()
	}()
	time.Sleep(50 * time.Millisecond) // let the flood build up

	var rpcLat []time.Duration
	for i := 0; i < probes; i++ {
		key := fmt.Sprintf("probe-%d-", i)
		if err := ev.Durable(ctx, b, "test.probe", map[string]any{"k": key}); err != nil {
			t.Fatal(err)
		}
		smu.Lock()
		committed[key] = time.Now()
		smu.Unlock()
		start := time.Now()
		if _, err := cb.SessionGet(ctx, b); err != nil {
			t.Fatal(err)
		}
		rpcLat = append(rpcLat, time.Since(start))
		time.Sleep(gap)
	}
	select {
	case <-evDone:
	case <-time.After(60 * time.Second):
		t.Fatalf("%s: B's probe events did not all arrive", mode)
	}
	<-floodDone
	fmu.Lock()
	n := flooded
	fmu.Unlock()
	smu.Lock()
	defer smu.Unlock()
	var evLat, pipeLat []time.Duration
	for k, at := range received {
		from := committed[k]
		if p, ok := published[k]; ok && p.After(from) {
			pipeLat = append(pipeLat, p.Sub(from))
			from = p
		}
		evLat = append(evLat, max(at.Sub(from), 0))
	}
	return lagResult{
		Pipeline: pct(pipeLat, .99),
		Mode:     mode, Flooded: n, RPC: rpcLat, Event: evLat,
		RPCP50: pct(rpcLat, .5), RPCP99: pct(rpcLat, .99), RPCMax: pct(rpcLat, 1),
		EvP50: pct(evLat, .5), EvP99: pct(evLat, .99), EventMx: pct(evLat, 1),
	}
}

// lagModes lists the modes measured (session_sockets adds "per-session").
var lagModes = []struct {
	name string
	dial lagDial
}{
	{"shared", sharedDial},
	{"two-conns", twoConnDial},
	{"per-session", sessionDial},
}

// sessionDial puts each session's traffic on its own session socket.
func sessionDial(t testing.TB, _ *daemontest.Daemon, ctl *client.Client, a, b string) (*client.Client, *client.Client) {
	ctx := context.Background()
	one := func(sid string) *client.Client {
		att, err := ctl.SessionAttach(ctx, sid, "controller")
		if err != nil {
			t.Fatal(err)
		}
		ss, ok := client.SessionSocketFrom(att)
		if !ok {
			t.Fatalf("session.attach offered no session socket: %v", att)
		}
		c, err := client.DialSession(ctx, ss, client.Options{ClientID: ctl.ClientID()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	return one(a), one(b)
}

// twoConnDial gives B a second connection to the control socket (the
// connection, not the socket file, is what isolates traffic).
func twoConnDial(t testing.TB, d *daemontest.Daemon, ctl *client.Client, _, b string) (*client.Client, *client.Client) {
	c := d.Client(t, client.Options{ClientID: ctl.ClientID()})
	if _, err := c.SessionAttach(context.Background(), b, "controller"); err != nil {
		t.Fatal(err)
	}
	return ctl, c
}

func TestSessionSocketLag(t *testing.T) {
	if testing.Short() {
		t.Skip("lag measurement")
	}
	for _, m := range lagModes {
		r := measureLag(t, m.name, m.dial, 2000, 32<<10, 40, 10*time.Millisecond)
		t.Log(r)
	}
}

func BenchmarkSessionSocketLag(b *testing.B) {
	for _, m := range lagModes {
		b.Run(m.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				r := measureLag(b, m.name, m.dial, 2000, 32<<10, 40, 10*time.Millisecond)
				b.ReportMetric(float64(r.RPCP99.Microseconds()), "rpc-p99-µs")
				b.ReportMetric(float64(r.EvP99.Microseconds()), "event-p99-µs")
			}
		})
	}
}
