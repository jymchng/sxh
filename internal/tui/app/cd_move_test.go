package app

import (
	"strings"
	"testing"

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
