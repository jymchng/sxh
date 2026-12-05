package server_test

// Per-session event lanes (EVT-LANE-1, docs/cc-parity/session-sockets.md
// §3): session A floods large durable events while session B commits
// small probes; B's commit-to-bus latency must not depend on A's backlog
// (before the lanes, one dispatcher queue delivered every session's
// outbox rows in commit order and B's probes waited 0.3-5 s behind A).
//
//	go test ./internal/server -run TestEventLanesLag -v

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

type laneLag struct {
	Commit, Bus, Client []time.Duration // per probe: Durable() call, commit->bus, commit->client
	Flooded             int
}

func (r laneLag) String() string {
	return fmt.Sprintf("flood=%d  B commit call p50=%s p99=%s  commit->bus p50=%s p99=%s max=%s  commit->client p50=%s p99=%s",
		r.Flooded,
		pct(r.Commit, .5).Round(10*time.Microsecond), pct(r.Commit, .99).Round(10*time.Microsecond),
		pct(r.Bus, .5).Round(10*time.Microsecond), pct(r.Bus, .99).Round(10*time.Microsecond), pct(r.Bus, 1).Round(10*time.Microsecond),
		pct(r.Client, .5).Round(10*time.Microsecond), pct(r.Client, .99).Round(10*time.Microsecond))
}

func measureLanes(t testing.TB, floodN, payload, probes int, gap time.Duration) laneLag {
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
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
	ca, cb := sessionDial(t, d, ctl, a, b)
	sa, err := ca.Subscribe(ctx, a, 0, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	sb, err := cb.Subscribe(ctx, b, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	flooded := 0
	go func() {
		for env := range sa.C {
			if env.Type == "test.flood" {
				mu.Lock()
				flooded++
				mu.Unlock()
			}
		}
	}()
	keyOf := func(raw []byte) string {
		var p struct {
			K string `json:"k"`
		}
		_ = json.Unmarshal(raw, &p)
		return p.K
	}
	committed, published, received := map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}
	busSub := d.App.Bus().Subscribe(b, subscription.Durable, 1024)
	defer busSub.Unsubscribe()
	go func() {
		for {
			env, ok := busSub.Next(ctx)
			if !ok {
				return
			}
			if env.Type == "test.probe" {
				mu.Lock()
				published[keyOf(env.Payload)] = time.Now()
				mu.Unlock()
			}
		}
	}()
	got := make(chan struct{})
	go func() {
		defer close(got)
		for env := range sb.C {
			if env.Type != "test.probe" {
				continue
			}
			mu.Lock()
			received[keyOf(env.Payload)] = time.Now()
			n := len(received)
			mu.Unlock()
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

	var res laneLag
	for i := 0; i < probes; i++ {
		key := fmt.Sprintf("probe-%d", i)
		start := time.Now()
		if err := ev.Durable(ctx, b, "test.probe", map[string]any{"k": key}); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		committed[key] = time.Now()
		mu.Unlock()
		res.Commit = append(res.Commit, time.Since(start))
		time.Sleep(gap)
	}
	select {
	case <-got:
	case <-time.After(60 * time.Second):
		t.Fatal("B's probes did not all arrive")
	}
	<-floodDone
	mu.Lock()
	defer mu.Unlock()
	res.Flooded = flooded
	for k, at := range committed {
		if p, ok := published[k]; ok {
			res.Bus = append(res.Bus, max(p.Sub(at), 0))
		}
		if r, ok := received[k]; ok {
			res.Client = append(res.Client, max(r.Sub(at), 0))
		}
	}
	return res
}

// TestEventLanesLag: B's commit->bus p99 under A's 2000 x 32 KiB flood.
// Measured on an 8-core machine shared with other builds: 0.6-1.25 s
// with the shared dispatcher queue, 0.2-5 ms with per-session lanes. The
// bound leaves room for a loaded CI host.
func TestEventLanesLag(t *testing.T) {
	if testing.Short() {
		t.Skip("lag measurement")
	}
	r := measureLanes(t, 2000, 32<<10, 40, 10*time.Millisecond)
	t.Log(r)
	if len(r.Bus) < 40 {
		t.Fatalf("bus saw %d of 40 probes", len(r.Bus))
	}
	if p := pct(r.Bus, .99); p > 250*time.Millisecond {
		t.Fatalf("B commit->bus p99 %v under A's flood (shared-queue behaviour)", p)
	}
}

func BenchmarkEventLanesLag(b *testing.B) {
	for i := 0; i < b.N; i++ {
		r := measureLanes(b, 2000, 32<<10, 40, 10*time.Millisecond)
		b.ReportMetric(float64(pct(r.Bus, .5).Microseconds()), "bus-p50-µs")
		b.ReportMetric(float64(pct(r.Bus, .99).Microseconds()), "bus-p99-µs")
		b.ReportMetric(float64(pct(r.Client, .99).Microseconds()), "client-p99-µs")
		b.ReportMetric(float64(pct(r.Commit, .99).Microseconds()), "commit-p99-µs")
	}
}
