package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func echoVia(t *testing.T, p *Pool, key, text string) string {
	t.Helper()
	args, _ := json.Marshal(map[string]string{"text": text})
	res, err := p.CallTool(ctxT(t), key, "srv", "echo", args)
	if err != nil {
		t.Fatalf("echo %q through %q: %v", text, key, err)
	}
	return strings.TrimPrefix(ContentText(res.Content), "echo: ")
}

// ENV-05: a stdio server runs once per session (Claude Code starts its
// stdio servers in each session's process), with that session's
// variables; a remote server stays one connection per server set.
func TestPoolRunsStdioServerPerSession(t *testing.T) {
	// The test may run inside a session of its own.
	for _, k := range []string{"CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS", "EXTRA"} {
		t.Setenv(k, "")
	}
	ws := t.TempDir()
	p := NewPool(PoolOptions{SessionEnv: func(sid string) []string {
		if sid == "" {
			return []string{"CLAUDECODE=1"}
		}
		return []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=" + sid, "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS=" + sid}
	}})
	defer p.Close()
	p.Register(ws, stdioConfig("srv"))
	a, b := SessionKey(ws, "sess-a"), SessionKey(ws, "sess-b")
	if WorkspaceDir(a) != ws || BaseKey(a) != ws || KeySession(a) != "sess-a" {
		t.Fatalf("session key parts: %q %q %q", WorkspaceDir(a), BaseKey(a), KeySession(a))
	}

	pidA, pidB := echoVia(t, p, a, "$pid"), echoVia(t, p, b, "$pid")
	if pidA == pidB || pidA == "" {
		t.Fatalf("two sessions share one process (pid %s and %s)", pidA, pidB)
	}
	if got := echoVia(t, p, a, "$pid"); got != pidA {
		t.Fatalf("session a's second call ran in pid %s, want %s", got, pidA)
	}
	for key, sid := range map[string]string{a: "sess-a", b: "sess-b"} {
		if got := echoVia(t, p, key, "$env:CLAUDE_CODE_SESSION_ID"); got != sid {
			t.Errorf("%s: CLAUDE_CODE_SESSION_ID = %q", sid, got)
		}
		if got := echoVia(t, p, key, "$env:CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS"); got != sid {
			t.Errorf("%s: CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS = %q", sid, got)
		}
		if got := echoVia(t, p, key, "$env:CLAUDE_PROJECT_DIR"); got != ws {
			t.Errorf("%s: CLAUDE_PROJECT_DIR = %q, want %q", sid, got, ws)
		}
	}
	// The set's own key has a process of its own, without a session.
	if got := echoVia(t, p, ws, "$env:CLAUDE_CODE_SESSION_ID"); got != "" {
		t.Errorf("set key: CLAUDE_CODE_SESSION_ID = %q", got)
	}

	// States through a session key show the session's process.
	sts := p.States(a)
	if len(sts) != 1 || sts[0].Status != StatusConnected || sts[0].Workspace != a {
		t.Fatalf("States(a) = %+v", sts)
	}
	if sts := p.States(ws); len(sts) != 1 {
		t.Fatalf("States(ws) = %+v, want the set's one entry", sts)
	}

	// A session that ends stops its process only.
	p.DropSession("sess-a")
	if st, _ := p.State(a, "srv"); st.Status != StatusIdle {
		t.Fatalf("after DropSession, a = %s, want a fresh idle instance", st.Status)
	}
	if got := echoVia(t, p, b, "$pid"); got != pidB {
		t.Fatalf("session b's process changed (%s, was %s)", got, pidB)
	}
	if got := echoVia(t, p, a, "$pid"); got == pidA {
		t.Fatalf("session a reuses its stopped process %s", got)
	}

	// A changed definition restarts every session's process.
	cfg := stdioConfig("srv")
	cfg.Env["EXTRA"] = "1"
	p.Register(ws, cfg)
	if got := echoVia(t, p, b, "$env:EXTRA"); got != "1" {
		t.Fatalf("session b runs the old definition (EXTRA=%q)", got)
	}
	// Removing the server removes every session's process.
	p.Remove(ws, "srv")
	if _, ok := p.State(b, "srv"); ok {
		t.Fatal("session b still has the removed server")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(p.instances("", "", "")) > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if n := len(p.instances("", "", "")); n != 0 {
		t.Fatalf("%d session instances left after Remove", n)
	}
}
