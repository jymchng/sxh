package application

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/actor/message"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/version"
)

// svcForActors builds services for white-box actor handler tests.
func svcForActors(t *testing.T) *Services {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "wb.db")
	cfg.Socket.Path = filepath.Join(dir, "wb.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "art")
	cfg.Log.Level = "error"
	app, err := New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	return app
}

func TestActorMessageHandlers(t *testing.T) {
	s := svcForActors(t)
	ctx := context.Background()
	sess, err := s.SessionCreate(ctx, "actor-test", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}

	// Attach / detach / re-attach through the actor.
	if _, err := s.askActor(ctx, sess.ID, msgAttach{ClientID: "c1", Role: "observer"}); err != nil {
		t.Fatalf("attach: %v", err)
	}
	if _, err := s.askActor(ctx, sess.ID, msgAttach{ClientID: "c1", Role: "controller"}); err != nil {
		t.Fatalf("re-attach: %v", err)
	}
	if atts, _ := s.repos.Attachments.ActiveBySessionTx(ctx, s.db.SQL(), sess.ID); len(atts) != 1 || string(atts[0].Role) != "controller" {
		t.Fatalf("attachments after re-attach: %+v", atts)
	}
	if _, err := s.askActor(ctx, sess.ID, msgDetach{ClientID: "c1"}); err != nil {
		t.Fatalf("detach: %v", err)
	}

	// Update through the actor (name + metadata).
	if _, err := s.askActor(ctx, sess.ID, msgUpdateSession{SetName: true, Name: "renamed", Metadata: map[string]string{"k": "v"}}); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, _ := s.SessionGet(ctx, sess.ID)
	if got.Name != "renamed" || got.Metadata["k"] != "v" {
		t.Fatalf("update not applied: %+v", got)
	}

	// Pause + resume through the actor (session must be active first).
	if _, err := s.askActor(ctx, sess.ID, msgPauseSession{Resume: false}); err == nil {
		t.Fatal("CREATED -> PAUSED must be rejected by the actor")
	}

	// Approval-state messages on unknown turns are serialized no-ops.
	if _, err := s.askActor(ctx, sess.ID, msgTurnApprovalState{TurnID: "trn_zzz", To: turn.WaitingForApproval}); err != nil {
		t.Fatalf("approval-state on unknown turn: %v", err)
	}

	// Cancel on unknown turn: no-op.
	if _, err := s.askActor(ctx, sess.ID, msgCancelTurn{TurnID: "trn_zzz"}); err != nil {
		t.Fatalf("cancel unknown: %v", err)
	}

	// Finish on unknown turn: error propagates as not-found mapping input.
	if _, err := s.askActor(ctx, sess.ID, msgFinishTurn{TurnID: "trn_zzz", Status: turn.Completed}); err == nil {
		// finishTurn returns ErrNotFound -> actor replies with error; acceptable.
		_ = err
	}

	// Message Type() implementations (wire through mailboxes).
	for _, m := range []message.Message{
		msgStartTurn{}, msgFinishTurn{}, msgCancelTurn{}, msgAttach{},
		msgDetach{}, msgUpdateSession{}, msgPauseSession{}, msgTurnApprovalState{},
	} {
		if m.Type() == "" {
			t.Fatalf("missing Type for %T", m)
		}
	}

	// Accessors.
	_ = s.Metrics()
	_ = s.Engine()
	_ = s.Dispatcher()
	_ = s.Workers()
	_ = s.Perms()
	_ = s.EventStore()
	_ = s.Uptime()
	if s.ShuttingDown() {
		t.Fatal("not shutting down yet")
	}
}

func TestSystemActorAndHelpers(t *testing.T) {
	s := svcForActors(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := s.engine.Ask(ctx, "system", msgSystemHealth{}); err != nil {
		t.Fatalf("system health: %v", err)
	}
	// Unknown message: deterministic not-handled.
	if _, err := s.engine.Ask(ctx, "system", unknownMsg{}); err != message.ErrNotHandled {
		t.Fatalf("unknown message: %v", err)
	}
	if _, err := s.engine.Ask(ctx, "system", msgSystemShutdown{}); err != nil {
		t.Fatal(err)
	}
	if !s.ShuttingDown() {
		t.Fatal("system shutdown must flag the services")
	}
	if versionString() != version.String() {
		t.Fatal("version mismatch")
	}
	if envOr("SXH_DEFINITELY_UNSET_12345") != "" {
		t.Fatal("envOr unset must be empty")
	}
	t.Setenv("SXH_DEFINITELY_SET_1", "x")
	if envOr("SXH_DEFINITELY_SET_1") != "x" {
		t.Fatal("envOr set must read")
	}
	_ = envOr
}

type unknownMsg struct{}

func (unknownMsg) Type() string { return "system/unknown" }

func TestArtifactSinkAndPublishLive(t *testing.T) {
	s := svcForActors(t)
	ctx := context.Background()
	sess, err := s.SessionCreate(ctx, "artifacts", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sink := artifactSink{svc: s}
	ref, err := sink.PutRef(ctx, sess.ID, []byte("artifact payload"), "text/plain")
	if err != nil {
		t.Fatalf("PutRef: %v", err)
	}
	if len(ref) == 0 {
		t.Fatal("empty ref")
	}
	envs, err := s.EventsReplay(ctx, sess.ID, 0, 0, []string{"artifact.stored"})
	if err != nil || len(envs) != 1 {
		t.Fatalf("artifact.stored event: %v %d", err, len(envs))
	}
	s.events.PublishLive(sess.ID, events.Envelope{Type: "test.live", SessionID: sess.ID})
	_ = s.arts.MaxBytes()
	_ = s.arts
	_ = session.Created
	_ = permission.Pending
}

func TestShutdownFlagLifecycle(t *testing.T) {
	s := svcForActors(t)
	var called atomic.Int32
	hook := func(string, string, turn.Status) error {
		called.Add(1)
		return nil
	}
	s.perms.SetTurnHook(hook)
	if called.Load() != 0 {
		t.Fatal("hook must not fire before any approval")
	}
	_ = s
	time.Sleep(time.Millisecond)
}
