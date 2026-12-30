package workflow

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
)

// How the agents of a run start (Claude Code 2.1.358, live, 2026-12-30,
// 29 runs): in the order of their agent() calls, as many at a time as
// the concurrency limit lets, and one ahead of the others that send the
// same prompt prefix, so that they find it in the prompt cache.

// slots is the concurrency limit: free places, handed out in order.
type slots struct {
	mu   sync.Mutex
	free int
	line []*slotTurn
}

// slotTurn is an agent's place in the queue.
type slotTurn struct {
	ready chan struct{}
	begun func()
	has   bool
}

// take queues for a slot. begun runs when the slot is given, before
// ready closes and before release returns to the agent that gave it.
func (s *slots) take(begun func()) *slotTurn {
	t := &slotTurn{ready: make(chan struct{}), begun: begun}
	s.mu.Lock()
	if s.free == 0 {
		s.line = append(s.line, t)
		s.mu.Unlock()
		return t
	}
	s.free--
	t.has = true
	s.mu.Unlock()
	t.begun()
	close(t.ready)
	return t
}

// release gives the slot of t to the next in the queue, or takes t out
// of the queue when it never had one.
func (s *slots) release(t *slotTurn) {
	s.mu.Lock()
	if !t.has {
		for i, w := range s.line {
			if w == t {
				s.line = append(s.line[:i], s.line[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
		return
	}
	t.has = false
	if len(s.line) == 0 {
		s.free++
		s.mu.Unlock()
		return
	}
	next := s.line[0]
	s.line = s.line[1:]
	next.has = true
	s.mu.Unlock()
	next.begun()
	close(next.ready)
}

// PrefixStagger is how long the agents behind the first of their prefix
// wait for its response at most (CLAUDE_CODE_WORKFLOW_PREFIX_STAGGER_MS;
// 0: they do not wait).
func PrefixStagger() time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(envx.Get("CLAUDE_CODE_WORKFLOW_PREFIX_STAGGER_MS"))); err == nil && n >= 0 {
		return time.Duration(n) * time.Millisecond
	}
	return 5 * time.Second
}

// PrefixKey names the prompt prefix of an agent that runs on model: its
// type, model, effort and schema decide it. An effort equal to the
// default is another prefix than none, as in Claude Code.
func PrefixKey(req AgentRequest, model string) string {
	return strings.Join([]string{req.AgentType, model, req.Effort, string(req.Schema)}, "\x00")
}

// prefixGates let one agent of each prefix go ahead of the others: they
// start when its response begins, when it ends without one, or after
// PrefixStagger. The prefix is then warm for the rest of the run.
type prefixGates struct {
	mu    sync.Mutex
	gates map[string]chan struct{}
}

// join answers what the agent waits for (nil: it starts now) and how it
// opens the gate for those behind it.
func (g *prefixGates) join(key string) (gate <-chan struct{}, open func()) {
	open = func() {}
	wait := PrefixStagger()
	if key == "" || wait == 0 {
		return nil, open
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if ch, ok := g.gates[key]; ok {
		select {
		case <-ch:
			return nil, open
		default:
			return ch, open
		}
	}
	ch := make(chan struct{})
	if g.gates == nil {
		g.gates = map[string]chan struct{}{}
	}
	g.gates[key] = ch
	var once sync.Once
	timer := time.AfterFunc(wait, func() { once.Do(func() { close(ch) }) })
	return nil, func() {
		once.Do(func() { close(ch) })
		timer.Stop()
	}
}
