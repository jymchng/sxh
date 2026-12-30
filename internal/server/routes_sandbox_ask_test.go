package server_test

// L3 tests of the sandbox proxy's question about a host off the allow
// list and of the monitor of refused file writes (owner decision
// 2026-12-09: both as Claude Code 2.1.337 has them).

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/pkg/client"
)

// Claude Code 2.1.349 (D349-43): a sandboxed command that tries a host
// nobody allowed fails at once (no question mid-command); the clients
// learn of it (sandbox.network_blocked) and offer a card after the
// turn, answered with sandbox.network.allow: for the session, or always
// (WebFetch(domain:<host>) in the project's local settings), and Claude
// is told it may retry.
func TestSandboxProxyAsksAboutHost(t *testing.T) {
	needSandbox(t)
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hello")) }))
	defer upstream.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "http://"))
	e := startE1(t, func(c *config.Config) {
		c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true
		c.Sandbox.Network.AllowedDomains = []string{"example.invalid"}
		c.Permissions.AllowBypass = true
	})
	ctx := context.Background()
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	// A trusted folder: its local settings file may take a rule.
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sub := e.d.App.Bus().Subscribe(e.sid, subscription.Ephemeral, 4096)
	defer sub.Unsubscribe()

	seq := 0
	// curl runs one Bash call fetching host.
	curl := func(host string) string {
		t.Helper()
		seq++
		name := fmt.Sprintf("net%d", seq)
		e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
			Name: name, Match: "^" + name,
			Steps: []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{toolCall("call_"+name, "Bash", map[string]any{
					// --noproxy '': the sandbox's NO_PROXY keeps loopback
					// addresses off the proxy.
					"command": "curl -s --noproxy '' -o /dev/null -w 'code=%{http_code}' http://" + host + ":" + port + "/"})}},
				{Text: []string{"done"}},
			},
		}}})
		tr, err := e.c.TurnSubmitWith(ctx, e.sid, name, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		e.waitTurn(tr.ID, "COMPLETED")
		return fmt.Sprint(e.lastShellResult()["output"])
	}
	// next waits for an ephemeral event of a type.
	next := func(typ string) json.RawMessage {
		t.Helper()
		for {
			sctx, stop := context.WithTimeout(ctx, 5*time.Second)
			env, ok := sub.Next(sctx)
			stop()
			if !ok {
				t.Fatalf("no %s event", typ)
			}
			if env.Type == typ {
				return env.Payload
			}
		}
	}

	// Refused at once: 403, the violation in the result, nobody asked,
	// and the event the card is drawn from.
	out := curl("127.0.0.1")
	line := "deny network-outbound 127.0.0.1:" + port + " (" + sandbox.WhyAskedAfterTurn + ")"
	if !strings.Contains(out, "code=403") || !strings.Contains(out, "<sandbox_violations>\n"+line+"\n</sandbox_violations>") {
		t.Fatalf("unlisted host: %q", out)
	}
	if pending, _ := apr.PermissionList(ctx, client.ApprovalListOptions{SessionID: e.sid, State: "PENDING"}); len(pending) != 0 {
		t.Fatalf("asked mid-command: %+v", pending)
	}
	var blocked struct {
		Host   string `json:"host"`
		Port   int    `json:"port"`
		TurnID string `json:"turn_id"`
		CallID string `json:"call_id"`
	}
	_ = json.Unmarshal(next("sandbox.network_blocked"), &blocked)
	if blocked.Host != "127.0.0.1" || fmt.Sprint(blocked.Port) != port || blocked.CallID != "call_net1" || blocked.TurnID == "" {
		t.Fatalf("sandbox.network_blocked: %+v", blocked)
	}
	st, err := e.c.SandboxStatus(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if st.ViolationsTotal != 1 || len(st.Violations) != 1 || st.Violations[0].Line != line || !strings.HasPrefix(st.Violations[0].Command, "curl ") {
		t.Fatalf("sandbox.status violations: %d %+v", st.ViolationsTotal, st.Violations)
	}

	// Ctrl+X O: for the session.
	if err := apr.Do(ctx, "sandbox.network.allow", map[string]any{"session_id": e.sid, "host": "127.0.0.1", "scope": "session"}, nil); err != nil {
		t.Fatal(err)
	}
	if out = curl("127.0.0.1"); !strings.Contains(out, "code=200") || strings.Contains(out, "sandbox_violations") {
		t.Fatalf("host allowed for the session: %q", out)
	}
	if st, err = e.c.SandboxStatus(ctx, e.sid); err != nil || strings.Join(st.Network.SessionHosts, ",") != "127.0.0.1" {
		t.Fatalf("sandbox.status network: %+v %v", st.Network, err)
	}

	// Ctrl+X Y: always, and Claude is told (a turn starts).
	if out = curl("localhost"); !strings.Contains(out, "code=403") {
		t.Fatalf("unlisted host: %q", out)
	}
	var res struct {
		TurnID string `json:"turn_id"`
	}
	if err := apr.Do(ctx, "sandbox.network.allow", map[string]any{"session_id": e.sid, "host": "localhost", "scope": "local", "retry": true}, &res); err != nil {
		t.Fatal(err)
	}
	if res.TurnID == "" {
		t.Fatal("no turn told Claude")
	}
	e.waitTurn(res.TurnID, "COMPLETED")
	// Claude Code 2.1.353 saves the answer as a SandboxNetworkAccess rule
	// (D353-101).
	raw, err := os.ReadFile(filepath.Join(e.ws, ".sxh", "settings.local.json"))
	if err != nil || !strings.Contains(string(raw), `"SandboxNetworkAccess(domain:localhost)"`) {
		t.Fatalf("settings.local.json: %s %v", raw, err)
	}
	if out = curl("localhost"); !strings.Contains(out, "code=200") {
		t.Fatalf("saved host: %q", out)
	}

	// Bypass mode answers by itself: Claude Code's `Ako`.
	bypass := "bypassPermissions"
	if _, err := apr.SessionConfigure(ctx, e.sid, client.ConfigureOptions{PermissionMode: &bypass}); err != nil {
		t.Fatalf("bypass mode: %v", err)
	}
	// Nothing listens on 127.0.0.2: the proxy lets the connection
	// through and answers 502, not its refusal (403).
	if out = curl("127.0.0.2"); !strings.Contains(out, "code=502") || strings.Contains(out, "sandbox_violations") {
		t.Fatalf("bypass mode: %q", out)
	}
}

// Claude Code 2.1.354 (D354-140): the notice that a sandboxed background
// command ended gives the number of sites the sandbox blocked for it.
// One the user is asked about after the turn is not among them, and
// neither is what another command, running at the same time, was refused.
func TestSandboxBackgroundNoticeCountsSites(t *testing.T) {
	needSandbox(t)
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	e := startE1(t, func(c *config.Config) {
		c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true
		c.Sandbox.Network.DeniedDomains = []string{"*.denied.invalid"}
	})
	bg := func(name, cmd string) {
		e.shell(map[string]any{"command": cmd, "description": name, "run_in_background": true})
	}
	get := func(host string) string { return "curl -s -o /dev/null http://" + host + "/; " }
	go1 := filepath.Join(e.ws, "go1")
	bg("first", "until [ -e go1 ]; do sleep 0.1; done; "+get("a.denied.invalid")+get("a.denied.invalid:8080")+get("b.denied.invalid")+get("asked.invalid"))
	bg("none", "true")
	e.waitNotice("system", `<summary>Background command "none" completed (exit code 0)</summary>`)
	// Another command starts, and is refused a site, while the first runs.
	// The first goes on once that turn is over: its notice, taken inside
	// the turn, would end the script of e.run.
	if out := e.run(get("c.denied.invalid") + "true"); !strings.Contains(out, "c.denied.invalid:80") {
		t.Fatalf("the other command: %q", out)
	}
	if err := os.WriteFile(go1, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.waitNotice("system", `<summary>Background command "first" completed (exit code 0); the sandbox blocked 2 sites</summary>`)
	bg("one", get("a.denied.invalid")+"exit 3")
	e.waitNotice("system", `<summary>Background command "one" failed with exit code 3; the sandbox blocked 1 site</summary>`)
	var sites []float64
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 5000, []string{"process.exited"})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		var p map[string]any
		_ = json.Unmarshal(ev.Payload, &p)
		n, _ := p["sandbox_blocked_sites"].(float64)
		sites = append(sites, n)
	}
	if fmt.Sprint(sites) != "[0 2 1]" {
		t.Fatalf("process.exited sandbox_blocked_sites: %v", sites)
	}
}

// The monitor of refused file writes: a write the sandbox's mounts
// refuse is a violation "deny <syscall> <path>" in sandbox.status (not
// in the command's result on Linux, as in Claude Code 2.1.351).
func TestSandboxReportsRefusedWrites(t *testing.T) {
	needSandbox(t)
	if !sandbox.ObserveSupported() {
		t.Skip("no monitor of refused writes on this machine")
	}
	outside := t.TempDir()
	e := startE1(t, func(c *config.Config) {
		c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true
	})
	out := e.run("echo hi > inside.txt; (echo x > " + outside + "/f) 2>/dev/null || echo refused")
	if !strings.Contains(out, "refused") {
		t.Fatalf("the write outside was not refused: %q", out)
	}
	// Claude Code 2.1.351's Linux sandbox tells the model nothing of a
	// refused file operation (live): the command's own error is all.
	if strings.Contains(out, "sandbox_violations") {
		t.Fatalf("the refused write is in the model's text: %q", out)
	}
	st, err := e.c.SandboxStatus(context.Background(), e.sid)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range st.Violations {
		if strings.HasPrefix(v.Line, "deny open") && strings.HasSuffix(v.Line, " "+filepath.Join(outside, "f")) {
			found = true
		}
		if strings.Contains(v.Line, "inside.txt") {
			t.Errorf("an allowed write was reported: %s", v.Line)
		}
	}
	if !found || st.ViolationsTotal != len(st.Violations) {
		t.Fatalf("sandbox.status violations: %d %+v", st.ViolationsTotal, st.Violations)
	}
	// ignoreViolations drops the lines of a matching command.
	e2 := startE1(t, func(c *config.Config) {
		c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true
		c.Sandbox.IgnoreViolations = map[string][]string{"*": {outside}}
	})
	if out = e2.run("(echo x > " + outside + "/f) 2>/dev/null || echo refused"); !strings.Contains(out, "refused") || strings.Contains(out, "sandbox_violations") {
		t.Fatalf("an ignored violation was reported: %q", out)
	}
	if st, err = e2.c.SandboxStatus(context.Background(), e2.sid); err != nil || len(st.Violations) != 0 {
		t.Fatalf("an ignored violation is in sandbox.status: %v %+v", err, st.Violations)
	}
}
