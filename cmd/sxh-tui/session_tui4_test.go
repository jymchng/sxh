package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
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
	// Esc in the picker ends the launch without an error message.
	_, code, err = selectSession(ctx, fakeWithSessions(), selection{resume: true, picker: picker("")}, nil, &out)
	if !errors.Is(err, errCancelled) || code != exitOK {
		t.Fatalf("cancel: %d %v", code, err)
	}
	// --fork-session forks the chosen session.
	f := fakeWithSessions()
	f.Respond("session.fork", map[string]any{"id": "ses-fork", "name": "copy"})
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
	// Gate closed: a clear error, nothing forked.
	_, code, err = selectSession(ctx, fakeWithSessions(), selection{cont: true, workspace: "/w/calc", fork: true, gate: func(daemonlink.Gate) bool { return false }}, nil, &out)
	if err == nil || code != exitError || !strings.Contains(err.Error(), "fork support") {
		t.Fatalf("closed gate: %d %v", code, err)
	}
	// Without -c/-r it warns and starts a new session.
	out.Reset()
	got, _, _ = selectSession(ctx, fakeWithSessions(), selection{fork: true, workspace: "/w/calc"}, nil, &out)
	if got != "ses-fake" || !strings.Contains(out.String(), "needs -c or -r") {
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
