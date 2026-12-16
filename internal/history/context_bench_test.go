package history_test

// Benchmarks of session.context and of the work before a turn's first
// model request on a long session (PERF-DMN-10, docs/perf/results/
// phase1-state.md). They run only with -bench:
//
//	go test ./internal/history -run '^$' -bench 'SessionContext|FirstRequest' -benchtime 200x
//
// cpu-ns/op is the process CPU per operation (the machine is shared:
// wall times move with its load).

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

func cpuNow() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// longSession starts a daemon (shipped defaults) with a session of about
// n items: rounds of a user message, an assistant message, three Read
// calls and their 2 KB results, appended to one completed turn.
func longSession(b *testing.B, n int) (*daemontest.Daemon, string) {
	b.Helper()
	d := daemontest.Start(b, daemontest.Options{})
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		b.Fatal(err)
	}
	c := d.Client(b)
	bg := context.Background()
	created, err := c.SessionCreate(bg, "bench", ws, "")
	if err != nil {
		b.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(bg, sid, "controller"); err != nil {
		b.Fatal(err)
	}
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	tr, err := c.TurnSubmitWith(bg, sid, "seed", clientSubmit())
	if err != nil {
		b.Fatal(err)
	}
	waitTurn(b, d, sid, tr.ID)
	out := strings.Repeat("0123456789abcdef perf line\n", 2000/27+1)[:2000]
	outJSON, _ := json.Marshal(out)
	var items []*conversation.Item
	add := func(it *conversation.Item, err error) {
		if err != nil {
			b.Fatal(err)
		}
		items = append(items, it)
	}
	for r := 0; len(items) < n; r++ {
		add(conversation.NewUserMessage(sid, tr.ID, fmt.Sprintf("perf turn %d: please do the work", r)))
		add(conversation.NewAssistantMessage(sid, tr.ID, "I will read the file."))
		for k := 0; k < 3; k++ {
			add(conversation.NewToolCall(sid, tr.ID, fmt.Sprintf("call_%d_%d", r, k), "Read", json.RawMessage(`{"file_path":"/ws/big.txt"}`)))
		}
		for k := 0; k < 3; k++ {
			add(conversation.NewToolResult(sid, tr.ID, fmt.Sprintf("call_%d_%d", r, k), outJSON, false))
		}
	}
	if err := d.App.DB().WithTx(bg, func(tx *sqlite.Tx) error {
		for _, it := range items {
			if err := (sqlite.ItemRepo{}).AppendTx(bg, tx, it); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	return d, sid
}

func waitTurn(b *testing.B, d *daemontest.Daemon, sid, id string) {
	b.Helper()
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); {
		tr, err := d.App.TurnGet(context.Background(), sid, id)
		if err == nil && tr.Status.Terminal() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	b.Fatalf("turn %s did not end", id)
}

func BenchmarkSessionContext(b *testing.B) {
	for _, n := range []int{300, 2000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			d, sid := longSession(b, n)
			c := d.Client(b)
			bg := context.Background()
			var rep map[string]any
			if err := c.Do(bg, "session.context", map[string]any{"session_id": sid}, &rep); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			cpu := cpuNow()
			for b.Loop() {
				if err := c.Do(bg, "session.context", map[string]any{"session_id": sid}, &rep); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(cpuNow()-cpu)/float64(b.N), "cpu-ns/op")
		})
	}
}

// BenchmarkFirstRequest times a turn from its submission to the model's
// first request (the stub answers at once; the turn's end is waited for
// outside the timer).
func BenchmarkFirstRequest(b *testing.B) {
	for _, n := range []int{300, 2000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			d, sid := longSession(b, n)
			c := d.Client(b)
			bg := context.Background()
			f := d.Fake()
			var wall, cpu time.Duration
			b.ResetTimer()
			for b.Loop() {
				f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
				before := len(f.Requests())
				w0, c0 := time.Now(), cpuNow()
				tr, err := c.TurnSubmitWith(bg, sid, "next", clientSubmit())
				if err != nil {
					b.Fatal(err)
				}
				for len(f.Requests()) == before {
					time.Sleep(100 * time.Microsecond)
				}
				wall += time.Since(w0)
				cpu += cpuNow() - c0
				b.StopTimer()
				waitTurn(b, d, sid, tr.ID)
				b.StartTimer()
			}
			b.ReportMetric(float64(wall)/float64(b.N), "wall-ns/op")
			b.ReportMetric(float64(cpu)/float64(b.N), "cpu-ns/op")
		})
	}
}

func clientSubmit() client.SubmitOptions { return client.SubmitOptions{} }
