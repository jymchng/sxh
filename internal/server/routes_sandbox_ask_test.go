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

	seq := 0
	// curl runs one Bash call fetching host; answer decides the proxy's
	// question (nil: no question is expected).
	curl := func(host string, answer func(a client.Approval)) string {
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
		if answer != nil {
			var pending []client.Approval
			waitUntil(t, 20*time.Second, "the proxy's question of "+name, func() bool {
				pending, _ = apr.PermissionList(ctx, client.ApprovalListOptions{SessionID: e.sid, State: "PENDING"})
				return len(pending) == 1
			})
			answer(pending[0])
		}
		e.waitTurn(tr.ID, "COMPLETED")
		return fmt.Sprint(e.lastShellResult()["output"])
	}

	// The question: the synthetic tool, the host, Claude Code's title
	// and its "don't ask again" answer.
	out := curl("127.0.0.1", func(a client.Approval) {
		var in struct {
			Host string `json:"host"`
			Port int    `json:"port"`
		}
		_ = json.Unmarshal(a.Input, &in)
		if a.Tool != "SandboxNetworkAccess" || a.Resource != "127.0.0.1" || in.Host != "127.0.0.1" || fmt.Sprint(in.Port) != port ||
			a.Title != "Network request outside of sandbox" || a.CallID != "call_net1" {
			t.Errorf("approval: %+v input %s", a, a.Input)
		}
		var labels []string
		for _, o := range a.GrantOptions {
			labels = append(labels, o.Scope+":"+o.Label)
		}
		if strings.Join(labels, "|") != "once:Yes|local:Yes, and don't ask again for 127.0.0.1" {
			t.Errorf("grant options: %q", labels)
		}
		if _, err := apr.PermissionApprove(ctx, a.ID, client.ApproveOptions{}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "code=200") || strings.Contains(out, "sandbox_violations") {
		t.Fatalf("approved host: %q", out)
	}
	// The approval holds for the session: no second question.
	if out = curl("127.0.0.1", nil); !strings.Contains(out, "code=200") {
		t.Fatalf("host approved for the session: %q", out)
	}
	st, err := e.c.SandboxStatus(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Network.Asks || strings.Join(st.Network.SessionHosts, ",") != "127.0.0.1" {
		t.Fatalf("sandbox.status network: %+v", st.Network)
	}

	// A refusal: 403, the violation in the result, in sandbox.status and
	// as an event.
	sub := e.d.App.Bus().Subscribe(e.sid, subscription.Ephemeral, 4096)
	defer sub.Unsubscribe()
	out = curl("localhost", func(a client.Approval) {
		if _, err := apr.PermissionDeny(ctx, a.ID, ""); err != nil {
			t.Fatal(err)
		}
	})
	line := "deny network-outbound localhost:" + port + " (user denied)"
	if !strings.Contains(out, "code=403") || !strings.Contains(out, "<sandbox_violations>\n"+line+"\n</sandbox_violations>") {
		t.Fatalf("refused host: %q", out)
	}
	st, err = e.c.SandboxStatus(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if st.ViolationsTotal != 1 || len(st.Violations) != 1 || st.Violations[0].Line != line || !strings.HasPrefix(st.Violations[0].Command, "curl ") {
		t.Fatalf("sandbox.status violations: %d %+v", st.ViolationsTotal, st.Violations)
	}
	seen := false
	for !seen {
		sctx, stop := context.WithTimeout(ctx, 5*time.Second)
		env, ok := sub.Next(sctx)
		stop()
		if !ok {
			break
		}
		if env.Type == "sandbox.violation" {
			var p struct {
				Line  string `json:"line"`
				Total int    `json:"total"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			seen = p.Line == line && p.Total == 1
		}
	}
	if !seen {
		t.Fatal("no sandbox.violation event")
	}

	// "Yes, and don't ask again for <host>": the rule lands in the
	// project's local settings, as Claude Code's WebFetch(domain:<host>),
	// and the host is allowed from then on.
	out = curl("localhost", func(a client.Approval) {
		if _, err := apr.PermissionApprove(ctx, a.ID, client.ApproveOptions{Scope: "local"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "code=200") {
		t.Fatalf("saved host: %q", out)
	}
	raw, err := os.ReadFile(filepath.Join(e.ws, ".sxh", "settings.local.json"))
	if err != nil || !strings.Contains(string(raw), `"WebFetch(domain:localhost)"`) {
		t.Fatalf("settings.local.json: %s %v", raw, err)
	}

	// Plan mode answers no question by itself, bypass does: Claude
	// Code's `Ako`.
	bypass := "bypassPermissions"
	if _, err := apr.SessionConfigure(ctx, e.sid, client.ConfigureOptions{PermissionMode: &bypass}); err != nil {
		t.Fatalf("bypass mode: %v", err)
	}
	// Nothing listens on 127.0.0.2: the proxy lets the connection
	// through and answers 502, not its refusal (403).
	if out = curl("127.0.0.2", nil); !strings.Contains(out, "code=502") || strings.Contains(out, "sandbox_violations") {
		t.Fatalf("bypass mode: %q", out)
	}
}

// The monitor of refused file writes: a write the sandbox's mounts
// refuse is a violation "deny <syscall> <path>" in the command's result
// and in sandbox.status.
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
	want := " " + filepath.Join(outside, "f") + "\n"
	i := strings.Index(out, "<sandbox_violations>\ndeny open")
	if i < 0 || !strings.Contains(out[i:], want) || strings.Contains(out, "inside.txt\n</sandbox") {
		t.Fatalf("no violation of the refused write in the result: %q", out)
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
}
