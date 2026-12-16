package daemonlink

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestHistPerfAttach (PERF-HIST-05, docs/perf/results/phase2-hist.md):
// the attach of a 1,000- and 5,000-item session, whole (link.Attach, the
// attach before P2-HIST) and as the tail (link.AttachTail 0, the TUI's
// attach now): wall time, bytes and frames read, allocations and the
// heap the snapshot and the loaded state.Session hold.
func TestHistPerfAttach(t *testing.T) {
	perfEnabled(t)
	for _, n := range []int{1000, 5000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
			ctx := context.Background()
			st := newRPCStats()
			link, err := Dial(ctx, Options{Socket: d.Socket, ClientID: "perf-hist", Dial: recordingDial(st)})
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
			seedHistory(t, d, info.ID, n)
			for _, mode := range []struct {
				name string
				tail int
			}{{"whole", -1}, {"tail", 0}} {
				var wall []time.Duration
				var bytesIn, frames int64
				var allocs, allocBytes, heap uint64
				var items int
				for i := 0; i < 5; i++ {
					st.reset()
					runtime.GC()
					var m0, m1 runtime.MemStats
					runtime.ReadMemStats(&m0)
					s := time.Now()
					snap, err := link.AttachTail(ctx, info.ID, RoleController, mode.tail)
					if err != nil {
						t.Fatal(err)
					}
					sess := state.New()
					sess.Load(snap)
					wall = append(wall, time.Since(s))
					runtime.ReadMemStats(&m1)
					runtime.GC()
					var m2 runtime.MemStats
					runtime.ReadMemStats(&m2)
					items = len(sess.Items())
					bytesIn, frames = st.bytesIn.Load(), st.framesIn.Load()
					allocs, allocBytes = m1.Mallocs-m0.Mallocs, m1.TotalAlloc-m0.TotalAlloc
					if m2.HeapAlloc > m0.HeapAlloc {
						heap = m2.HeapAlloc - m0.HeapAlloc
					}
					runtime.KeepAlive(sess)
				}
				t.Logf("%d items, %s attach + Load: %s; items loaded %d; read %d B in %d frames; %d allocs, %d B allocated, %d B live after GC",
					n, mode.name, durs(wall), items, bytesIn, frames, allocs, allocBytes, heap)
			}
		})
	}
}
