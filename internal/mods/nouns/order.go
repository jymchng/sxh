package nouns

import (
	"fmt"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/mods/host"
)

// The display calls a mod makes without awaiting ($.ui.toast, status,
// log, notice) take effect in the order it made them ("in logging
// order"), though each runs its op event on a goroutine of its own. A
// ticket is drawn when the call is made (Input runs on the mod's loop,
// in call order); Call waits for the earlier tickets of the same mod,
// at most orderWait for one a hook answered in its place.

const orderWait = 250 * time.Millisecond

type orderGate struct {
	mu      sync.Mutex
	cond    *sync.Cond
	next    int64
	pending map[int64]time.Time
	byCall  map[string]int64
}

var gates sync.Map // mod id -> *orderGate

func gateOf(c *host.Call) *orderGate {
	g, _ := gates.LoadOrStore(c.Mod.ID, func() *orderGate {
		g := &orderGate{pending: map[int64]time.Time{}, byCall: map[string]int64{}}
		g.cond = sync.NewCond(&g.mu)
		return g
	}())
	return g.(*orderGate)
}

// callKey names one call across its Input and its Call (they share the
// argument slice).
func callKey(c *host.Call) string {
	if len(c.Args) == 0 {
		return ""
	}
	return fmt.Sprintf("%p", c.Args)
}

// ticket is drawn in Input.
func ticket(c *host.Call) {
	k := callKey(c)
	if k == "" {
		return
	}
	g := gateOf(c)
	g.mu.Lock()
	g.next++
	g.pending[g.next] = time.Now()
	g.byCall[k] = g.next
	g.mu.Unlock()
}

// inOrder runs fn once the mod's earlier display calls ran.
func inOrder(c *host.Call, fn func()) {
	k := callKey(c)
	g := gateOf(c)
	g.mu.Lock()
	t, ok := g.byCall[k]
	if !ok {
		g.mu.Unlock()
		fn()
		return
	}
	delete(g.byCall, k)
	deadline := time.Now().Add(orderWait)
	for {
		earlier := false
		now := time.Now()
		for x, at := range g.pending {
			if x < t {
				if now.Sub(at) > orderWait {
					delete(g.pending, x)
					continue
				}
				earlier = true
			}
		}
		if !earlier || now.After(deadline) {
			break
		}
		timer := time.AfterFunc(10*time.Millisecond, g.cond.Broadcast)
		g.cond.Wait()
		timer.Stop()
	}
	g.mu.Unlock()
	fn()
	g.mu.Lock()
	delete(g.pending, t)
	g.cond.Broadcast()
	g.mu.Unlock()
}
