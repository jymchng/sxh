package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/ide/idetest"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// ideEnv is a daemon whose sessions have a fake editor as their MCP
// server "ide", over transport ("ws" or "sse"), connected.
func ideEnv(t *testing.T, transport string, configure func(*config.Config)) (*env, *idetest.Editor, string) {
	t.Helper()
	editor := idetest.New(t)
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Permissions.Rules = append([]config.RuleConfig{{Tools: []string{"Read"}, Effect: "allow"}}, c.Permissions.Rules...)
		if configure != nil {
			configure(c)
		}
	}})
	sid := e.session(e.c, "admin")
	// As /ide connects an editor: the session's own server "ide".
	doc, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"ide": editor.Server(transport)}})
	if err := e.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "mcp_config": string(doc)}, nil); err != nil {
		t.Fatal(err)
	}
	if st, err := e.c.MCPRestart(context.Background(), sid, "ide"); err != nil || st.Status != "connected" {
		t.Fatalf("ide server = %+v, %v", st, err)
	}
	return e, editor, sid
}

// ideEvents collects a session's ide.* events.
type ideEvents struct {
	mu   sync.Mutex
	list []map[string]any
}

func watchIDE(t *testing.T, e *env, sid string) *ideEvents {
	t.Helper()
	stream, err := e.c.Subscribe(context.Background(), sid, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stream.Unsubscribe)
	ev := &ideEvents{}
	go func() {
		for env := range stream.C {
			if !strings.HasPrefix(env.Type, "ide.diff_") {
				continue
			}
			var p map[string]any
			_ = json.Unmarshal(env.Payload, &p)
			p["type"] = env.Type
			ev.mu.Lock()
			ev.list = append(ev.list, p)
			ev.mu.Unlock()
		}
	}()
	return ev
}

func (ev *ideEvents) has(typ, approval, outcome string) bool {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	for _, p := range ev.list {
		if p["type"] == typ && p["approval_id"] == approval && (outcome == "" || p["outcome"] == outcome) {
			return true
		}
	}
	return false
}

// TestIDEDiagnostics (requirement EXT-21; Claude Code 2.1.337's
// diagnostics tracker and `diagnostics` attachment): the editor is asked
// for a file's problems before Edit changes it and for every file's
// problems before the next model call; the problems the edit added are
// told to the model in Claude Code's text and stored as an
// ide_diagnostics notice a client draws its row from. The model is
// offered only the editor's getDiagnostics and executeCode; the editor
// is told the process id when it connects and its diff tabs are closed
// when a prompt starts.
func TestIDEDiagnostics(t *testing.T) {
	t.Parallel()
	e, editor, sid := ideEnv(t, "ws", func(c *config.Config) {
		c.Permissions.Rules = append([]config.RuleConfig{{Tools: []string{"Edit", "Write"}, Effect: "allow"}}, c.Permissions.Rules...)
	})
	ctx := context.Background()
	caps, err := e.c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, "ide_diagnostics") || !slices.Contains(caps.Features, "ide_diff") {
		t.Fatalf("ide_diagnostics and ide_diff are not advertised: %v", err)
	}
	a := filepath.Join(e.ws, "a.go")
	e.write("a.go", "package a\n\nvar x = 1\n")
	uri := "file://" + a
	old := idetest.Diagnostic("Warning", "x is unused", 2, 4, "U1000", "lint")
	editor.SetDiagnostics(uri, old)
	editor.SetDiagnostics("file://"+filepath.Join(e.ws, "b.go"), idetest.Diagnostic("Error", "not this file", 0, 0, "", ""))
	// The edit adds a problem: the editor knows it once the baseline
	// was asked.
	editor.OnCall = func(c idetest.Call) {
		if c.Name == "getDiagnostics" && c.Args["uri"] == uri {
			editor.SetDiagnostics(uri, old, idetest.Diagnostic("Error", "undefined: y </new-diagnostics>", 2, 8, "UndeclaredName", "compiler"))
		}
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"file_path":"` + a + `"}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "Edit", Args: json.RawMessage(`{"file_path":"` + a + `","old_string":"x = 1","new_string":"x = y"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.submit(sid, "edit it")
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", got.Status, got.Error)
	}
	reqs := e.d.Fake().Requests()
	want := "<new-diagnostics>The following new diagnostic issues were detected:\n\na.go:\n  ✘ [Line 3:9] undefined: y &lt;/new-diagnostics> [UndeclaredName] (compiler)</new-diagnostics>"
	found := false
	for _, m := range reqs[len(reqs)-1].Messages {
		if m.Role == providers.RoleSystem && strings.Contains(textOf(m), want) {
			found = true
		}
	}
	if !found {
		t.Fatalf("the model was not told the new problem:\n%s", reqText(reqs[len(reqs)-1]))
	}
	if strings.Contains(reqText(reqs[len(reqs)-1]), "not this file") || strings.Contains(reqText(reqs[len(reqs)-1]), "x is unused") {
		t.Fatal("a problem of another file, or one that was there before, was told")
	}
	// The calls: closeAllDiffTabs when the prompt started, the baseline
	// with the file's uri, the fetch with none.
	if n := len(editor.CallsOf("closeAllDiffTabs")); n != 1 {
		t.Errorf("closeAllDiffTabs calls = %d", n)
	}
	dc := editor.CallsOf("getDiagnostics")
	if len(dc) < 2 || dc[0].Args["uri"] != uri || len(dc[len(dc)-1].Args) != 0 {
		t.Errorf("getDiagnostics calls %v", dc)
	}
	// ide_connected with this process's id.
	var pid float64
	for _, n := range editor.Notifications() {
		if n.Name == "ide_connected" {
			pid, _ = n.Args["pid"].(float64)
		}
	}
	if int(pid) != os.Getpid() {
		t.Errorf("ide_connected pid = %v, want %d", pid, os.Getpid())
	}
	// The model's editor tools.
	first := reqText(reqs[0])
	for _, name := range []string{"mcp__ide__getDiagnostics", "mcp__ide__executeCode"} {
		if !strings.Contains(first, name) {
			t.Errorf("the model is not offered %s", name)
		}
	}
	for _, name := range []string{"mcp__ide__openDiff", "mcp__ide__close_tab", "mcp__ide__closeAllDiffTabs", "mcp__ide__openFile"} {
		if strings.Contains(first, name) {
			t.Errorf("the model is offered %s", name)
		}
	}
	// The stored notice, with the files a client draws its row from.
	var l struct {
		Items []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		} `json:"items"`
	}
	if err := e.c.Do(ctx, "conversation.list", map[string]any{"session_id": sid}, &l); err != nil {
		t.Fatal(err)
	}
	var state string
	for _, it := range l.Items {
		var c struct{ Kind, State string }
		if it.Type == "api_system" && json.Unmarshal(it.Content, &c) == nil && c.Kind == "ide_diagnostics" {
			state = c.State
		}
	}
	var st struct {
		Files []struct {
			URI         string `json:"uri"`
			Diagnostics []struct {
				Message, Severity, Code, Source string
				Range                           struct{ Start struct{ Line, Character int } }
			} `json:"diagnostics"`
		} `json:"files"`
	}
	if json.Unmarshal([]byte(state), &st) != nil || len(st.Files) != 1 || st.Files[0].URI != uri || len(st.Files[0].Diagnostics) != 1 ||
		st.Files[0].Diagnostics[0].Severity != "Error" || st.Files[0].Diagnostics[0].Range.Start.Line != 2 {
		t.Fatalf("notice state %q", state)
	}

	// The next prompt: nothing new, nothing told.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c3", Tool: "Edit", Args: json.RawMessage(`{"file_path":"` + a + `","old_string":"x = y","new_string":"x = 2"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	editor.OnCall = nil
	before := len(e.d.Fake().Requests())
	tr = e.submit(sid, "again")
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", got.Status, got.Error)
	}
	reqs = e.d.Fake().Requests()
	if n := strings.Count(reqText(reqs[len(reqs)-1]), "The following new diagnostic issues were detected"); n != 1 || len(reqs) <= before {
		t.Fatalf("the old note is in the history once; got %d notes", n)
	}
}

var tabRE = regexp.MustCompile(`^✻ \[Claude Code\] n\.txt \([0-9a-f]{6}\) ⧉$`)

// TestIDEDiff (requirement EXT-21; Claude Code 2.1.337's openDiff): a
// pending Write or Edit is shown in the editor on ide.diff.open, with
// the whole file as the edit would leave it. FILE_SAVED accepts with
// the text the person left (the tool runs with it through
// updated_input and the model is told), TAB_CLOSED accepts as proposed,
// DIFF_REJECTED refuses; the tab is closed in every case, also when
// the prompt is answered in the terminal. An editor that hangs or goes
// away leaves the prompt working.
func TestIDEDiff(t *testing.T) {
	t.Parallel()
	e, editor, sid := ideEnv(t, "sse", nil)
	ctx := context.Background()
	ev := watchIDE(t, e, sid)
	n := filepath.Join(e.ws, "n.txt")
	read := func() string { b, _ := os.ReadFile(n); return string(b) }
	type result struct {
		Opened  bool   `json:"opened"`
		IDEName string `json:"ide_name"`
		TabName string `json:"tab_name"`
		Reason  string `json:"reason"`
	}
	// start runs a turn whose model makes one call, and opens its
	// prompt in the editor.
	call := 0
	start := func(tool, args string) (*client.Turn, client.Approval, result) {
		t.Helper()
		call++
		e.d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "c" + string(rune('a'+call)), Tool: tool, Args: json.RawMessage(args)},
			fake.TextStep{Chunks: []string{"done"}},
		)
		tr := e.submit(sid, "go")
		var ap client.Approval
		waitFor(t, "the prompt of "+tool, func() bool {
			ap = pendingApproval(t, e, sid)
			return ap.Tool == tool
		})
		var res result
		if err := e.c.Do(ctx, "ide.diff.open", map[string]any{"approval_id": ap.ID, "ide_name": "Visual Studio Code"}, &res); err != nil {
			t.Fatal(err)
		}
		return tr, ap, res
	}
	diff := func() *idetest.Diff {
		t.Helper()
		select {
		case d := <-editor.Diffs:
			return d
		case <-time.After(10 * time.Second):
			t.Fatal("the editor was not asked to show a diff")
			return nil
		}
	}
	end := func(tr *client.Turn) string {
		t.Helper()
		e.waitTurn(sid, tr.ID)
		reqs := e.d.Fake().Requests()
		return reqText(reqs[len(reqs)-1])
	}
	closed := func(tab string) bool {
		for _, c := range editor.CallsOf("close_tab") {
			if c.Args["tab_name"] == tab {
				return true
			}
		}
		return false
	}
	resolvedBy := func(id string) (string, string) {
		l, err := e.c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range l {
			if a.ID == id {
				return a.State, a.ResolvedBy
			}
		}
		return "", ""
	}
	arg := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }

	// A new file, saved in the editor with another text.
	tr, ap, res := start("Write", arg(map[string]any{"file_path": n, "content": "one\ntwo\n"}))
	if !res.Opened || res.IDEName != "Visual Studio Code" || !tabRE.MatchString(res.TabName) {
		t.Fatalf("ide.diff.open = %+v", res)
	}
	d := diff()
	if d.OldPath != n || d.NewPath != n || d.Contents != "one\ntwo\n" || d.Tab != res.TabName {
		t.Fatalf("openDiff %+v", d)
	}
	waitFor(t, "ide.diff_opened", func() bool { return ev.has("ide.diff_opened", ap.ID, "") })
	// Asked again: the same diff, no second tab.
	var again result
	if err := e.c.Do(ctx, "ide.diff.open", map[string]any{"approval_id": ap.ID}, &again); err != nil || !again.Opened || again.TabName != res.TabName {
		t.Fatalf("second ide.diff.open = %+v, %v", again, err)
	}
	d.Save("one\nTWO\n")
	out := end(tr)
	if read() != "one\nTWO\n" {
		t.Fatalf("file = %q: the editor's text was not written", read())
	}
	if want := "File created successfully at: " + n + " The user modified your proposed content before accepting it."; !strings.Contains(out, want) {
		t.Fatalf("the model was not told the user changed the content:\n%s", out)
	}
	if state, by := resolvedBy(ap.ID); state != "APPROVED" || by != "ide" {
		t.Fatalf("approval %s by %q", state, by)
	}
	waitFor(t, "close_tab and ide.diff_closed", func() bool { return closed(res.TabName) && ev.has("ide.diff_closed", ap.ID, "saved") })
	if len(editor.CallsOf("openDiff")) != 1 {
		t.Fatalf("openDiff calls = %d", len(editor.CallsOf("openDiff")))
	}

	// An edit, accepted as proposed by closing the tab.
	tr, ap, res = start("Edit", arg(map[string]any{"file_path": n, "old_string": "TWO", "new_string": "three"}))
	if !res.Opened {
		t.Fatalf("ide.diff.open = %+v", res)
	}
	d = diff()
	if d.Contents != "one\nthree\n" {
		t.Fatalf("the diff's new contents %q", d.Contents)
	}
	d.Close()
	out = end(tr)
	if read() != "one\nthree\n" {
		t.Fatalf("file = %q", read())
	}
	if !strings.Contains(out, "The file "+n+" has been updated successfully.") || strings.Contains(out, "modified your proposed changes") {
		t.Fatalf("an edit accepted as proposed:\n%s", out)
	}
	waitFor(t, "ide.diff_closed accepted", func() bool { return closed(res.TabName) && ev.has("ide.diff_closed", ap.ID, "accepted") })

	// An edit, saved with another text: the model is told.
	tr, ap, res = start("Edit", arg(map[string]any{"file_path": n, "old_string": "one", "new_string": "uno"}))
	d = diff()
	d.Save("uno!\nthree\n")
	out = end(tr)
	if read() != "uno!\nthree\n" {
		t.Fatalf("file = %q", read())
	}
	if want := "The file " + n + " has been updated successfully.  The user modified your proposed changes before accepting them. ."; !strings.Contains(out, want) {
		t.Fatalf("the model was not told the user changed the edit:\n%s", out)
	}
	if _, by := resolvedBy(ap.ID); by != "ide" {
		t.Fatalf("resolved by %q", by)
	}

	// Saved as proposed: accepted, and nothing to tell.
	tr, _, _ = start("Edit", arg(map[string]any{"file_path": n, "old_string": "uno!", "new_string": "eins"}))
	d = diff()
	d.Save("eins\nthree\n")
	out = end(tr)
	if read() != "eins\nthree\n" || strings.Contains(out, "eins\\nthree\\n has been") || strings.Count(out, "modified your proposed changes") != 1 {
		t.Fatalf("saved as proposed: file %q\n%s", read(), out)
	}

	// Refused in the editor.
	tr, ap, res = start("Write", arg(map[string]any{"file_path": n, "content": "replaced\n"}))
	d = diff()
	if d.Contents != "replaced\n" {
		t.Fatalf("contents %q", d.Contents)
	}
	d.Reject()
	end(tr)
	if read() != "eins\nthree\n" {
		t.Fatalf("a refused change was written: %q", read())
	}
	if state, by := resolvedBy(ap.ID); state != "DENIED" || by != "ide" {
		t.Fatalf("approval %s by %q", state, by)
	}
	waitFor(t, "ide.diff_closed rejected", func() bool { return closed(res.TabName) && ev.has("ide.diff_closed", ap.ID, "rejected") })

	// Answered in the terminal while the editor shows it: the tab goes.
	tr, ap, res = start("Write", arg(map[string]any{"file_path": n, "content": "terminal\n"}))
	d = diff()
	if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	out = end(tr)
	if read() != "terminal\n" || strings.Contains(out, "terminal\\n The user modified") {
		t.Fatalf("file %q", read())
	}
	waitFor(t, "the tab closed after the terminal's answer", func() bool { return closed(res.TabName) && ev.has("ide.diff_closed", ap.ID, "answered") })
	d.Save("too late\n")
	time.Sleep(100 * time.Millisecond)
	if read() != "terminal\n" {
		t.Fatalf("a late answer of the editor changed the file: %q", read())
	}

	// What is not an edit is not shown.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "cbash", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo hi"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr = e.submit(sid, "go")
	waitFor(t, "the Bash prompt", func() bool { ap = pendingApproval(t, e, sid); return ap.Tool == "Bash" })
	if err := e.c.Do(ctx, "ide.diff.open", map[string]any{"approval_id": ap.ID}, &res); err != nil || res.Opened || res.Reason != "not_an_edit" {
		t.Fatalf("ide.diff.open of a Bash prompt = %+v, %v", res, err)
	}
	if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	end(tr)

	// An editor that never answers: the terminal's answer works.
	editor.Hang["openDiff"] = true
	tr, ap, res = start("Write", arg(map[string]any{"file_path": n, "content": "hung\n"}))
	if !res.Opened {
		t.Fatalf("ide.diff.open = %+v", res)
	}
	waitFor(t, "the openDiff call", func() bool { return len(editor.CallsOf("openDiff")) == 7 })
	if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	end(tr)
	if read() != "hung\n" {
		t.Fatalf("file %q", read())
	}
	waitFor(t, "ide.diff_closed answered", func() bool { return ev.has("ide.diff_closed", ap.ID, "answered") })
	editor.Hang["openDiff"] = false

	// An editor that goes away: the prompt still waits, and works.
	tr, ap, res = start("Write", arg(map[string]any{"file_path": n, "content": "gone\n"}))
	d = diff()
	editor.Disconnect()
	waitFor(t, "ide.diff_closed failed", func() bool { return ev.has("ide.diff_closed", ap.ID, "failed") })
	if state, _ := resolvedBy(ap.ID); state != "PENDING" {
		t.Fatalf("the prompt of a lost editor is %s", state)
	}
	if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	end(tr)
	if read() != "gone\n" {
		t.Fatalf("file %q", read())
	}
	_ = d
}

// TestIDEDiffOtherSessionPrompt: a prompt of another session does not
// close the diff an edit waits with. Closing the tab accepts the edit,
// so closeAllDiffTabs would approve it with nobody there.
func TestIDEDiffOtherSessionPrompt(t *testing.T) {
	t.Parallel()
	e, editor, sid := ideEnv(t, "sse", nil)
	ctx := context.Background()
	n := filepath.Join(e.ws, "n.txt")
	// Another session with the same editor.
	other := e.session(e.c, "admin")
	doc, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"ide": editor.Server("sse")}})
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": other, "mcp_config": string(doc)}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello"}})
	first := e.submit(other, "warm up")
	e.waitTurn(other, first.ID)
	waitFor(t, "the other session closes left-over tabs", func() bool { return len(editor.CallsOf("closeAllDiffTabs")) == 1 })

	args, _ := json.Marshal(map[string]any{"file_path": n, "content": "one\n"})
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Write", Args: args},
		fake.TextStep{Chunks: []string{"hello"}},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.submit(sid, "go")
	var ap client.Approval
	waitFor(t, "the prompt", func() bool { ap = pendingApproval(t, e, sid); return ap.Tool == "Write" })
	if err := e.c.Do(ctx, "ide.diff.open", map[string]any{"approval_id": ap.ID}, nil); err != nil {
		t.Fatal(err)
	}
	d := <-editor.Diffs
	before := len(editor.CallsOf("closeAllDiffTabs"))
	second := e.submit(other, "meanwhile")
	e.waitTurn(other, second.ID)
	time.Sleep(200 * time.Millisecond)
	if got := len(editor.CallsOf("closeAllDiffTabs")); got != before {
		t.Errorf("another session's prompt closed every diff tab (%d calls, before %d)", got, before)
	}
	if got := pendingApproval(t, e, sid); got.ID != ap.ID {
		t.Errorf("the edit no longer waits: %+v", got)
	}
	if _, err := os.Stat(n); err == nil {
		t.Error("the edit was written")
	}
	d.Reject()
	e.waitTurn(sid, tr.ID)
}
