package application

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/observability"
)

// HUB-03: a stop interrupts the turns that ran even when a worker's
// report did not reach its session actor before the actors stopped (a
// race seen in ci on TestHubDaemonStopReadsStoppedLikeClaudeCode): the
// turn reads INTERRUPTED by the daemon's shutdown, so the next daemon
// does not take it for a crash and resume it. A planned restart leaves
// it for the next daemon to resume.
func TestStopInterruptsLeftoverTurns(t *testing.T) {
	for _, handover := range []bool{false, true} {
		dir := t.TempDir()
		cfg := config.Default()
		cfg.DataDir = dir
		cfg.Database.Path = filepath.Join(dir, "wb.db")
		cfg.Socket.Path = filepath.Join(dir, "wb.sock")
		cfg.HTTP.Enabled = false
		cfg.Artifacts.Dir = filepath.Join(dir, "art")
		cfg.Log.Level = "error"
		ctx := context.Background()
		s, err := New(ctx, &cfg, observability.NewNopLogger())
		if err != nil {
			t.Fatal(err)
		}
		sess, err := s.SessionCreate(ctx, "stop", filepath.Join(dir, "ws"), "")
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		running := turn.New(sess.ID, "hold")
		running.Status, running.StartedAt = turn.Running, &now
		queued := turn.New(sess.ID, "later")
		queued.Status = turn.Queued
		for _, tr := range []*turn.Turn{running, queued} {
			if err := s.repos.Turns.InsertTx(ctx, s.db.SQL(), tr); err != nil {
				t.Fatal(err)
			}
		}
		s.handover.Store(handover)
		if err := s.Close(ctx); err != nil {
			t.Fatal(err)
		}

		s2, err := New(ctx, &cfg, observability.NewNopLogger())
		if err != nil {
			t.Fatal(err)
		}
		got, err := s2.repos.Turns.GetTx(ctx, s2.db.SQL(), running.ID)
		if err != nil {
			t.Fatal(err)
		}
		q, err := s2.repos.Turns.GetTx(ctx, s2.db.SQL(), queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		_ = s2.Close(ctx)
		if handover {
			if got.Status != turn.Running {
				t.Errorf("planned restart: the turn is %s (%q), want RUNNING for the next daemon to resume", got.Status, got.Error)
			}
		} else if got.Status != turn.Interrupted || got.Error != agents.InterruptedByShutdown {
			t.Errorf("stop: the turn is %s (%q), want INTERRUPTED (%q)", got.Status, got.Error, agents.InterruptedByShutdown)
		}
		// A queued turn never ran: the stop leaves it (the next daemon
		// starts it).
		if q.Status == turn.Interrupted {
			t.Errorf("handover=%v: the queued turn was interrupted (%q)", handover, q.Error)
		}
	}
}

// HUB-03: the end of the daemon's context (its signal context: SIGTERM)
// does not cancel the running executions; Close does, after it marks
// the shutdown, so their turns read INTERRUPTED by the daemon's
// shutdown, not CANCELLED (ci 50459026221: the signal cancelled them
// before Close ran).
func TestSignalLeavesExecutionsToClose(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "wb.db")
	cfg.Socket.Path = filepath.Join(dir, "wb.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "art")
	cfg.Log.Level = "error"
	sig, cancel := context.WithCancelCause(context.Background())
	s, err := New(sig, &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	cancel(errors.New("terminated signal received"))
	if err := s.execCtx.Err(); err != nil {
		t.Fatalf("the signal cancelled the executions before Close: %v", context.Cause(s.execCtx))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.execCtx.Err() == nil || !s.ShuttingDown() {
		t.Fatal("Close did not cancel the executions")
	}
}
