package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// D345-29 (OWN-034): linear mode follows Claude Code's screen-reader
// mode: an MCP form is answered field by field with every choice read
// back, /diff lists the changed files and says which one is read, and
// Ctrl+C clears the typed line without leaving (twice exits).
func TestLinearScreenReaderParity(t *testing.T) {
	fake := daemonlink.NewFake()
	fake.Caps = daemonlink.CapabilitiesFrom("0.0.0-fake", nil, []string{"durable_events", "approvals", "tools", "interactions", "workspace_git", "mcp_elicitation"})
	fake.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "sr", Status: "ACTIVE"}}
	fake.CallFn = func(method string, _ any, result any) error {
		if method == "workspace.git_diff" {
			return json.Unmarshal([]byte(`{"is_repo":true,"files":[{"path":"a.go","added":2,"removed":1},{"path":"new.txt","added":1,"untracked":true}],
"diff":"diff --git a/a.go b/a.go\nindex 1..2 100644\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,3 @@\n package a\n-var x = 1\n+var x = 2\n+var y = 3\ndiff --git a/new.txt b/new.txt\nnew file mode 100644\n--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1 @@\n+hello\n"}`), result)
		}
		return nil
	}
	in, typing := io.Pipe()
	out := &syncBuf{}
	sigs := make(chan os.Signal, 2)
	code := make(chan int, 1)
	go func() {
		code <- runLinearWith(context.Background(), fake, "ses-1", daemonlink.RoleApprover, term.Caps{Linear: true, LinearReason: "--screen-reader"}, in, out, sigs)
	}()
	waitFor(t, "stream", fake.Streaming)
	say := func(s string) { _, _ = io.WriteString(typing, s+"\n") }
	see := func(s string) {
		t.Helper()
		waitFor(t, "output "+strings.TrimSpace(s), func() bool { return strings.Contains(out.String(), s) })
	}

	// /diff: the list, then the chosen file is named before it is read.
	say("/diff")
	see("diff: 2 files changed, +3 -1\n  1. a.go (+2 -1)\n  2. new.txt (new file, +1)\nType a number and Enter to read a file's changes. Enter alone closes the list.\n")
	say("1")
	see("Selected: a.go, file 1 of 2, 2 added, 1 removed\n  @@ -1,2 +1,3 @@\n    package a\n  - var x = 1\n  + var x = 2\n  + var y = 3\n")
	say("2")
	see("Selected: new.txt, file 2 of 2, new file, 1 added, 0 removed\n  @@ -0,0 +1 @@\n  + hello\n")
	say("5")
	see(`warning: "5" isn't an option. Enter a number between 1 and 2.`)
	say("")
	see("diff: closed")
	if n := len(fake.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("a /diff line was submitted as a prompt (%d)", n)
	}

	// An MCP form.
	fake.Emit(fake.Event("interaction.requested", map[string]any{
		"interaction_id": "e1", "kind": "elicitation", "state": "PENDING",
		"payload": map[string]any{"server": "tracker", "message": "Which ticket?", "mode": "form",
			"requested_schema": json.RawMessage(`{"type":"object","required":["title"],"properties":{"title":{"type":"string","title":"Title"},"priority":{"type":"string","enum":["p1","p2"],"enumNames":["High","Low"]}}}`)},
	}))
	see("MCP input: MCP server \"tracker\" requests your input\n  Which ticket?\nField 1 of 2: Title (required)\n")
	// Ctrl+C while typing: the prompt stays, nothing is sent, no exit.
	sigs <- os.Interrupt
	see("status: input cleared · press Ctrl+C again to exit")
	say("Fix login")
	see("Selected: Title: Fix login\nField 2 of 2: priority\n  1. High\n  2. Low\n")
	say("2")
	see("Selected: priority: Low\nReview: Title: Fix login; priority: Low\n  1. Accept\n  2. Decline\n")
	say("1")
	waitFor(t, "answer", func() bool { return len(fake.CallsTo("interaction.answer")) == 1 })
	p := fake.CallsTo("interaction.answer")[0].Args[0].(map[string]any)
	if got, _ := json.Marshal(p["answer"]); p["interaction_id"] != "e1" || string(got) != `{"action":"accept","content":{"priority":"p2","title":"Fix login"}}` {
		t.Fatalf("answer %v %s", p["interaction_id"], got)
	}
	select {
	case c := <-code:
		t.Fatalf("one Ctrl+C left linear mode (exit %d)", c)
	default:
	}

	// Ctrl+C twice exits.
	time.Sleep(10 * time.Millisecond)
	sigs <- os.Interrupt
	sigs <- os.Interrupt
	select {
	case c := <-code:
		if c != exitOK {
			t.Fatalf("exit %d", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl+C twice did not exit")
	}
	if got := out.String(); strings.ContainsAny(got, "\x1b\r") {
		t.Fatalf("escape sequence or carriage return in linear output: %q", got)
	}
	_ = typing.Close()
}
