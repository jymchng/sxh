package workflow

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// stepSpawner's agents answer when told to, and end when told to.
type stepSpawner struct {
	mu      sync.Mutex
	started []string
	answer  map[string]chan struct{}
	end     map[string]chan struct{}
	seen    chan string
}

func newStepSpawner() *stepSpawner {
	return &stepSpawner{answer: map[string]chan struct{}{}, end: map[string]chan struct{}{}, seen: make(chan string, 16)}
}

func (f *stepSpawner) ch(m map[string]chan struct{}, k string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if m[k] == nil {
		m[k] = make(chan struct{})
	}
	return m[k]
}

func (f *stepSpawner) RunAgent(ctx context.Context, req AgentRequest, ev AgentEvents) AgentOutcome {
	ev.Started("id-"+req.Prompt, "")
	f.seen <- req.Prompt
	go func() {
		select {
		case <-f.ch(f.answer, req.Prompt):
			ev.Responding()
		case <-ctx.Done():
		}
	}()
	select {
	case <-f.ch(f.end, req.Prompt):
	case <-ctx.Done():
	}
	return AgentOutcome{Text: "ok"}
}

func (f *stepSpawner) next(t *testing.T) string {
	t.Helper()
	select {
	case p := <-f.seen:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no agent started")
		return ""
	}
}

func (f *stepSpawner) none(t *testing.T) {
	t.Helper()
	select {
	case p := <-f.seen:
		t.Fatalf("%s started", p)
	case <-time.After(100 * time.Millisecond):
	}
}

// startRun runs script in the background and answers its end.
func startRun(t *testing.T, script string, sp Spawner, opts Options) func() Result {
	t.Helper()
	done := make(chan Result, 1)
	go func() { done <- runScript(t, head+script, sp, opts) }()
	return func() Result {
		t.Helper()
		select {
		case r := <-done:
			if r.Error != "" {
				t.Fatal(r.Error)
			}
			return r
		case <-time.After(15 * time.Second):
			t.Fatal("the run goes on")
			return Result{}
		}
	}
}

// Agents start in the order of their calls, and the row that shows the
// next one begun comes before anything the script does after the end of
// the one that had the slot (Claude Code 2.1.358, live).
func TestAgentsStartInCallOrder(t *testing.T) {
	t.Setenv("CLAUDE_CODE_WORKFLOW_PREFIX_STAGGER_MS", "0")
	sp := newStepSpawner()
	var mu sync.Mutex
	var rows []string
	end := startRun(t, `const a = agent('p1'); const l = [agent('p2'), agent('p3'), agent('p4')]; await a; const e = agent('p5'); await Promise.all(l); await e; return 1`,
		sp, Options{Concurrency: 1, OnProgress: func(p Progress) {
			if p.Type != "workflow_agent" || p.AgentID != "" && p.State == "start" {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			st := p.State
			if st == "start" && p.Attempt == 0 {
				st = "queued"
			}
			rows = append(rows, st+" "+p.PromptPreview)
		}})
	for _, p := range []string{"p1", "p2", "p3", "p4", "p5"} {
		if got := sp.next(t); got != p {
			t.Fatalf("%s started, want %s", got, p)
		}
		sp.none(t)
		close(sp.ch(sp.end, p))
	}
	end()
	if got := strings.Join(rows[:7], ", "); got != "queued p1, start p1, queued p2, queued p3, queued p4, done p1, start p2" {
		t.Errorf("rows: %s", got)
	}
}

// One agent of a prompt prefix goes ahead: the others start when its
// response begins, when it ends without one, or after the stagger time.
// Another type, model, effort or schema is another prefix, and an
// isolated agent waits for nobody (Claude Code 2.1.358, live, 29 runs).
func TestAgentsWaitForTheirPrefix(t *testing.T) {
	t.Run("the first response", func(t *testing.T) {
		sp := newStepSpawner()
		end := startRun(t, `return await parallel([() => agent('p1'), () => agent('p2'), () => agent('p3')])`, sp, Options{Concurrency: 9})
		if got := sp.next(t); got != "p1" {
			t.Fatalf("%s first", got)
		}
		sp.none(t)
		close(sp.ch(sp.answer, "p1"))
		sp.next(t)
		sp.next(t)
		for _, p := range []string{"p1", "p2", "p3"} {
			close(sp.ch(sp.end, p))
		}
		end()
	})
	t.Run("an end without one", func(t *testing.T) {
		sp := newStepSpawner()
		end := startRun(t, `return await parallel([() => agent('p1'), () => agent('p2')])`, sp, Options{Concurrency: 9})
		sp.next(t)
		sp.none(t)
		close(sp.ch(sp.end, "p1"))
		sp.next(t)
		close(sp.ch(sp.end, "p2"))
		end()
	})
	t.Run("the time", func(t *testing.T) {
		t.Setenv("CLAUDE_CODE_WORKFLOW_PREFIX_STAGGER_MS", "300")
		sp := newStepSpawner()
		end := startRun(t, `return await parallel([() => agent('p1'), () => agent('p2')])`, sp, Options{Concurrency: 9})
		sp.next(t)
		sp.none(t)
		sp.next(t)
		close(sp.ch(sp.end, "p1"))
		close(sp.ch(sp.end, "p2"))
		end()
	})
	t.Run("other prefixes", func(t *testing.T) {
		sp := newStepSpawner()
		end := startRun(t, `const o = {type: 'object', properties: {x: {type: 'string'}}}
return await parallel([() => agent('p1'), () => agent('p2', {model: 'haiku'}), () => agent('p3', {effort: 'low'}), () => agent('p4', {agentType: 'Explore'}), () => agent('p6', {isolation: 'worktree'}), () => agent('p7', {isolation: 'worktree'})])`, sp, Options{Concurrency: 9})
		for range 6 {
			sp.next(t)
		}
		for _, p := range []string{"p1", "p2", "p3", "p4", "p6", "p7"} {
			close(sp.ch(sp.end, p))
		}
		end()
	})
	if a, b := PrefixKey(AgentRequest{Schema: []byte(`{"a":1}`)}, "m"), PrefixKey(AgentRequest{}, "m"); a == b {
		t.Error("a schema shares the prefix of an agent without one")
	}
}

// slowKeys is a host that takes its time to name an agent's prefix.
type slowKeys struct{ Spawner }

func (slowKeys) PrefixKey(context.Context, AgentRequest) string {
	time.Sleep(60 * time.Millisecond)
	return "same"
}

// TestPrefixIsAskedBeforeTheRow: the host's look-up comes before an
// agent's queued row, not between that row and its start (parity run
// oddend/wfqueue on a busy machine: one line became two).
func TestPrefixIsAskedBeforeTheRow(t *testing.T) {
	var mu sync.Mutex
	var queued, begun time.Time
	Run(context.Background(), "return await agent('a')", Options{Spawner: slowKeys{idleSpawner{}}, OnProgress: func(p Progress) {
		mu.Lock()
		defer mu.Unlock()
		if p.Type != "workflow_agent" || p.State != "start" {
			return
		}
		if queued.IsZero() {
			queued = time.Now()
		} else if begun.IsZero() {
			begun = time.Now()
		}
	}})
	if begun.IsZero() || begun.Sub(queued) > 40*time.Millisecond {
		t.Errorf("the agent began %v after its queued row", begun.Sub(queued))
	}
}

type idleSpawner struct{}

func (idleSpawner) RunAgent(context.Context, AgentRequest, AgentEvents) AgentOutcome {
	return AgentOutcome{Text: "ok"}
}
