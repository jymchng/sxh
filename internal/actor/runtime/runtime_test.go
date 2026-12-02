package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
	"github.com/sxh-io/sxh/internal/actor/mailbox"
	"github.com/sxh-io/sxh/internal/actor/message"
)

// ---- test actors ----

type addMsg struct{ N int }

func (addMsg) Type() string { return "add" }

type failMsg struct{}

func (failMsg) Type() string { return "fail" }

type pingMsg struct{ Tag string }

func (pingMsg) Type() string { return "ping" }

type sharedStore struct {
	mu          sync.Mutex
	numbers     []int
	perProducer map[int][]int
	total       int
	instances   []int
}

// collectorActor appends numbers, can be told to fail (optionally gated
// so the failure happens while a second request is pending).
type collectorActor struct {
	store *sharedStore
	fail  *atomic.Bool
	gate  chan struct{} // non-nil: block on failure until closed
}

func (a *collectorActor) Receive(ctx context.Context, msg message.Message) error {
	switch m := msg.(type) {
	case addMsg:
		if a.fail != nil && a.fail.Load() {
			if a.gate != nil {
				<-a.gate // hold the loop until the test releases it
			}
			return errors.New("injected failure")
		}
		a.store.mu.Lock()
		a.store.numbers = append(a.store.numbers, m.N)
		a.store.mu.Unlock()
		return nil
	case failMsg:
		if a.gate != nil {
			<-a.gate
		}
		return errors.New("injected failure")
	case *message.Request:
		if p, ok := m.Payload.(pingMsg); ok {
			m.Respond(message.OK("pong:" + p.Tag))
		}
		return nil
	}
	return nil
}

// slowPinger sleeps before responding (or not responding at all).
type slowPinger struct {
	delay     time.Duration
	noReplies bool
}

func (s *slowPinger) Receive(ctx context.Context, msg message.Message) error {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return ctx.Err()
	}
	if req, ok := msg.(*message.Request); ok && !s.noReplies {
		req.Respond(message.OK("pong"))
	}
	return nil
}

// panickyActor panics on messages while enabled.
type panickyActor struct{ panics *atomic.Bool }

func (p *panickyActor) Receive(ctx context.Context, msg message.Message) error {
	if p.panics.Load() {
		panic("kaboom")
	}
	return nil
}

// hookActor records lifecycle hooks.
type hookActor struct {
	started, stopped *atomic.Int32
}

func (h *hookActor) Receive(ctx context.Context, msg message.Message) error { return nil }
func (h *hookActor) OnStart(ctx context.Context) error                      { h.started.Add(1); return nil }
func (h *hookActor) OnStop(ctx context.Context)                             { h.stopped.Add(1) }

// badStart never starts.
type badStart struct{}

func (b *badStart) Receive(ctx context.Context, msg message.Message) error { return nil }
func (b *badStart) OnStart(ctx context.Context) error                      { return errors.New("cannot start") }

// orderedCollector tracks per-producer sequences.
type orderedCollector struct{ store *sharedStore }

func (o *orderedCollector) Receive(ctx context.Context, msg message.Message) error {
	m := msg.(taggedMsg)
	o.store.mu.Lock()
	if o.store.perProducer == nil {
		o.store.perProducer = map[int][]int{}
	}
	o.store.perProducer[m.Producer] = append(o.store.perProducer[m.Producer], m.Seq)
	o.store.total++
	o.store.mu.Unlock()
	return nil
}

type taggedMsg struct{ Producer, Seq int }

func (taggedMsg) Type() string { return "tagged" }

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func fastSupervision(action FailureAction) Supervision {
	return Supervision{
		MaxRestarts: 3, Window: 2 * time.Second,
		BackoffInitial: 5 * time.Millisecond, BackoffMax: 40 * time.Millisecond,
		Action: action,
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

// ---- core behaviour ----

func TestSpawnTellAskHappyPath(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer func() { _ = e.Shutdown(context.Background()) }()

	store := &sharedStore{}
	fail := &atomic.Bool{}
	ref, err := e.Spawn("collector", "test", func() (Actor, error) {
		return &collectorActor{store: store, fail: fail}, nil
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if ref.ID() != "collector" || ref.Kind() != "test" {
		t.Fatalf("ref identity wrong: %s %s", ref.ID(), ref.Kind())
	}
	if ref.State() != lifecycle.Running {
		t.Fatalf("state after spawn = %s", ref.State())
	}
	for i := 0; i < 5; i++ {
		if err := e.Tell(context.Background(), "collector", addMsg{N: i}); err != nil {
			t.Fatalf("tell: %v", err)
		}
	}
	waitFor(t, 2*time.Second, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return len(store.numbers) == 5
	}, "five messages processed")

	v, err := ref.Ask(context.Background(), pingMsg{Tag: "a"})
	if err != nil || v != "pong:a" {
		t.Fatalf("ask = %v, %v", v, err)
	}
	if _, err := e.Ask(context.Background(), "collector", pingMsg{Tag: "b"}); err != nil {
		t.Fatalf("engine ask: %v", err)
	}
}

func TestDuplicateSpawnRejected(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	f := func() (Actor, error) { return &collectorActor{}, nil }
	if _, err := e.Spawn("dup", "k", f); err != nil {
		t.Fatal(err)
	}
	_, err := e.Spawn("dup", "k", f)
	if !errors.Is(err, ErrDuplicate) {
		t.Fatalf("want ErrDuplicate, got %v", err)
	}
}

func TestGetUnknownAndAfterStop(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	if _, err := e.Get("ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	ref, _ := e.Spawn("mortal", "k", func() (Actor, error) { return &collectorActor{}, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := ref.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := e.Get("mortal"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stopped actor must vanish from Get: %v", err)
	}
	if err := e.Tell(context.Background(), "mortal", addMsg{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("tell to stopped = %v", err)
	}
	if ref.Stop(ctx) != nil { // idempotent
		t.Fatal("second stop must be nil")
	}
}

func TestFIFOOrderingUnderConcurrentProducers(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	store := &sharedStore{}
	ref, _ := e.Spawn("ordered", "k", func() (Actor, error) {
		return &orderedCollector{store: store}, nil
	})
	const producers, per = 6, 100
	var wg sync.WaitGroup
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				if err := ref.Tell(context.Background(), taggedMsg{Producer: p, Seq: i}); err != nil {
					t.Errorf("tell: %v", err)
				}
			}
		}(p)
	}
	wg.Wait()
	waitFor(t, 5*time.Second, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		if store.total != producers*per || len(store.perProducer) != producers {
			return false
		}
		for _, seqs := range store.perProducer {
			if len(seqs) != per {
				return false
			}
		}
		return true
	}, "all ordered messages")

	store.mu.Lock()
	defer store.mu.Unlock()
	for p, seqs := range store.perProducer {
		for i, s := range seqs {
			if s != i {
				t.Fatalf("producer %d order violated at %d: %v", p, i, seqs)
			}
		}
	}
}

func TestConcurrentAsks(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("pinger", "k", func() (Actor, error) { return &collectorActor{}, nil })
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			v, err := ref.Ask(context.Background(), pingMsg{Tag: fmt.Sprint(n)})
			if err != nil || v != "pong:"+fmt.Sprint(n) {
				errs <- fmt.Errorf("ask %d: %v %v", n, v, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestAskTimeoutAndCancel(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("slow", "k", func() (Actor, error) {
		return &slowPinger{delay: 300 * time.Millisecond}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := ref.Ask(ctx, pingMsg{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout ask = %v", err)
	}
	cctx, ccancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := ref.Ask(cctx, pingMsg{})
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	ccancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled ask = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled ask did not return")
	}
}

func TestSilentHandlerGetsErrNotHandled(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("silent", "k", func() (Actor, error) {
		return &slowPinger{delay: 5 * time.Millisecond, noReplies: true}, nil
	})
	_, err := ref.Ask(context.Background(), pingMsg{})
	if !errors.Is(err, message.ErrNotHandled) {
		t.Fatalf("want ErrNotHandled, got %v", err)
	}
}

func TestTerminalFailureFailsPendingRequest(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	gate := make(chan struct{})
	fail := &atomic.Bool{}
	fail.Store(true)
	ref, _ := e.Spawn("gated", "k", func() (Actor, error) {
		return &collectorActor{fail: fail, gate: gate}, nil
	}, WithActorSupervision(Supervision{
		MaxRestarts: 0, Window: time.Second,
		BackoffInitial: time.Millisecond, BackoffMax: time.Millisecond,
		Action: FailureStop,
	}))

	// Queue a failure first, then a request that will still be pending
	// when the failure is processed.
	_ = ref.Tell(context.Background(), failMsg{})
	askErr := make(chan error, 1)
	go func() {
		_, err := ref.Ask(context.Background(), pingMsg{})
		askErr <- err
	}()
	ent := ref.entry()
	if ent == nil {
		t.Fatal("entry missing")
	}
	waitFor(t, 2*time.Second, func() bool {
		ent.mu.Lock()
		defer ent.mu.Unlock()
		return len(ent.pending) == 1
	}, "pending request tracked")
	close(gate)

	select {
	case err := <-askErr:
		if !errors.Is(err, message.ErrActorStopped) {
			t.Fatalf("expected ErrActorStopped, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending ask not failed after handler error")
	}
	waitFor(t, 2*time.Second, func() bool {
		rec, err := e.Registry().Lookup("gated")
		return err == nil && rec.State == lifecycle.Failed
	}, "terminal FAILED record")
}

func TestSupervisedRestartRecovers(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	store := &sharedStore{}
	fail := &atomic.Bool{}
	var inst atomic.Int32
	ref, err := e.Spawn("resilient", "k", func() (Actor, error) {
		n := int(inst.Add(1))
		store.mu.Lock()
		store.instances = append(store.instances, n)
		store.mu.Unlock()
		return &collectorActor{store: store, fail: fail}, nil
	}, WithActorSupervision(fastSupervision(FailureRestart)))
	if err != nil {
		t.Fatal(err)
	}
	fail.Store(true)
	_ = ref.Tell(context.Background(), failMsg{})
	waitFor(t, 3*time.Second, func() bool { return ref.State() == lifecycle.Running && inst.Load() >= 2 },
		"restart to Running")

	fail.Store(false)
	_ = ref.Tell(context.Background(), addMsg{N: 7})
	waitFor(t, 2*time.Second, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return len(store.numbers) == 1 && store.numbers[0] == 7
	}, "post-restart processing")

	rec, err := e.Registry().Lookup("resilient")
	if err != nil {
		t.Fatal(err)
	}
	if rec.RestartCount < 1 {
		t.Fatalf("restart count = %d", rec.RestartCount)
	}
	if len(store.instances) < 2 {
		t.Fatalf("factory not re-invoked: %v", store.instances)
	}
}

func TestRestartLimitExhaustionStops(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	fail := &atomic.Bool{}
	fail.Store(true)
	ref, err := e.Spawn("doomed", "k", func() (Actor, error) {
		return &collectorActor{fail: fail}, nil
	}, WithActorSupervision(Supervision{
		MaxRestarts: 1, Window: 2 * time.Second,
		BackoffInitial: 2 * time.Millisecond, BackoffMax: 8 * time.Millisecond,
		Action: FailureRestart,
	}))
	if err != nil {
		t.Fatal(err)
	}
	_ = ref.Tell(context.Background(), failMsg{})
	waitFor(t, 3*time.Second, func() bool { return ref.State() == lifecycle.Running }, "first restart")

	_ = ref.Tell(context.Background(), failMsg{})
	waitFor(t, 3*time.Second, func() bool {
		rec, err := e.Registry().Lookup("doomed")
		return err == nil && rec.State == lifecycle.Failed
	}, "terminal FAILED after exhaustion")
	// The registry flips to FAILED inside terminate(); the engine entry is
	// removed slightly later when the run loop exits (runExit). Wait for
	// that instead of asserting it in the same instant (timing flake).
	waitFor(t, 3*time.Second, func() bool {
		_, err := e.Get("doomed")
		return errors.Is(err, ErrNotFound)
	}, "terminated actor must not be Get-able")
	rec, err := e.Registry().Lookup("doomed")
	if err != nil {
		t.Fatalf("failed record must remain inspectable: %v", err)
	}
	if rec.RestartCount != 2 {
		t.Fatalf("restart count = %d, want 2", rec.RestartCount)
	}
}

func TestEscalationInvoked(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	got := make(chan FailureInfo, 1)
	e.escalation = func(fi FailureInfo) { got <- fi }
	defer e.Shutdown(context.Background())
	fail := &atomic.Bool{}
	fail.Store(true)
	ref, _ := e.Spawn("escalated", "k", func() (Actor, error) { return &collectorActor{fail: fail}, nil },
		WithActorSupervision(Supervision{
			MaxRestarts: 0, Window: 2 * time.Second,
			BackoffInitial: 1 * time.Millisecond, BackoffMax: 2 * time.Millisecond,
			Action: FailureEscalate,
		}))
	_ = ref.Tell(context.Background(), failMsg{})
	select {
	case fi := <-got:
		if fi.ActorID != "escalated" {
			t.Fatalf("escalation info = %+v", fi)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("escalation handler not invoked")
	}
	waitFor(t, 2*time.Second, func() bool {
		rec, err := e.Registry().Lookup("escalated")
		return err == nil && rec.State == lifecycle.Failed
	}, "escalated actor failed")
}

func TestPanicRecoveredAndSupervised(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	panics := &atomic.Bool{}
	panics.Store(true)
	ref, _ := e.Spawn("p", "k", func() (Actor, error) { return &panickyActor{panics: panics}, nil },
		WithActorSupervision(fastSupervision(FailureRestart)))
	_ = ref.Tell(context.Background(), addMsg{N: 1})
	waitFor(t, 3*time.Second, func() bool {
		rec, err := e.Registry().Lookup("p")
		return err == nil && rec.RestartCount >= 1 && ref.State() == lifecycle.Running
	}, "restart after panic")
	panics.Store(false)
	_ = ref.Tell(context.Background(), addMsg{N: 2})
	rec, err := e.Registry().Lookup("p")
	if err != nil {
		t.Fatal(err)
	}
	if rec.RestartCount < 1 {
		t.Fatalf("restart count = %d", rec.RestartCount)
	}
}

func TestStopOnFailureAction(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	fail := &atomic.Bool{}
	fail.Store(true)
	ref, _ := e.Spawn("fragile", "k", func() (Actor, error) { return &collectorActor{fail: fail}, nil },
		WithActorSupervision(Supervision{
			MaxRestarts: 5, Window: time.Second,
			BackoffInitial: time.Millisecond, BackoffMax: time.Millisecond,
			Action: FailureStop,
		}))
	_ = ref.Tell(context.Background(), failMsg{})
	waitFor(t, 2*time.Second, func() bool {
		rec, err := e.Registry().Lookup("fragile")
		return err == nil && rec.State == lifecycle.Failed
	}, "FAILED")
	rec, _ := e.Registry().Lookup("fragile")
	if rec.RestartCount != 1 {
		t.Fatalf("stop-on-failure must not restart; count=%d", rec.RestartCount)
	}
}

func TestGracefulStopDrainsQueuedMessages(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	store := &sharedStore{}
	ref, _ := e.Spawn("drain", "k", func() (Actor, error) { return &collectorActor{store: store}, nil })
	for i := 0; i < 50; i++ {
		_ = ref.Tell(context.Background(), addMsg{N: i})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ref.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	store.mu.Lock()
	n := len(store.numbers)
	store.mu.Unlock()
	if n != 50 {
		t.Fatalf("graceful drain processed %d/50", n)
	}
}

func TestMailboxFullFailPolicy(t *testing.T) {
	e := NewEngine(WithCapacity(1), WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("tiny", "k", func() (Actor, error) { return &collectorActor{}, nil },
		WithMailbox(1, mailbox.PolicyFail))
	_ = ref.Tell(context.Background(), addMsg{N: 1})
	if err := ref.Tell(context.Background(), addMsg{N: 2}); !errors.Is(err, mailbox.ErrFull) {
		t.Fatalf("want ErrFull, got %v", err)
	}
}

func TestLifecycleObserverTransitions(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	var mu sync.Mutex
	var seq []string
	e.lifecycleObserver = func(tr lifecycle.Transition) {
		mu.Lock()
		seq = append(seq, tr.From.String()+"->"+tr.To.String())
		mu.Unlock()
	}
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("obs", "k", func() (Actor, error) { return &collectorActor{}, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = ref.Stop(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(seq) < 4 {
		t.Fatalf("transitions observed: %v", seq)
	}
	if seq[0] != "CREATED->STARTING" || seq[1] != "STARTING->RUNNING" {
		t.Fatalf("start sequence wrong: %v", seq)
	}
	if seq[len(seq)-1] != "STOPPING->STOPPED" {
		t.Fatalf("stop sequence wrong: %v", seq)
	}
}

func TestOnStartAndOnStopHooks(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	var started, stopped atomic.Int32
	ref, err := e.Spawn("hooks", "k", func() (Actor, error) {
		return &hookActor{started: &started, stopped: &stopped}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if started.Load() != 1 {
		t.Fatal("OnStart must run once")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = ref.Stop(ctx)
	if stopped.Load() != 1 {
		t.Fatal("OnStop must run once on graceful stop")
	}
}

func TestOnStartFailure(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	_, err := e.Spawn("badstart", "k", func() (Actor, error) {
		return &badStart{}, nil
	})
	if err == nil || !errors.Is(err, errStartFailureSentinel) && !contains(err.Error(), "OnStart") {
		t.Fatalf("OnStart failure must surface: %v", err)
	}
	if e.Count() != 0 {
		t.Fatalf("failed spawn must be cleaned up; count=%d", e.Count())
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

var errStartFailureSentinel = errors.New("OnStart for")

func TestShutdownWithInFlightWork(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	store := &sharedStore{}
	_, _ = e.Spawn("worker", "k", func() (Actor, error) { return &collectorActor{store: store}, nil })
	for i := 0; i < 100; i++ {
		_ = e.Tell(context.Background(), "worker", addMsg{N: i})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if e.Count() != 0 {
		t.Fatalf("entries left after shutdown: %d", e.Count())
	}
	store.mu.Lock()
	n := len(store.numbers)
	store.mu.Unlock()
	if n != 100 {
		t.Fatalf("queued work drained %d/100", n)
	}
	if _, err := e.Spawn("x", "k", func() (Actor, error) { return &collectorActor{}, nil }); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("spawn after shutdown = %v", err)
	}
}

func TestNoGoroutineLeaks(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	base := runtime.NumGoroutine()
	for i := 0; i < 25; i++ {
		ref, _ := e.Spawn(fmt.Sprintf("a-%d", i), "k", func() (Actor, error) { return &collectorActor{}, nil })
		_ = ref.Tell(context.Background(), addMsg{N: i})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := e.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= base+2 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("goroutine leak: baseline %d, now %d", base, runtime.NumGoroutine())
}

func TestEngineStats(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("stats", "k", func() (Actor, error) { return &collectorActor{}, nil })
	_ = ref.Tell(context.Background(), addMsg{N: 1})
	st := e.Stats()
	s, ok := st["stats"]
	if !ok || s.Capacity <= 0 {
		t.Fatalf("stats = %+v", st)
	}
	if e.Registry().Size() != 1 {
		t.Fatalf("registry size = %d", e.Registry().Size())
	}
}

func TestFactoryFailure(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	if _, err := e.Spawn("f", "k", nil); err == nil {
		t.Fatal("nil factory must fail")
	}
	if _, err := e.Spawn("f", "k", func() (Actor, error) { return nil, errors.New("nope") }); err == nil {
		t.Fatal("failing factory must surface error")
	}
	if _, err := e.Get("f"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed spawn must not register: %v", err)
	}
}

func TestSupervisionBackoff(t *testing.T) {
	s := Supervision{BackoffInitial: 10 * time.Millisecond, BackoffMax: 50 * time.Millisecond}
	cases := map[int]time.Duration{1: 10 * time.Millisecond, 2: 20 * time.Millisecond, 3: 40 * time.Millisecond, 4: 50 * time.Millisecond, 9: 50 * time.Millisecond}
	for n, want := range cases {
		if got := s.backoff(n); got != want {
			t.Fatalf("backoff(%d) = %v, want %v", n, got, want)
		}
	}
	if FailureRestart.String() != "restart" || FailureStop.String() != "stop" || FailureEscalate.String() != "escalate" {
		t.Fatal("failure action rendering wrong")
	}
}
