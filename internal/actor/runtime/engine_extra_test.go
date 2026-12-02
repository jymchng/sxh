package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
	"github.com/sxh-io/sxh/internal/actor/mailbox"
	"github.com/sxh-io/sxh/internal/actor/message"
	"github.com/sxh-io/sxh/internal/actor/registry"
)

type extraFailingActor struct{}

func (extraFailingActor) Receive(_ context.Context, msg message.Message) error {
	return errors.New("extra boom")
}

type extraFlaggedActor struct{ flag *extraFlag }

type extraFlag struct{ v atomic.Int32 }

func (f *extraFlag) store(b bool) {
	if b {
		f.v.Store(1)
	} else {
		f.v.Store(0)
	}
}

func (f *extraFlag) load() bool { return f.v.Load() == 1 }

func (a extraFlaggedActor) Receive(_ context.Context, msg message.Message) error {
	if a.flag.load() {
		return errors.New("flagged boom")
	}
	return nil
}

type extraStartFailer struct{}

func (extraStartFailer) OnStart(context.Context) error { return errors.New("start boom") }
func (extraStartFailer) Receive(context.Context, message.Message) error {
	return nil
}

// TestEngineEscalationAndObserver covers escalation, lifecycle observation
// and registry substitution options.
func TestEngineEscalationAndObserver(t *testing.T) {
	var escalations, transitions atomic.Int32
	reg := registry.New()
	e := NewEngine(
		WithEscalation(func(FailureInfo) { escalations.Add(1) }),
		WithLifecycleObserver(func(lifecycle.Transition) { transitions.Add(1) }),
		WithRegistry(reg),
		WithSupervision(Supervision{Action: FailureEscalate, MaxRestarts: 0}),
	)
	defer e.Shutdown(context.Background())
	ref, err := e.Spawn("esc", "k", func() (Actor, error) {
		return extraFailingActor{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = ref.Tell(context.Background(), failMsg{})
	waitFor(t, 2*time.Second, func() bool {
		return escalations.Load() >= 1
	}, "escalation fires and actor fails terminally")
	if transitions.Load() < 2 {
		t.Fatalf("transitions observed: %d", transitions.Load())
	}
	if rec, err := reg.Lookup("esc"); err != nil || rec.State != lifecycle.Failed {
		t.Fatalf("registry record: %v %+v", err, rec)
	}
}

// TestEngineFactoryAndStartFailures covers factory and OnStart failures.
func TestEngineFactoryAndStartFailures(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()))
	defer e.Shutdown(context.Background())
	if _, err := e.Spawn("badf", "k", func() (Actor, error) { return nil, errors.New("factory boom") }); err == nil {
		t.Fatal("factory failure must surface")
	}
	if _, err := e.Spawn("bads", "k", func() (Actor, error) {
		return extraStartFailer{}, nil
	}); err == nil {
		t.Fatal("OnStart failure must surface")
	}
	if _, err := e.Spawn("ok", "k", func() (Actor, error) { return extraStartFailerNoop{}, nil }); err != nil {
		t.Fatal(err)
	}
	if e.Count() != 1 {
		t.Fatalf("count = %d", e.Count())
	}
	ds := DefaultSupervision()
	if ds.MaxRestarts != 3 || ds.Action != FailureRestart {
		t.Fatal("default supervision")
	}
	ref, _ := e.Get("ok")
	if ref.Mailbox() == nil {
		t.Fatal("mailbox accessor")
	}
	if err := e.Stop(context.Background(), "ok"); err != nil {
		t.Fatalf("engine stop: %v", err)
	}
	if _, err := e.Get("ok"); err == nil {
		t.Fatal("stopped actor must vanish")
	}
}

type extraStartFailerNoop struct{}

func (extraStartFailerNoop) Receive(context.Context, message.Message) error { return nil }

// TestEngineShutdownDuringRestart covers cleanupAbortedRestart.
func TestEngineShutdownDuringRestart(t *testing.T) {
	e := NewEngine(WithLogger(quietLogger()), WithSupervision(Supervision{
		Action: FailureRestart, MaxRestarts: 5,
		BackoffInitial: 200 * time.Millisecond, BackoffMax: time.Second,
	}))
	flag := &extraFlag{}
	ref, err := e.Spawn("restarty", "k", func() (Actor, error) {
		return extraFlaggedActor{flag: flag}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	flag.store(true)
	_ = ref.Tell(context.Background(), failMsg{})
	waitFor(t, 2*time.Second, func() bool { return ref.State() == lifecycle.Failed }, "failed awaiting restart")
	if err := e.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown during restart: %v", err)
	}
}

// TestMailboxPolicyAccessor covers the remaining mailbox accessor.
func TestMailboxPolicyAccessor(t *testing.T) {
	m := mailbox.New(4, mailbox.PolicyFail, nil)
	if m.Policy() != mailbox.PolicyFail || m.Closed() {
		t.Fatal("policy accessor")
	}
}

// TestMessageRequestRespond covers request typing and reply semantics.
func TestMessageRequestRespond(t *testing.T) {
	req := message.NewRequest(addMsg{})
	if req.Type() != "request:add" {
		t.Fatalf("request type: %s", req.Type())
	}
	var nilReq *message.Request
	if nilReq.Type() != "request" {
		t.Fatal("nil request type")
	}
	if !req.Respond(message.OK(1)) {
		t.Fatal("first respond must succeed")
	}
	if req.Respond(message.OK(2)) {
		t.Fatal("second respond must fail")
	}
}
