package state

import (
	"testing"
	"time"
)

func TestUsageAccumulates(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	if s.Usage().Known {
		t.Fatal("usage known before any usage.recorded")
	}
	ch := s.Apply(durable(12, "usage.recorded", obj{"turn_id": "t1", "iteration": 1, "provider": "anthropic", "model": "m-2",
		"input_tokens": 1000, "output_tokens": 50, "cache_read_tokens": 200, "cache_write_tokens": 10, "duration_ms": 1500}))
	if !ch.Usage || !ch.Turns {
		t.Errorf("change = %+v", ch)
	}
	s.Apply(durable(13, "usage.recorded", obj{"turn_id": "t1", "iteration": 2, "input_tokens": 1300, "output_tokens": 70,
		"cache_read_tokens": 1000, "duration_ms": 500}))
	u := s.Usage()
	want := Usage{Known: true, Input: 2300, Output: 120, CacheRead: 1200, CacheWrite: 10, Calls: 2, DurationMs: 2000,
		LastInput: 2300, LastModel: "m-2", LastProvide: "anthropic", LastCallInput: 1300, LastCallOutput: 70, LastCallCacheRead: 1000}
	if u != want {
		t.Errorf("session usage = %+v\nwant %+v", u, want)
	}
	if tu := s.Turn("t1").Usage; tu != want {
		t.Errorf("turn usage = %+v", tu)
	}
	if s.Model() != "m-2" || s.Provider() != "anthropic" || s.Turn("t1").Model != "m-2" {
		t.Errorf("model/provider = %q/%q", s.Model(), s.Provider())
	}
	// Usage for a turn the mirror does not know still counts for the session.
	s.Apply(durable(14, "usage.recorded", obj{"turn_id": "t9", "input_tokens": 1, "output_tokens": 1}))
	if s.Usage().Calls != 3 || s.Turn("t9") != nil {
		t.Errorf("unknown-turn usage: %+v", s.Usage())
	}
}

// PERM-34: an auto mode classifier call counts in the session's totals
// and leaves the session's model, the context size and the turn's own
// count alone.
func TestUsageOfAutoModeClassifier(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.Apply(durable(12, "usage.recorded", obj{"turn_id": "t1", "provider": "anthropic", "model": "m-2", "input_tokens": 1000, "output_tokens": 50}))
	ch := s.Apply(durable(13, "usage.recorded", obj{"turn_id": "t1", "provider": "other", "model": "classifier", "input_tokens": 400,
		"output_tokens": 5, "purpose": "auto_mode"}))
	if !ch.Usage || ch.Turns {
		t.Errorf("change = %+v", ch)
	}
	u := s.Usage()
	if u.Input != 1400 || u.Output != 55 || u.Calls != 2 || u.LastInput != 1000 || u.LastModel != "m-2" || u.LastProvide != "anthropic" {
		t.Errorf("session usage = %+v", u)
	}
	if tu := s.Turn("t1").Usage; tu.Output != 50 || tu.Calls != 1 {
		t.Errorf("turn usage = %+v", tu)
	}
	if s.Model() != "m-2" || s.Provider() != "anthropic" {
		t.Errorf("model/provider = %q/%q", s.Model(), s.Provider())
	}
}

func TestUsageUnknownWithoutRecords(t *testing.T) {
	s := loaded(t, 10)
	applyAll(t, s,
		durable(11, "turn.started", obj{"turn_id": "t1"}),
		durable(12, "agent.started", obj{"turn_id": "t1", "model": "m"}),
		durable(13, "turn.completed", obj{"turn_id": "t1", "status": TurnCompleted}),
	)
	if s.Usage().Known || s.Turn("t1").Usage.Known {
		t.Error("usage known without usage.recorded (plan D19: totals only from records)")
	}
	// A malformed record is dropped.
	if ch := s.Apply(durable(14, "usage.recorded", "not an object")); ch.Any() || s.Usage().Known {
		t.Errorf("malformed usage: %+v", ch)
	}
}

func TestConfigChanged(t *testing.T) {
	s := loaded(t, 10)
	ch := s.Apply(durable(11, "session.config_changed", obj{"changed": obj{
		"model": "m-3", "provider": "openai-compat", "permission_mode": "accept_edits", "max_tokens": 4096, "flags": obj{"a": true},
	}}))
	if !ch.Session {
		t.Errorf("change = %+v", ch)
	}
	cfg := s.Info().Config
	if s.Model() != "m-3" || s.Provider() != "openai-compat" || s.PermissionMode() != "accept_edits" {
		t.Errorf("model=%q provider=%q mode=%q", s.Model(), s.Provider(), s.PermissionMode())
	}
	if cfg["max_tokens"] != "4096" || cfg["flags"] != `{"a":true}` {
		t.Errorf("non-string values: %q %q", cfg["max_tokens"], cfg["flags"])
	}
	// null deletes the key; other keys stay.
	s.Apply(durable(12, "session.config_changed", obj{"changed": obj{"permission_mode": nil}}))
	if _, ok := s.Info().Config["permission_mode"]; ok || s.PermissionMode() != "" {
		t.Error("null did not delete permission_mode")
	}
	if s.Info().Config["model"] != "m-3" {
		t.Error("unrelated key lost")
	}
	if ch := s.Apply(durable(13, "session.config_changed", "garbage")); ch.Any() {
		t.Errorf("malformed config change = %+v", ch)
	}
	// Works on a session that was never loaded (nil config map).
	fresh := New()
	fresh.Apply(durable(1, "session.config_changed", obj{"changed": obj{"model": "x"}}))
	if fresh.Model() != "x" {
		t.Errorf("fresh model = %q", fresh.Model())
	}
}

// TOOL-54: workspace.moved (EnterWorktree, ExitWorktree) moves the
// session's workspace; the following shell.cwd_changed sets the cwd.
func TestWorkspaceMoved(t *testing.T) {
	s := loaded(t, 10)
	ch := s.Apply(durable(11, "workspace.moved", obj{"session_id": "ses_1", "action": "enter",
		"workspace_path": "/r/.sxh-worktrees/x", "previous": "/r", "cwd": "/r/.sxh-worktrees/x"}))
	s.Apply(durable(12, "shell.cwd_changed", obj{"session_id": "ses_1", "cwd": "/r/.sxh-worktrees/x"}))
	if !ch.Session || s.Info().WorkspacePath != "/r/.sxh-worktrees/x" {
		t.Fatalf("moved: %+v %q", ch, s.Info().WorkspacePath)
	}
	if _, ok := s.Info().Config[ConfigShellCwd]; ok {
		t.Errorf("cwd at the new root kept as shell.cwd: %v", s.Info().Config)
	}
	if ch := s.Apply(durable(13, "workspace.moved", "garbage")); ch.Any() {
		t.Errorf("malformed move = %+v", ch)
	}
}

func TestSessionStatusEvents(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "session.updated", obj{"session_id": "ses_1", "name": "renamed", "metadata": obj{"k": "v"}}))
	info := s.Info()
	if info.Name != "renamed" || info.Metadata["k"] != "v" || info.Status != "ACTIVE" || !info.UpdatedAt.Equal(at(11)) {
		t.Errorf("updated = %+v", info)
	}
	for i, typ := range []string{"session.paused", "session.resumed", "session.archived"} {
		status := map[string]string{"session.paused": "PAUSED", "session.resumed": "ACTIVE", "session.archived": "ARCHIVED"}[typ]
		s.Apply(durable(int64(12+i), typ, obj{"status": status}))
		if s.Info().Status != status || s.Info().Name != "renamed" {
			t.Errorf("%s: %+v", typ, s.Info())
		}
	}
}

func TestWorkers(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "worker.started", obj{"worker_id": "w2", "type": "agent", "status": "IDLE"}))
	s.Apply(durable(12, "worker.started", obj{"id": "w1", "status": "BUSY", "current_execution": "x1"}))
	s.Apply(durable(13, "worker.failed", obj{"worker_id": "w1", "status": "FAILED", "error": "oom"}))
	ws := s.Workers()
	if len(ws) != 2 || ws[0].ID != "w1" || ws[1].ID != "w2" {
		t.Fatalf("workers = %+v", ws)
	}
	if w := ws[0]; w.Status != "FAILED" || w.LastError != "oom" || w.CurrentExecution != "" || !w.CreatedAt.Equal(at(12)) || !w.UpdatedAt.Equal(at(13)) {
		t.Errorf("w1 = %+v", w)
	}
	if ws[1].Type != "agent" {
		t.Errorf("w2 = %+v", ws[1])
	}
	if ch := s.Apply(durable(14, "worker.stopped", obj{})); ch.Any() {
		t.Errorf("worker event without id = %+v", ch)
	}
	// Explicitly ignored durable events are handled (no Unhandled flag).
	for i, typ := range []string{"checkpoint.taken", "artifact.stored", "worker.heartbeat", "process.output", "agent.completed"} {
		if ch := s.Apply(durable(int64(15+i), typ, obj{})); ch.Unhandled || ch.Any() {
			t.Errorf("%s = %+v", typ, ch)
		}
	}
}

func TestConn(t *testing.T) {
	s := New()
	if s.Conn().State != ConnConnecting {
		t.Errorf("initial conn = %v", s.Conn().State)
	}
	if ch := s.SetConn(Conn{State: ConnConnected}); !ch.Conn || !ch.Any() {
		t.Errorf("SetConn change = %+v", ch)
	}
	// Losing the connection records when it was lost.
	before := time.Now()
	s.SetConn(Conn{State: ConnReconnecting, Err: "eof", Attempt: 1})
	since := s.Conn().Since
	if since.Before(before) || s.Conn().Err != "eof" {
		t.Errorf("lost: %+v", s.Conn())
	}
	// Further attempts keep the original loss time.
	s.SetConn(Conn{State: ConnReconnecting, Attempt: 2, RetryAt: at(5)})
	if !s.Conn().Since.Equal(since) || s.Conn().Attempt != 2 {
		t.Errorf("retry: %+v", s.Conn())
	}
	// An explicit loss time wins.
	s.SetConn(Conn{State: ConnConnected})
	s.SetConn(Conn{State: ConnClosed, Since: at(7)})
	if !s.Conn().Since.Equal(at(7)) {
		t.Errorf("explicit since = %v", s.Conn().Since)
	}
	names := map[ConnState]string{ConnConnecting: "connecting", ConnConnected: "connected", ConnReconnecting: "reconnecting", ConnClosed: "closed"}
	for st, want := range names {
		if st.String() != want {
			t.Errorf("%d.String() = %q", st, st.String())
		}
	}
}

func TestTouchAndRevisions(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(withItem(durable(11, "message.created", obj{"item_id": "i1"}), userItem("i1", "t1", 1, "hi")))
	it := s.Item("i1")
	r := it.Rev
	s.Touch(it)
	if it.Rev <= r {
		t.Errorf("Touch: %d -> %d", r, it.Rev)
	}
	s.Touch(nil) // no panic
	if s.Item("nope") != nil || s.Turn("nope") != nil || s.Approval("nope") != nil || s.Tool("nope") != nil || s.Stream("nope") != nil {
		t.Error("lookups of unknown ids should be nil")
	}
}
