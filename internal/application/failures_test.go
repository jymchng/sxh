package application

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/attachment"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
)

// TestNewFailureMatrix covers startup failure branches.
func TestNewFailureMatrix(t *testing.T) {
	dir := t.TempDir()
	mk := func(mutate func(*config.Config)) *config.Config {
		cfg := config.Default()
		cfg.DataDir = dir
		cfg.Database.Path = filepath.Join(dir, "x.db")
		cfg.Socket.Path = filepath.Join(dir, "x.sock")
		cfg.HTTP.Enabled = false
		cfg.Artifacts.Dir = filepath.Join(dir, "art")
		cfg.Log.Level = "error"
		mutate(&cfg)
		return &cfg
	}
	ctx := context.Background()

	if _, err := New(ctx, mk(func(c *config.Config) { c.Providers.Default = "ghost" }), nil); err == nil {
		t.Fatal("invalid default provider must fail validation")
	}
	if _, err := New(ctx, mk(func(c *config.Config) { c.Database.Path = "" }), nil); err == nil {
		t.Fatal("empty db path must fail validation")
	}
	// Unwritable data dir (a file in place of a directory).
	badDir := filepath.Join(dir, "file")
	if err := writeFile(badDir, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, mk(func(c *config.Config) {
		c.DataDir = filepath.Join(badDir, "sub")
		c.Artifacts.Dir = filepath.Join(badDir, "art")
	}), nil); err == nil {
		t.Fatal("unwritable data dir must fail")
	}
	// Database in an unwritable directory.
	if _, err := New(ctx, mk(func(c *config.Config) {
		c.Database.Path = filepath.Join(badDir, "sub", "x.db")
	}), nil); err == nil {
		t.Fatal("unwritable database path must fail")
	}
	// Artifacts dir unwritable.
	if _, err := New(ctx, mk(func(c *config.Config) {
		c.Artifacts.Dir = filepath.Join(badDir, "sub", "art")
	}), nil); err == nil {
		t.Fatal("unwritable artifacts dir must fail")
	}
}

func TestServiceErrorPaths(t *testing.T) {
	s := svcForActors(t)
	ctx := context.Background()

	// Session create with an unwritable workspace (file in place).
	file := filepath.Join(t.TempDir(), "file")
	if err := writeFile(file, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionCreate(ctx, "bad-ws", filepath.Join(file, "ws"), ""); err == nil {
		t.Fatal("file workspace must fail")
	}
	// Empty name fails validation.
	if _, err := s.SessionCreate(ctx, "", filepath.Join(t.TempDir(), "ws"), ""); err == nil {
		t.Fatal("empty name must fail")
	}
	// Unknown session paths.
	if _, err := s.SessionUpdate(ctx, "ses_zzz", "n", nil); err == nil {
		t.Fatal("unknown session update must fail")
	}
	if _, err := s.SessionPause(ctx, "ses_zzz", true); err == nil {
		t.Fatal("unknown session pause must fail")
	}
	if _, err := s.SessionArchive(ctx, "ses_zzz"); err == nil {
		t.Fatal("unknown session archive must fail")
	}
	if err := s.SessionDelete(ctx, "ses_zzz"); err == nil {
		t.Fatal("unknown session delete must fail")
	}
	if _, err := s.SessionAttach(ctx, "ses_zzz", "c", "observer", attachment.Admin); err == nil {
		t.Fatal("unknown session attach must fail")
	}
	if _, err := s.SessionAttach(ctx, "ses_zzz", "c", "duke", attachment.Admin); err == nil {
		t.Fatal("unknown role must fail")
	}
	if _, err := s.TurnSubmit(ctx, "ses_zzz", "x", ""); err == nil {
		t.Fatal("unknown session submit must fail")
	}
	if _, err := s.TurnGet(ctx, "ses_zzz", "trn_zzz"); err == nil {
		t.Fatal("unknown turn get must fail")
	}
	if _, err := s.TurnCancel(ctx, "ses_zzz", "trn_zzz"); err == nil {
		t.Fatal("unknown turn cancel must fail")
	}
	// Turn submit with empty input fails validation.
	sess, err := s.SessionCreate(ctx, "errs", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TurnSubmit(ctx, sess.ID, "   ", ""); err == nil {
		t.Fatal("blank input must fail")
	}
	// Unknown provider in session config → submit fails and turn FAILED.
	stored, err := s.SessionGet(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Config["provider"] = "ghost"
	stored.Touch()
	if err := s.db.WithTx(ctx, func(tx *sqlTx) error {
		return s.repos.Sessions.UpdateTx(ctx, tx, stored)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TurnSubmit(ctx, sess.ID, "hello", ""); err == nil {
		t.Fatal("unknown provider must fail submit")
	}
	// The failed turn is durably recorded.
	turns, err := s.TurnList(ctx, sess.ID, 10)
	if err != nil || len(turns) == 0 || turns[0].Status != turn.Failed {
		t.Fatalf("failed turn not recorded: %v %+v", err, turns)
	}

	// ConversationGet unknown.
	if _, err := s.ConversationGet(ctx, "itm_zzz"); err == nil {
		t.Fatal("unknown item must fail")
	}

	// Audit with empty session is a no-op; with session it appends.
	s.events.Audit(event.ToolExecutionFailed, "", "trn", "t", nil)
	s.events.Audit(event.ToolExecutionFailed, sess.ID, "trn", "t", nil)
	if evs, _ := s.EventsReplay(ctx, sess.ID, 0, 0, []string{event.ToolExecutionFailed}); len(evs) != 1 {
		t.Fatalf("audit event: %d", len(evs))
	}
	// Checkpoint with an unmarshalable state still records {}.
	if err := s.events.Checkpoint(ctx, sess.ID, "trn_x", "model", make(chan int)); err != nil {
		t.Fatalf("checkpoint with bad state: %v", err)
	}
}

func writeFile(path, data string) error {
	return os.WriteFile(path, []byte(data), 0o644)
}

func TestPermSinkDurable(t *testing.T) {
	s := svcForActors(t)
	ctx := context.Background()
	sess, err := s.SessionCreate(ctx, "sink", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sink := s.events.PermSink()
	if err := sink.Durable(ctx, sess.ID, event.PermissionRequested, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if evs, _ := s.EventsReplay(ctx, sess.ID, 0, 0, []string{event.PermissionRequested}); len(evs) != 1 {
		t.Fatal("perm sink event missing")
	}
	sink.Ephemeral(ctx, sess.ID, event.AgentProgress, map[string]any{"x": 1})
}
