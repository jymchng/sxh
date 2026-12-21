// Package resilience simulates crashes and restarts against the real
// storage layer: interrupted executions, stuck outbox rows, stale worker
// records and approvals that must survive daemon restarts. External
// operations are never blindly re-run (see docs/architecture.md).
package resilience

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/domain/worker"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// seedCrashedState writes the durable residue of a daemon crash: a
// RUNNING turn, a busy worker, an expired lease and undelivered outbox
// rows — as if the process died mid-flight.
func seedCrashedState(t *testing.T, dir string) *sqlite.Repos {
	t.Helper()
	db, err := sqlite.Open(context.Background(), filepath.Join(dir, "crash.db"), time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	repos := sqlite.NewRepos(db)

	sess := session.New("crashed", filepath.Join(dir, "ws"))
	if err := db.WithTx(context.Background(), func(tx *sqlite.Tx) error {
		return repos.Sessions.InsertTx(context.Background(), tx, sess)
	}); err != nil {
		t.Fatal(err)
	}
	tr := turn.New(sess.ID, "interrupt me")
	_ = tr.Transition(turn.Running)
	// Crashes already made this turn resume MaxTurnResumes times: this
	// crash interrupts it (a fresh turn is resumed, see
	// TestCrashResumesTurnAndReportsInterruptedCalls).
	tr.Metadata[application.MetaResumeCount] = strconv.Itoa(application.MaxTurnResumes)
	w := worker.New("embedded")
	_ = w.Transition(worker.Busy)
	w.CurrentExecution = tr.ID

	err = db.WithTx(context.Background(), func(tx *sqlite.Tx) error {
		if err := repos.Turns.InsertTx(context.Background(), tx, tr); err != nil {
			return err
		}
		sess.Touch() // optimistic version must advance past the insert
		if err := repos.Sessions.UpdateTx(context.Background(), tx, sess); err != nil {
			return err
		}
		if err := repos.Workers.UpsertTx(context.Background(), tx, w); err != nil {
			return err
		}
		if _, err := repos.Events.AppendTx(context.Background(), tx, sess.ID,
			events.NewEvent{Type: event.TurnStarted, Version: 1, Payload: []byte(`{}`)}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_ = repos
	return repos
}

func TestCrashRecoveryInterruptsSafelyAndFlushesOutbox(t *testing.T) {
	dir := t.TempDir()
	seedCrashedState(t, dir)

	cfg := config.Default()
	noTitle := false // no session title request taking a scripted step (daemontest does the same)
	cfg.Agents.AutoName = &noTitle
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "crash.db")
	cfg.Socket.Path = filepath.Join(dir, "r.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"

	// "Restart" the daemon over the crashed state.
	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatalf("restart: %v", err)
	}

	// The RUNNING turn must be INTERRUPTED — not re-run.
	var got *turn.Turn
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list, err := app.TurnList(context.Background(), "", 100)
		_ = list
		if err == nil {
			break
		}
	}
	// TurnList requires a session id; load via the store instead.
	sessList, err := app.SessionList(context.Background(), nil, 10)
	if err != nil || len(sessList) != 1 {
		t.Fatalf("sessions: %v", err)
	}
	waitFor(t, 3*time.Second, "turn interrupted", func() bool {
		turns, err := app.TurnList(context.Background(), sessList[0].ID, 10)
		if err != nil || len(turns) != 1 {
			return false
		}
		got = turns[0]
		return got.Status == turn.Interrupted
	})
	if got == nil || got.Metadata[application.MetaInterruptedBy] != application.InterruptedByCrash ||
		!strings.HasPrefix(got.Error, fmt.Sprintf("Interrupted · sxh-daemon stopped unexpectedly %d times", application.MaxTurnResumes+1)) {
		t.Fatalf("crash-loop interruption = %+v", got)
	}

	// The durable log records the interruption with a monotonic sequence.
	envs, err := app.EventsReplay(context.Background(), sessList[0].ID, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]bool{}
	prev := int64(0)
	for _, env := range envs {
		if env.Sequence <= prev {
			t.Fatalf("sequence order violated at %d", env.Sequence)
		}
		prev = env.Sequence
		types[env.Type] = true
	}
	if !types[event.TurnInterrupted] {
		t.Fatalf("turn.interrupted missing: %v", types)
	}

	// The outbox rows (turn.started + turn.interrupted) get delivered by
	// the restarted dispatcher — subscribe and observe them live.
	stream, err := app.EventsSubscribe(context.Background(), sessList[0].ID, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	seenOutboxDelivery := false
	deadline2 := time.After(3 * time.Second)
	for !seenOutboxDelivery {
		select {
		case env := <-streamLive(stream):
			if env.Type == event.TurnStarted {
				seenOutboxDelivery = true
			}
		case <-deadline2:
			t.Fatal("outbox rows not delivered after restart")
		}
	}

	// The worker left BUSY is marked FAILED (its execution interrupted).
	workers, err := app.WorkersList(context.Background())
	if err != nil || len(workers) != 1 || workers[0].Status != worker.Failed {
		t.Fatalf("worker recovery: %v %+v", err, workers)
	}

	_ = app.Close(context.Background())
}

// streamLive exposes the stream channel shape used above.
func streamLive(s interface {
	Next(ctx context.Context) (events.Envelope, error)
}) <-chan events.Envelope {
	ch := make(chan events.Envelope, 1)
	go func() {
		env, err := s.Next(context.Background())
		if err == nil {
			ch <- env
		}
	}()
	return ch
}

func waitFor(t *testing.T, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func startDaemon(t *testing.T, dir string, opts ...func(*config.Config)) *application.Services {
	t.Helper()
	cfg := config.Default()
	noTitle := false // no session title request taking a scripted step (daemontest does the same)
	cfg.Agents.AutoName = &noTitle
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "daemon.db")
	cfg.Socket.Path = filepath.Join(dir, "d.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	cfg.Workers.RespawnDelay = 0 // resume at once (the 10 s respawn delay has its own test)
	for _, o := range opts {
		o(&cfg)
	}
	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// TestRestartCancelsOrphanedApprovals is the B3/B4 regression test: an
// approval whose requesting execution died with the daemon must not stay
// PENDING (nothing waits for it any more). After a restart the approval
// is CANCELLED with a durable permission.cancelled event, the turn is
// INTERRUPTED, the session is freed (IDLE, no current turn) and accepts a
// new turn; deciding the stale approval is a conflict.
func TestRestartCancelsOrphanedApprovals(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	cfg := config.Default()
	noTitle := false // no session title request taking a scripted step (daemontest does the same)
	cfg.Agents.AutoName = &noTitle
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "daemon.db")
	cfg.Socket.Path = filepath.Join(dir, "d2.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	cfg.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Write"}, Effect: "ask"}}
	app2, err := application.New(ctx, &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}

	fk2, _ := app2.Providers().Get("fake")
	fk2.(*fake.Fake).SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Write", Args: []byte(`{"path":"x","content":"y"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)

	sess, err := app2.SessionCreate(ctx, "approval-crash", filepath.Join(dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := app2.TurnSubmit(ctx, sess.ID, "write a file", "")
	if err != nil {
		t.Fatal(err)
	}
	var approval *permission.Request
	waitFor(t, 5*time.Second, "pending approval", func() bool {
		list, err := app2.ApprovalsList(ctx, sess.ID, "PENDING")
		if err != nil || len(list) != 1 {
			return false
		}
		approval = list[0]
		return true
	})
	// B9: the approval carries the call context.
	if approval.CallID != "c1" || !strings.Contains(string(approval.Input), `"path":"x"`) || approval.Summary == "" {
		t.Fatalf("approval context missing: %+v", approval)
	}

	_ = app2.Close(ctx)
	app3, err := application.New(ctx, &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer app3.Close(ctx)

	got, err := app3.ApprovalGet(ctx, approval.ID)
	if err != nil || got.State != permission.Cancelled {
		t.Fatalf("orphaned approval must be CANCELLED after restart: %v %+v", err, got)
	}
	if _, err := app3.ApprovalDecide(ctx, approval.ID, "admin", true, "late"); err == nil || !errors.Is(err, application.ErrConflict) {
		t.Fatalf("deciding a cancelled approval must conflict: %v", err)
	}
	envs, err := app3.EventsReplay(ctx, sess.ID, 0, 1000, []string{event.PermissionCancelled, event.TurnInterrupted})
	if err != nil {
		t.Fatal(err)
	}
	var sawCancel, sawInterrupt bool
	for _, e := range envs {
		switch e.Type {
		case event.PermissionCancelled:
			sawCancel = strings.Contains(string(e.Payload), approval.ID) && strings.Contains(string(e.Payload), "daemon restart")
		case event.TurnInterrupted:
			sawInterrupt = strings.Contains(string(e.Payload), tr.ID)
		}
	}
	if !sawCancel || !sawInterrupt {
		t.Fatalf("missing durable recovery events (cancel=%v interrupt=%v): %+v", sawCancel, sawInterrupt, envs)
	}
	gotTurn, err := app3.TurnGet(ctx, sess.ID, tr.ID)
	if err != nil || gotTurn.Status != turn.Interrupted {
		t.Fatalf("turn must be INTERRUPTED: %v %+v", err, gotTurn)
	}
	gotSess, err := app3.SessionGet(ctx, sess.ID)
	if err != nil || gotSess.CurrentTurnID != "" || gotSess.Status != session.Idle {
		t.Fatalf("session must be freed (IDLE, no current turn): %v %+v", err, gotSess)
	}

	// The freed session accepts and completes a new turn.
	fk3, _ := app3.Providers().Get("fake")
	fk3.(*fake.Fake).SetSteps(fake.TextStep{Chunks: []string{"fresh"}})
	tr2, err := app3.TurnSubmit(ctx, sess.ID, "again", "")
	if err != nil {
		t.Fatalf("freed session must accept a new turn: %v", err)
	}
	waitFor(t, 5*time.Second, "second turn completes", func() bool {
		got, err := app3.TurnGet(ctx, sess.ID, tr2.ID)
		return err == nil && got.Status == turn.Completed
	})
	// Cancelling the interrupted turn finalizes it.
	if c, err := app3.TurnCancel(ctx, sess.ID, tr.ID); err != nil || c.Status != turn.Cancelled {
		t.Fatalf("cancel interrupted turn: %v %+v", err, c)
	}
}

// seedCrashedTurn writes a session whose agent turn was in the middle of
// a tool round when the daemon died: the model asked for a shell command
// (not safe to run twice) and a file read (read-only); neither has a
// result. A crash leaves the turn RUNNING and the session ACTIVE.
func seedCrashedTurn(t *testing.T, dbPath, ws string) (sessionID, turnID string) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, dbPath, time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	repos := sqlite.NewRepos(db)
	sess := session.New("crashed-turn", ws)
	tr := turn.New(sess.ID, "run the build and read notes.txt")
	tr.Metadata["source"] = "user"
	_ = tr.Transition(turn.Running)
	tr.ExecutionID = tr.ID
	user, _ := conversation.NewUserMessage(sess.ID, tr.ID, tr.Input)
	shell, _ := conversation.New(sess.ID, tr.ID, conversation.ToolCall, []byte(`{"call_id":"c1","name":"Bash","arguments":{"command":"echo ran >> side-effect.txt"},"response_id":"r1"}`))
	read, _ := conversation.New(sess.ID, tr.ID, conversation.ToolCall, []byte(`{"call_id":"c2","name":"Read","arguments":{"path":"notes.txt"},"response_id":"r1"}`))
	if err := db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if err := repos.Sessions.InsertTx(ctx, tx, sess); err != nil {
			return err
		}
		if err := repos.Turns.InsertTx(ctx, tx, tr); err != nil {
			return err
		}
		for _, it := range []*conversation.Item{user, shell, read} {
			if err := repos.Items.AppendTx(ctx, tx, it); err != nil {
				return err
			}
		}
		_ = sess.Transition(session.Active)
		sess.CurrentTurnID = tr.ID
		return repos.Sessions.UpdateTx(ctx, tx, sess)
	}); err != nil {
		t.Fatal(err)
	}
	return sess.ID, tr.ID
}

// TestCrashResumesTurnAndReportsInterruptedCalls (ARCH-18): the next
// daemon resumes a turn a crash cut off. The shell call that may have
// run is reported to the model as interrupted (never run again); the
// read-only call runs again; the turn then continues to completion.
func TestCrashResumesTurnAndReportsInterruptedCalls(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("remember the milk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sid, tid := seedCrashedTurn(t, filepath.Join(dir, "daemon.db"), ws)

	app := startDaemon(t, dir)
	defer app.Close(ctx)
	var got *turn.Turn
	waitFor(t, 10*time.Second, "resumed turn completed", func() bool {
		cur, err := app.TurnGet(ctx, sid, tid)
		got = cur
		return err == nil && cur.Status == turn.Completed
	})
	if got.Metadata[application.MetaResumeCount] != "1" {
		t.Fatalf("resume count = %q", got.Metadata[application.MetaResumeCount])
	}
	if _, err := os.Stat(filepath.Join(ws, "side-effect.txt")); err == nil {
		t.Fatal("the interrupted shell call ran again")
	}
	items, err := app.ConversationList(ctx, sid, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	results := map[string]string{}
	for _, it := range items {
		if it.Type != conversation.ToolResult {
			continue
		}
		var c struct {
			CallID string `json:"call_id"`
			Output any    `json:"output"`
		}
		_ = it.Decode(&c)
		results[c.CallID] = fmt.Sprint(c.Output)
	}
	if results["c1"] != agent.SessionEndedText { // Claude Code 2.1.353's text for a call whose session ended under it
		t.Fatalf("c1 result = %q", results["c1"])
	}
	if !strings.Contains(results["c2"], "remember the milk") {
		t.Fatalf("c2 (read-only, run again) result = %q", results["c2"])
	}
	envs, err := app.EventsReplay(ctx, sid, 0, 1000, []string{event.TurnResumed})
	if err != nil || len(envs) != 1 {
		t.Fatalf("turn.resumed: %v %+v", err, envs)
	}
	var p struct {
		Reason      string   `json:"reason"`
		Count       int      `json:"resume_count"`
		Interrupted []string `json:"interrupted_calls"`
		Rerun       []string `json:"rerun_calls"`
	}
	_ = json.Unmarshal(envs[0].Payload, &p)
	if p.Reason != application.ResumeCrash || p.Count != 1 || len(p.Interrupted) != 1 || p.Interrupted[0] != "c1" || len(p.Rerun) != 1 || p.Rerun[0] != "c2" {
		t.Fatalf("turn.resumed payload = %s", envs[0].Payload)
	}
	sess, err := app.SessionGet(ctx, sid)
	if err != nil || sess.CurrentTurnID != "" || sess.Status != session.Idle {
		t.Fatalf("session after the resumed turn: %v %+v", err, sess)
	}
}

// TestCrashResumeWaitsAndSendsClaudeCodesResumePrompt (hubfollow): as
// Claude Code 2.1.351 respawns a background worker that exited
// unexpectedly after 10 s with CLAUDE_CODE_RESUME_PROMPT, a turn the
// crash cut off waits daemon.workers.respawnDelay (its row reads `exit
// -1; respawning` under Working meanwhile: tests/tui
// TestHubRespawnsACrashedTurnLikeClaudeCode), then goes on; having made
// progress, it gets Claude Code's resume prompt after its tool results,
// a context item only the model reads.
func TestCrashResumeWaitsAndSendsClaudeCodesResumePrompt(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("remember the milk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sid, tid := seedCrashedTurn(t, filepath.Join(dir, "daemon.db"), ws)

	start := time.Now()
	app := startDaemon(t, dir, func(c *config.Config) { c.Workers.RespawnDelay = config.Duration(1500 * time.Millisecond) })
	defer app.Close(ctx)
	if !app.Respawning(sid) {
		t.Fatal("the crashed turn does not wait for the respawn delay")
	}
	waitFor(t, 15*time.Second, "resumed turn completed", func() bool {
		cur, err := app.TurnGet(ctx, sid, tid)
		return err == nil && cur.Status == turn.Completed
	})
	if d := time.Since(start); d < 1500*time.Millisecond {
		t.Fatalf("resumed after %v, before the respawn delay", d)
	}
	if app.Respawning(sid) {
		t.Fatal("still respawning after the resume")
	}
	items, err := app.ConversationList(ctx, sid, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	lastResult, resumeAt := -1, -1
	for i, it := range items {
		switch it.Type {
		case conversation.ToolResult:
			lastResult = i
		case conversation.Context:
			var c struct{ Text, Source string }
			_ = it.Decode(&c)
			if c.Source == agent.ContextSourceResume {
				if c.Text != agent.RespawnResumePrompt {
					t.Fatalf("resume prompt %q", c.Text)
				}
				resumeAt = i
			}
		}
	}
	if resumeAt < 0 || resumeAt < lastResult {
		t.Fatalf("resume prompt at %d, last tool result at %d", resumeAt, lastResult)
	}
	// The model reads it, after the tool results (in their user message,
	// as Claude Code's meta user message follows them).
	fk, _ := app.Providers().Get("fake")
	reqs := fk.(*fake.Fake).Requests()
	if len(reqs) == 0 {
		t.Fatal("no model call after the resume")
	}
	var toolMsg string
	for _, m := range reqs[len(reqs)-1].Messages {
		if m.Role == "tool" {
			toolMsg = fmt.Sprint(m.Blocks)
		}
	}
	if i := strings.Index(toolMsg, "Continue from where you left off."); i < 0 || i < strings.Index(toolMsg, "remember the milk") {
		t.Fatalf("the resume prompt does not follow the tool results: %s", toolMsg)
	}
	cur, _ := app.TurnGet(ctx, sid, tid)
	if cur.Metadata[application.MetaResumedAt] == "" || cur.Metadata[application.MetaFastCrashes] != "0" {
		t.Fatalf("turn metadata %+v", cur.Metadata)
	}
}

// TestCrashLoopWithinSecondsIsNotResumedAgain (hubfollow): as Claude
// Code 2.1.351 gives up on a worker that crashed within 5 s of its start
// three times in a row, a turn lost within FastCrashWindow of its last
// resume for the third time in a row ends INTERRUPTED with the
// fast-crash notice.
func TestCrashLoopWithinSecondsIsNotResumedAgain(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "daemon.db")
	sid, tid := seedCrashedTurn(t, dbPath, ws)

	// Two fast crashes already; the turn resumed a moment ago and the
	// session's last event came right after.
	db, err := sqlite.Open(ctx, dbPath, time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	repos := sqlite.NewRepos(db)
	tr, err := repos.Turns.GetTx(ctx, db.SQL(), tid)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	tr.Metadata[application.MetaResumeCount] = "2"
	tr.Metadata[application.MetaFastCrashes] = strconv.Itoa(application.FastCrashLimit - 1)
	tr.Metadata[application.MetaResumedAt] = now.Add(-time.Second).Format(time.RFC3339Nano)
	if err := db.WithTx(ctx, func(tx *sqlite.Tx) error { return repos.Turns.UpdateTx(ctx, tx, tr) }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO events (id, session_id, type, sequence, occurred_at) VALUES ('ev-fast', ?, 'turn.status_changed', 999, ?)`, sid, now.UnixNano()); err != nil {
		t.Fatal(err)
	}
	db.Close()

	app := startDaemon(t, dir)
	defer app.Close(ctx)
	got, err := app.TurnGet(ctx, sid, tid)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != turn.Interrupted || !strings.Contains(got.Error, "within 5s of resuming this turn, 3 times in a row") {
		t.Fatalf("turn %s %q", got.Status, got.Error)
	}
}
