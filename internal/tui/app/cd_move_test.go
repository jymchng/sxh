package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// TOOL-77: /cd moves the whole session (session.move), asking first for a
// directory the user has not trusted, with Claude Code's texts.
func TestCdMovesSession(t *testing.T) {
	var moved []string
	var trusted []string
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.move", func(p any) (any, error) {
			m := p.(map[string]any)
			path := m["path"].(string)
			switch path {
			case "/nope":
				return nil, &daemonlink.RPCError{Code: -32602, Message: "Couldn't find a directory at /nope."}
			case "/home/dev/src/calc":
				return map[string]any{"primary": path, "previous": path, "changed": false}, nil
			}
			if m["check"] != true {
				moved = append(moved, path)
			}
			return map[string]any{"primary": path, "previous": "/home/dev/src/calc", "changed": true}, nil
		})
		l.Handle("workspace.trust.get", func(p any) (any, error) {
			path := p.(map[string]any)["path"].(string)
			ok := path == "/home/dev/src/other"
			for _, t := range trusted {
				ok = ok || t == path
			}
			return map[string]any{"path": path, "trusted": ok, "decided": ok, "required": true}, nil
		})
		l.Handle("workspace.trust.set", func(p any) (any, error) {
			trusted = append(trusted, p.(map[string]any)["path"].(string))
			return map[string]any{}, nil
		})
	}), append([]string{"session_move", "workspace_trust"}, recFeatures...)...)

	f.command("/cd /nope")
	wantRecord(t, f, "cd", "/nope", "Couldn't find a directory at /nope.", "", false)
	f.command("/cd ~/src/calc")
	wantRecord(t, f, "cd", "~/src/calc", "Already in ~/src/calc.", "", false)

	// A trusted directory: the session moves at once.
	f.command("/cd ~/src/other")
	wantRecord(t, f, "cd", "~/src/other", "Moved to ~/src/other", "system", false)
	if len(moved) != 1 || moved[0] != "/home/dev/src/other" {
		t.Fatalf("moved %v", moved)
	}

	// An untrusted one asks; "No, stay put" is focused first.
	f.command("/cd /srv/new")
	if f.topID() != cdAskID {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Moving to a new directory:", "/srv/new", "This session hasn't worked here before.", "No, stay put", "Yes, move here")
	f.key("enter")
	wantRecord(t, f, "cd", "/srv/new", "Staying in ~/src/calc", "", false)
	if len(moved) != 1 || len(trusted) != 0 {
		t.Fatalf("moved %v trusted %v", moved, trusted)
	}
	f.command("/cd /srv/new")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "cd", "/srv/new", "Moved to /srv/new", "system", false)
	if len(moved) != 2 || len(trusted) != 1 || trusted[0] != "/srv/new" {
		t.Fatalf("moved %v trusted %v", moved, trusted)
	}
	if strings.Contains(f.screen(), "Moving to a new directory:") {
		t.Fatal("the prompt stayed open")
	}
}

// Claude Code 2.1.337's /cd prompt: no option numbers, the repository
// line and the settings disclosures; a move tells the model (meta), and
// settings that can't be read refuse the move.
func TestCdPromptDisclosesAndTellsTheModel(t *testing.T) {
	unreadable := false
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.move", func(p any) (any, error) {
			path := p.(map[string]any)["path"].(string)
			return map[string]any{"primary": path, "previous": "/home/dev/src/calc", "changed": true}, nil
		})
		l.Handle("workspace.trust.get", func(p any) (any, error) {
			return map[string]any{"path": p.(map[string]any)["path"], "trusted": false, "required": true, "repo_root": "/srv",
				"disclosures": map[string]any{
					"allow_rules":            map[string]any{"count": 1, "items": []string{"Bash(npm test)"}, "sources": []string{".sxh/settings.local.json"}},
					"additional_directories": map[string]any{"count": 3, "items": []string{"/a", "/b"}, "sources": []string{".sxh/settings.json"}},
					"hook_sources":           []string{}, "command_helper_sources": []string{".sxh/settings.json"},
					"settings_files": []string{".sxh/settings.json", ".sxh/settings.local.json"}, "unreadable": unreadable}}, nil
		})
		l.Respond("workspace.trust.set", map[string]any{})
	}), append([]string{"session_move", "workspace_trust", "local_command_meta"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	f.command("/cd /srv/new")
	f.mustContain("Moving to a new directory:", "This directory is part of the repository at /srv. Trusting it trusts that whole repository",
		"This directory pre-approves 1 tool permission in .sxh/settings.local.json: Bash(npm test)",
		"This directory grants access to 3 additional directories in .sxh/settings.json: /a and /b",
		"This directory runs commands on the session's behalf (auth / header helpers), declared in .sxh/settings.json",
		"These will apply to this session as soon as you move. Only proceed if you trust this configuration.",
		"Trusting it loads .sxh/settings.json and .sxh/settings.local.json.", "Security guide")
	if strings.Contains(f.screen(), "1. No") {
		t.Fatalf("numbered options:\n%s", f.screen())
	}
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "cd", "/srv/new", "Moved to /srv/new", "system", false)
	var p map[string]any
	lastParams(t, f.link, "session.record_local_command", &p)
	meta, _ := p["meta"].([]any)
	if len(meta) != 1 || !strings.Contains(meta[0].(string), "The session's working directory has changed to /srv/new (via /cd).") {
		t.Fatalf("meta %v", p["meta"])
	}

	unreadable = true
	f.command("/cd /srv/locked")
	wantRecord(t, f, "cd", "/srv/locked", "Couldn't move to /srv/locked: its settings can't be checked from here. Run sxh there to review them.", "", false)
	if f.topID() == cdAskID {
		t.Fatal("asked about unreadable settings")
	}
}

// CMD-41: a move the Cd rules refuse is Claude Code's answer, recorded as
// /cd's output; nothing is moved.
func TestCdRefusedByRule(t *testing.T) {
	const text = "Can't move to /srv/app — /cd is turned off by the Cd rule in user settings. Update the rule in /permissions to move between directories again."
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.move", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Code: -32602, Message: text}
		})
	}), append([]string{"session_move"}, recFeatures...)...)
	f.command("/cd /srv/app")
	wantRecord(t, f, "cd", "/srv/app", text, "", false)
	th := f.m.o.Theme
	if got := styleRecords["cd"](th, text); got == text || !strings.Contains(got, "/srv/app") {
		t.Fatalf("the directory and the rule are not bold: %q", got)
	}
}
