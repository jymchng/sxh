package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// LAUNCH-02 (-r picker), LAUNCH-04 (--fork-session), SESS-03.
func TestSelectSessionPickerAndFork(t *testing.T) {
	ctx := context.Background()
	var asked []string
	picker := func(id string) func(string) (string, error) {
		return func(q string) (string, error) { asked = append(asked, q); return id, nil }
	}
	var out bytes.Buffer
	// -r without an id runs the full-screen picker.
	got, code, err := selectSession(ctx, fakeWithSessions(), selection{resume: true, workspace: "/w/calc", picker: picker("ses-aaa1")}, nil, &out)
	if got != "ses-aaa1" || code != exitOK || err != nil || asked[0] != "" {
		t.Fatalf("picker: %q %d %v %q", got, code, err, asked)
	}
	// An ambiguous -r value opens the picker filtered by it.
	got, _, err = selectSession(ctx, fakeWithSessions(), selection{resume: true, id: "ses-aaa", picker: picker("ses-aaa2")}, nil, &out)
	if got != "ses-aaa2" || err != nil || asked[1] != "ses-aaa" {
		t.Fatalf("ambiguous: %q %v %q", got, err, asked)
	}
	// Esc in the picker ends the launch without an error message and
	// with status 1, as Claude Code 2.1.358's `--resume` picker (live,
	// captures cc-2.1.358/resume-picker).
	_, code, err = selectSession(ctx, fakeWithSessions(), selection{resume: true, picker: picker("")}, nil, &out)
	if !errors.Is(err, errCancelled) || code != exitError {
		t.Fatalf("cancel: %d %v", code, err)
	}
	// --fork-session forks the chosen session.
	f := fakeWithSessions()
	f.Respond("session.fork", map[string]any{"id": "ses-fork", "name": "copy"})
	f.Respond("session.attach", map[string]any{})
	f.Respond("session.detach", map[string]any{})
	got, code, err = selectSession(ctx, f, selection{resume: true, id: "ses-ccc1", fork: true, gate: func(daemonlink.Gate) bool { return true }}, nil, &out)
	if got != "ses-fork" || code != exitOK || err != nil {
		t.Fatalf("fork: %q %d %v", got, code, err)
	}
	var p struct {
		SessionID string `json:"session_id"`
	}
	calls := f.CallsTo("session.fork")
	if len(calls) != 1 || daemonlink.Params(calls[0], &p) != nil || p.SessionID != "ses-ccc1" {
		t.Fatalf("fork params %+v", calls)
	}
	// It attaches to the source as a controller for the fork (session.fork
	// needs it), then detaches.
	var order []string
	for _, c := range f.Calls() {
		if strings.HasPrefix(c.Method, "session.attach") || c.Method == "session.fork" || c.Method == "session.detach" {
			order = append(order, c.Method)
		}
	}
	if strings.Join(order, ",") != "session.attach,session.fork,session.detach" {
		t.Fatalf("calls: %v", order)
	}
	// Gate closed: a clear error, nothing forked.
	_, code, err = selectSession(ctx, fakeWithSessions(), selection{cont: true, workspace: "/w/calc", fork: true, gate: func(daemonlink.Gate) bool { return false }}, nil, &out)
	if err == nil || code != exitError || !strings.Contains(err.Error(), "fork support") {
		t.Fatalf("closed gate: %d %v", code, err)
	}
	// Without -c/-r it is ignored, as in Claude Code: a new session.
	out.Reset()
	got, _, _ = selectSession(ctx, fakeWithSessions(), selection{fork: true, workspace: "/w/calc"}, nil, &out)
	if got != "ses-fake" || out.Len() != 0 {
		t.Fatalf("no -c/-r: %q %s", got, out.String())
	}
}

// --role observer|controller|approver (default approver); the app keeps the
// role honest (observer: composer disabled; controller: approval panes
// read only, "Waiting for an approver").
func TestParseRoleFlag(t *testing.T) {
	o, err := parseFlags([]string{}, &bytes.Buffer{})
	if err != nil || o.role != "approver" {
		t.Fatalf("default: %+v %v", o, err)
	}
	for _, r := range []string{"observer", "controller", "approver"} {
		o, err := parseFlags([]string{"--role", r}, &bytes.Buffer{})
		if err != nil || o.role != r {
			t.Fatalf("%s: %+v %v", r, o, err)
		}
	}
	if _, err := parseFlags([]string{"--role", "admin"}, &bytes.Buffer{}); err == nil {
		t.Fatal("unknown role accepted")
	}
	if _, err := parseFlags([]string{"--role", "observer", "-p", "hi"}, &bytes.Buffer{}); err == nil {
		t.Fatal("observer accepted for -p")
	}
	// Flags after a resume id still count (`--resume <id> --role observer`).
	o, err = parseFlags([]string{"--resume", "ses-1", "--role", "observer"}, &bytes.Buffer{})
	if err != nil || o.resume.val != "ses-1" || o.role != "observer" || len(o.args) != 0 {
		t.Fatalf("resume then role: %+v %v", o, err)
	}
	var help bytes.Buffer
	_, _ = parseFlags([]string{"-h"}, &help)
	if !strings.Contains(help.String(), "-role") {
		t.Fatalf("-h does not list -role:\n%s", help.String())
	}
}

func TestParseForkSessionFlag(t *testing.T) {
	o, err := parseFlags([]string{"-c", "--fork-session"}, &bytes.Buffer{})
	if err != nil || !o.cont || !o.forkSession {
		t.Fatalf("%+v %v", o, err)
	}
}

// "sxh -p -r <id> --fork-session" forks the session, as the terminal
// does and as Claude Code's -p does (it went on in the original session;
// D349-12/D349-24 probes, 2026-12-17).
func TestPrintSelectionForks(t *testing.T) {
	o, err := parseFlags([]string{"-p", "-r", "ses_x", "--fork-session", "hi"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if sel := printSelection(o, "/w", nil); !sel.fork || !sel.resume || sel.id != "ses_x" || !sel.untrustedOK {
		t.Fatalf("%+v", sel)
	}
}

// LAUNCH-11: -w [name] creates the session in a new git worktree through
// session.create_worktree; it is refused with -c/-r and without the gate.
func TestWorktreeFlagAndSession(t *testing.T) {
	for _, c := range []struct {
		args []string
		name string
		rest []string
	}{
		{[]string{"-w"}, "", nil},
		{[]string{"-w", "feature-auth"}, "feature-auth", nil},
		{[]string{"--worktree=feature-auth", "fix the login"}, "feature-auth", []string{"fix the login"}},
		{[]string{"-w", "feature-auth", "--role", "controller"}, "feature-auth", nil},
	} {
		o, err := parseFlags(c.args, &bytes.Buffer{})
		if err != nil || !o.worktree.set || o.worktree.val != c.name || strings.Join(o.args, "|") != strings.Join(c.rest, "|") {
			t.Fatalf("%v: %+v %v", c.args, o, err)
		}
	}
	ctx := context.Background()
	open := func(daemonlink.Gate) bool { return true }
	f := fakeWithSessions()
	f.Respond("session.create_worktree", map[string]any{"id": "ses-wt", "worktree": map[string]any{"path": "/data/wt/x", "branch": "sxh/x"}})
	got, code, err := selectSession(ctx, f, selection{worktree: true, worktreeName: "x", workspace: "/w/calc", gate: open}, nil, &bytes.Buffer{})
	if got != "ses-wt" || code != exitOK || err != nil {
		t.Fatalf("worktree: %q %d %v", got, code, err)
	}
	var p struct {
		Name          string `json:"name"`
		WorkspacePath string `json:"workspace_path"`
		Worktree      struct {
			Name string `json:"name"`
		} `json:"worktree"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	calls := f.CallsTo("session.create_worktree")
	if len(calls) != 1 || daemonlink.Params(calls[0], &p) != nil || p.Name != "x" || p.WorkspacePath != "/w/calc" || p.Worktree.Name != "x" || p.IdempotencyKey == "" {
		t.Fatalf("params %+v", p)
	}
	if len(f.CallsTo("session.create")) != 0 {
		t.Fatal("a plain session was created too")
	}
	// No name: sxh-daemon names the worktree; -n names the session.
	g := fakeWithSessions()
	g.Respond("session.create_worktree", map[string]any{"id": "ses-wt2"})
	if _, _, err := selectSession(ctx, g, selection{worktree: true, name: "auth work", workspace: "/w/calc", gate: open}, nil, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var q map[string]any
	_ = daemonlink.Params(g.CallsTo("session.create_worktree")[0], &q)
	if q["name"] != "auth work" || q["worktree"] != nil {
		t.Fatalf("unnamed worktree params %v", q)
	}
	// Refusals.
	for _, sel := range []selection{
		{worktree: true, cont: true, workspace: "/w/calc", gate: open},
		{worktree: true, resume: true, workspace: "/w/calc", gate: open},
		{worktree: true, workspace: "/w/calc", gate: func(daemonlink.Gate) bool { return false }},
	} {
		h := fakeWithSessions()
		if _, code, err := selectSession(ctx, h, sel, nil, &bytes.Buffer{}); err == nil || code != exitError || len(h.CallsTo("session.create_worktree")) != 0 {
			t.Fatalf("%+v: %d %v", sel, code, err)
		}
	}
	// A daemon error (not a git repository) is reported.
	e := fakeWithSessions()
	e.Handle("session.create_worktree", func(any) (any, error) { return nil, errors.New("not inside a git repository") })
	if _, code, err := selectSession(ctx, e, selection{worktree: true, workspace: "/tmp", gate: open}, nil, &bytes.Buffer{}); code != exitError || err == nil || !strings.Contains(err.Error(), "git repository") {
		t.Fatalf("daemon error: %d %v", code, err)
	}
}

// LAUNCH-19: --effort goes into the same session.configure as --model;
// --add-dir adds each directory with session.add_dir (absolute paths,
// controller attachment); refusals are warnings.
func TestEffortAndAddDirFlags(t *testing.T) {
	o, err := parseFlags([]string{"--model", "luna", "--effort", "high", "--add-dir", "/srv/shared", "--add-dir", "lib", "--workspace", "/w/calc"}, &bytes.Buffer{})
	if err != nil || o.effort != "high" || len(o.addDirs) != 2 {
		t.Fatalf("%+v %v", o, err)
	}
	f := daemonlink.NewFake()
	f.Caps = daemonlink.CapabilitiesFrom("1", []string{"session.configure", "session.add_dir"}, nil)
	if code := applySessionFlags(context.Background(), f, f.Caps, "ses-1", o); code != 0 {
		t.Fatalf("exit %d", code)
	}
	ch := map[string]any{}
	for _, c := range f.CallsTo("session.configure") {
		for k, v := range c.Args[1].(map[string]any) {
			ch[k] = v
		}
	}
	if ch["model"] != "luna" || ch["effort"] != "high" {
		t.Fatalf("configure %v", ch)
	}
	var paths []string
	for _, c := range f.CallsTo("session.add_dir") {
		var p struct{ Path string }
		_ = daemonlink.Params(c, &p)
		paths = append(paths, p.Path)
	}
	if strings.Join(paths, " ") != "/srv/shared /w/calc/lib" {
		t.Fatalf("add_dir paths %v", paths)
	}
	all := f.Calls()
	if all[0].Method != "session.attach" || all[0].Args[1] != daemonlink.RoleController {
		t.Fatalf("calls %+v: attach as controller first", all)
	}
	// Without the roots gate: no call, the session still starts.
	g := daemonlink.NewFake()
	g.Caps = daemonlink.CapabilitiesFrom("1", nil, nil)
	o2, _ := parseFlags([]string{"--add-dir", "/srv/shared"}, &bytes.Buffer{})
	if code := applySessionFlags(context.Background(), g, g.Caps, "ses-1", o2); code != 0 || len(g.CallsTo("session.add_dir")) != 0 {
		t.Fatalf("closed gate: exit %d calls %v", code, g.Calls())
	}
}

// HUB-27: the holder session of an agent hub is not a session to continue
// or to pick: `sxh -c` and the `-r` picker skip it, also when it is the
// workspace's newest session.
func TestSelectSessionSkipsHubHolders(t *testing.T) {
	ctx := context.Background()
	f := fakeWithSessions()
	at := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	f.List = append(f.List, state.SessionInfo{ID: "ses-hold", Name: "calc-1202-1300", WorkspacePath: "/w/calc", Status: "CREATED",
		UpdatedAt: at, Metadata: map[string]string{app.MetaHubHolder: "1"}})
	got, _, err := selectSession(ctx, f, selection{cont: true, workspace: "/w/calc"}, nil, &bytes.Buffer{})
	if err != nil || got != "ses-aaa2" {
		t.Fatalf("-c continued %q (%v), want the newest real session ses-aaa2", got, err)
	}
	list, err := workspaceSessions(ctx, f, "/w/calc")
	if err != nil || len(list) != 2 {
		t.Fatalf("workspaceSessions: %d sessions (%v), want 2", len(list), err)
	}
	for _, s := range list {
		if s.ID == "ses-hold" {
			t.Fatal("the holder is listed")
		}
	}
}

// OWN-122: `claude --continue` without a conversation prints `No
// conversation found to continue` (live 2.1.358, status 1); sxh printed
// `sxh: No conversation found to continue`.
func TestNothingToContinueIsPrintedAsClaudeCodeDoes(t *testing.T) {
	if got := selectErrorText(errNothingToContinue); got != "No conversation found to continue" {
		t.Fatalf("got %q", got)
	}
	if got := selectErrorText(fmt.Errorf("resume: %w", errNothingToContinue)); got != "resume: No conversation found to continue" {
		t.Fatalf("wrapped: %q", got)
	}
	if got := selectErrorText(errors.New("no session matches x")); got != "sxh: no session matches x" {
		t.Fatalf("other errors lost the prefix: %q", got)
	}
}
