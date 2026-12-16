package render

import (
	"context"
	"sync"
	"testing"
	"time"
)

// gateEmit records mods.pane ops in publish order; the first "state"
// publish waits on release, as a request preempted between its change
// and its event would.
type gateEmit struct {
	mu      sync.Mutex
	ops     []string
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (*gateEmit) Durable(context.Context, string, string, map[string]any) error { return nil }

func (g *gateEmit) Ephemeral(_ context.Context, _, typ string, p map[string]any) {
	if typ != "mods.pane" {
		return
	}
	op, _ := p["op"].(string)
	if op == "state" {
		g.once.Do(func() {
			close(g.entered)
			<-g.release
		})
	}
	g.mu.Lock()
	g.ops = append(g.ops, op)
	g.mu.Unlock()
}

// MOD-114: a client's pane report (mods.ui_event kind pane) and the
// person's close run concurrently; the state event never follows the
// close of its pane, or the client would open the closed pane again
// (ci run 49717714231, TestModsSamplesPane under load).
func TestPaneStateNeverFollowsClose(t *testing.T) {
	g := &gateEmit{entered: make(chan struct{}), release: make(chan struct{})}
	s := NewSession("s", g, nil, nil)
	s.columns = 150
	ctx := context.Background()
	if _, err := s.Open(ctx, "probe", PaneArgs{ModPane: modPane("probe-pane")}, true, ""); err != nil {
		t.Fatal(err)
	}
	focused := false
	reported := make(chan struct{})
	go func() {
		s.SetPaneState("probe-pane", nil, nil, &focused)
		close(reported)
	}()
	<-g.entered
	closed := make(chan error, 1)
	go func() { closed <- s.PersonClose(ctx, "probe-pane") }()
	// The close must wait for the report's event; give it the time a
	// preempted request would have to overtake it.
	select {
	case err := <-closed:
		closed <- err
	case <-time.After(100 * time.Millisecond):
	}
	close(g.release)
	<-reported
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if n := len(g.ops); n < 2 || g.ops[n-1] != "close" {
		t.Fatalf("mods.pane ops %v: the last is not close", g.ops)
	}
}
