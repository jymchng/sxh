package server_test

// L3 tests of the command sandbox (PERM-17, CMD-40) against a real
// daemon: Bash inside bubblewrap, sandbox.auto_allow,
// dangerously_disable_sandbox, excluded commands, sandbox.status and the
// sandbox entry of runtime.capabilities.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/pkg/client"
)

func needSandbox(t *testing.T) {
	t.Helper()
	if b := sandbox.New(context.Background(), sandbox.Options{}); !b.Available() {
		t.Skipf("no command sandbox on this machine: %v", b.Status().Errors)
	}
}

func TestSandboxConfinesAutoAllowedShellCommands(t *testing.T) {
	needSandbox(t)
	outside := t.TempDir()
	e := startE1(t, func(c *config.Config) {
		// Every shell command asks: only sandbox.auto_allow lets the
		// sandboxed ones run without an approval.
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "ask"}}
		c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true
		c.Sandbox.ExcludedCommands = []string{"touch " + outside + "/*"}
		c.Sandbox.Network.AllowedDomains = []string{"example.invalid"}
		// Refuse without a question (the question:
		// TestSandboxProxyAsksAboutHost).
		c.Sandbox.Network.StrictAllowlist = true
	})
	ctx := context.Background()
	dbPath := e.d.Config.Database.Path
	sockPath := e.d.Config.Socket.Path

	out := e.run(strings.Join([]string{
		"echo hi > inside.txt && echo inside-ok",
		"(echo x > " + outside + "/f) 2>/dev/null || echo outside-refused",
		`touch "$TMPDIR/t" && echo tmp-ok`,
		"test -e " + dbPath + " && echo db-visible || echo db-hidden",
		"test -e " + sockPath + " && echo sock-visible || echo sock-hidden",
		"(mkdir -p .sxh/hooks) 2>/dev/null || echo sxh-guarded",
		`case "$HTTP_PROXY" in http://127.0.0.1:*) echo proxy-set;; esac`,
	}, "; "))
	for _, want := range []string{"inside-ok", "outside-refused", "tmp-ok", "db-hidden", "sock-hidden", "sxh-guarded", "proxy-set"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in the sandboxed output:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(e.ws, "inside.txt")); err != nil {
		t.Errorf("the write inside the workspace did not land: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "f")); !os.IsNotExist(err) {
		t.Errorf("a sandboxed command wrote outside its roots: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.ws, ".sxh")); !os.IsNotExist(err) {
		t.Errorf("the .sxh guard was left behind: %v", err)
	}
	// The proxy refuses a host off the list, and the result says so.
	if _, err := exec.LookPath("curl"); err == nil {
		out = e.run("curl -s -o /dev/null -w 'code=%{http_code}' http://blocked.invalid/")
		// Claude Code 2.1.337's <sandbox_violations> block (TOOL-87).
		if !strings.HasPrefix(out, "\ncode=403\n<sandbox_violations>\ndeny network-outbound blocked.invalid:80 (host is not on the allow list)\n</sandbox_violations>") {
			t.Errorf("blocked host: %q", out)
		}
	}

	// sandbox.status: active, the session's writable directories, the
	// refused host.
	st, err := e.c.SandboxStatus(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || !st.Active || !st.AutoAllow || st.Backend != "bubblewrap" || st.Network.Mode != "proxy" || st.Tmpdir == "" || len(st.WritableDirs) < 2 || st.WritableDirs[0] != e.ws {
		t.Fatalf("sandbox.status: %+v", st)
	}
	caps, err := e.c.Capabilities(ctx)
	if err != nil || caps.Sandbox == nil || !caps.Sandbox.Enabled || !caps.Sandbox.Available || !caps.Sandbox.Probed || len(caps.Sandbox.Missing) != 0 || !caps.Has("sandbox") {
		t.Fatalf("capabilities: %+v %v", caps, err)
	}
	if spec, ok := e.d.Server.Spec("sandbox.status"); !ok || string(spec.Role) != "observer" {
		t.Fatalf("sandbox.status spec: %+v", spec)
	}

	// dangerously_disable_sandbox runs one command outside the sandbox,
	// and it asks first although the sandbox would have allowed it. An
	// excluded command runs outside too, through the normal prompt.
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	for i, args := range []map[string]any{
		{"command": "echo x > " + outside + "/escaped && echo escaped-ok", "dangerouslyDisableSandbox": true},
		{"command": "touch " + outside + "/excluded"},
	} {
		name := fmt.Sprintf("esc%d", i)
		e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
			Name: name, Match: "^" + name,
			Steps: []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{toolCall("call_"+name, "Bash", args)}},
				{Text: []string{"done"}},
			},
		}}})
		tr, err := e.c.TurnSubmitWith(ctx, e.sid, name, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var pending []client.Approval
		waitUntil(t, 15*time.Second, "the approval of "+name, func() bool {
			pending, _ = apr.PermissionList(ctx, client.ApprovalListOptions{SessionID: e.sid, State: "PENDING"})
			return len(pending) == 1
		})
		if _, err := apr.PermissionApprove(ctx, pending[0].ID, client.ApproveOptions{}); err != nil {
			t.Fatal(err)
		}
		e.waitTurn(tr.ID, "COMPLETED")
	}
	for _, f := range []string{"escaped", "excluded"} {
		if _, err := os.Stat(filepath.Join(outside, f)); err != nil {
			t.Errorf("%s: the unsandboxed command did not run outside the sandbox: %v", f, err)
		}
	}
}

func TestSandboxDisabledAdvertisesDependencies(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	caps, err := e.c.Capabilities(ctx)
	if err != nil || caps.Sandbox == nil || caps.Sandbox.Enabled || caps.Sandbox.Probed || caps.Sandbox.Missing == nil {
		t.Fatalf("capabilities: %+v %v", caps.Sandbox, err)
	}
	// Commands run unsandboxed and the model is told nothing about a
	// sandbox.
	if out := e.run("echo plain"); out != "\nplain" {
		t.Fatalf("unsandboxed command: %q", out)
	}
	reqs := e.d.Fake().RequestsFor(fmt.Sprintf("sh%d", shellTurnSeq))
	for _, tool := range reqs[0].Tools {
		if tool.Name == "Bash" && strings.Contains(tool.Description, "sandbox") {
			t.Fatalf("Bash describes a sandbox that is off: %s", tool.Description)
		}
	}
	st, err := e.c.SandboxStatus(ctx, "")
	if err != nil || st.Enabled || st.Active || len(st.Dependencies) == 0 || st.Network.Mode != "proxy" || !st.Network.Asks {
		t.Fatalf("sandbox.status: %+v %v", st, err)
	}
}

// An enabled sandbox that cannot start: the command runs unsandboxed and
// says why, or, with fail_if_unavailable, does not run; status and
// capabilities name the missing dependency.
func TestSandboxUnavailable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("bwrap_path applies to Linux")
	}
	for _, strict := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail_if_unavailable=%v", strict), func(t *testing.T) {
			e := startE1(t, func(c *config.Config) {
				c.Sandbox.Enabled, c.Sandbox.AutoAllow, c.Sandbox.FailIfUnavailable = true, true, strict
				c.Sandbox.BwrapPath = "/nonexistent/bwrap"
			})
			out := e.run("echo ran")
			if strict {
				// Claude Code 2.1.337's refusal (TOOL-87).
				if !strings.HasPrefix(out, "\nSandbox is required (sandbox.fail_if_unavailable) and stopped being available in this session: ") ||
					!strings.Contains(out, "do not retry it that way") {
					t.Fatalf("strict: %q", out)
				}
			} else if out != "\nran" {
				// Unsandboxed without a word to the model, as in Claude
				// Code; clients read sandbox_note.
				t.Fatalf("fallback: %q", out)
			} else if res := e.lastShellResult(); !strings.HasPrefix(fmt.Sprint(res["sandbox_note"]), "the sandbox is not available") {
				t.Fatalf("fallback sandbox_note: %v", res)
			}
			ctx := context.Background()
			caps, err := e.c.Capabilities(ctx)
			if err != nil || caps.Sandbox == nil || caps.Sandbox.Available || len(caps.Sandbox.Missing) != 1 || caps.Sandbox.Missing[0] != "bwrap" {
				t.Fatalf("capabilities: %+v %v", caps.Sandbox, err)
			}
			st, err := e.c.SandboxStatus(ctx, "")
			if err != nil || st.Active || len(st.Errors) == 0 {
				t.Fatalf("sandbox.status: %+v %v", st, err)
			}
		})
	}
}
