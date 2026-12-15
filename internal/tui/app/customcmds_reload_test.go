package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// The "/" menu follows the skills and commands on disk (OWN-063): it
// reads commands.list again on extensions.reloaded (the daemon's skill
// watcher: files_changed), takes the list /skills read, and asks again
// after a failed fetch.

func menuCommands(names ...string) obj {
	var list []obj
	for _, n := range names {
		list = append(list, obj{"name": n, "kind": "skill", "description": "about " + n, "scope": "user", "source": "user"})
	}
	return obj{"trusted": true, "commands": list}
}

// menuShows types "/"+prefix and reports whether the menu lists name.
func menuShows(f *fixture, prefix, name string) bool {
	f.m.comp.SetValue("")
	f.typeText("/" + prefix)
	defer f.m.comp.SetValue("")
	return strings.Contains(f.screen(), "/"+name)
}

func TestMenuRefetchesOnExtensionsReloaded(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("commands.list", menuCommands("alpha"))
	}, "custom_commands")
	if !menuShows(f, "alp", "alpha") || menuShows(f, "bet", "beta") {
		t.Fatal("menu before: want alpha only")
	}
	before := len(f.link.CallsTo("commands.list"))
	f.link.Respond("commands.list", menuCommands("alpha", "beta"))
	f.emit(f.eph("extensions.reloaded", obj{"reason": "files_changed"}))
	if n := len(f.link.CallsTo("commands.list")); n != before+1 {
		t.Fatalf("commands.list calls: %d, then %d", before, n)
	}
	if !menuShows(f, "bet", "beta") {
		t.Fatalf("beta not in the menu:\n%s", f.screen())
	}
	// Another session's event changes nothing.
	ev := f.eph("extensions.reloaded", obj{"reason": "files_changed"})
	ev.SessionID = "ses-other"
	f.emit(ev)
	if n := len(f.link.CallsTo("commands.list")); n != before+1 {
		t.Fatalf("another session's event fetched (%d calls)", n)
	}
}

// TestMenuDropsAnOlderReply: a reply to a request older than the last
// never replaces the newer list.
func TestMenuDropsAnOlderReply(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("commands.list", menuCommands("alpha"))
	}, "custom_commands")
	st := feature[customCmds](f.m, "custom")
	old := st.seq
	f.link.Respond("commands.list", menuCommands("alpha", "beta"))
	f.emit(f.eph("extensions.reloaded", obj{"reason": "files_changed"}))
	f.m.customCmdsLoaded(customCmdsMsg{sid: "ses-1", seq: old, items: []customCmd{{Name: "stale", Kind: "skill"}}})
	if menuShows(f, "sta", "stale") || !menuShows(f, "bet", "beta") {
		t.Fatalf("an older reply replaced the list:\n%s", f.screen())
	}
}

// TestMenuRetriesAFailedFetch: a failed first fetch shows one toast and
// is asked again after a wait (1 s, then longer); the menu then lists
// the commands.
func TestMenuRetriesAFailedFetch(t *testing.T) {
	fail := true
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("commands.list", func(any) (any, error) {
			if fail {
				return nil, errors.New("unavailable: daemon busy")
			}
			return menuCommands("alpha"), nil
		})
	}, "custom_commands")
	if !strings.Contains(f.toastText(), "custom commands unavailable") {
		t.Fatalf("toast %q", f.toastText())
	}
	calls := len(f.link.CallsTo("commands.list"))
	f.key("x") // too early: no new fetch
	if n := len(f.link.CallsTo("commands.list")); n != calls {
		t.Fatalf("fetched again at once (%d calls)", n)
	}
	// After the toast is gone (5 s): the retry fails again, quietly.
	f.advance(6 * time.Second)
	f.key("x")
	if n := len(f.link.CallsTo("commands.list")); n != calls+1 {
		t.Fatalf("no retry after the wait (%d calls)", n)
	}
	if strings.Contains(f.toastText(), "custom commands unavailable") {
		t.Fatal("a second toast for the same failure")
	}
	// The next wait is 2 s.
	f.advance(time.Second)
	f.key("x")
	if n := len(f.link.CallsTo("commands.list")); n != calls+1 {
		t.Fatalf("retried before 2 s (%d calls)", n)
	}
	fail = false
	f.advance(time.Second)
	f.key("x")
	f.m.comp.SetValue("")
	if !menuShows(f, "alp", "alpha") {
		t.Fatalf("menu after the retry:\n%s", f.screen())
	}
}

// TestSkillsFeedsTheMenu: /skills reads commands.list; the "/" menu
// takes that list at once, so the two never disagree.
func TestSkillsFeedsTheMenu(t *testing.T) {
	f := skillsFixture(t)
	if menuShows(f, "fre", "fresh") {
		t.Fatal("fresh listed before")
	}
	f.link.Respond("commands.list", menuCommands("hello", "fresh"))
	f.command("/skills")
	f.key("esc")
	if !menuShows(f, "fre", "fresh") {
		t.Fatalf("the menu did not take /skills' list:\n%s", f.screen())
	}
}

// TestSkillsHidesDormantPathsSkills: a skill with paths no file of the
// session brought in is not in /skills, as Claude Code 2.1.346 (nor in
// the menu: the daemon leaves it out of commands.list).
func TestSkillsHidesDormantPathsSkills(t *testing.T) {
	f := skillsFixture(t)
	f.link.Respond("skills.list", obj{"trusted": true, "skills": []obj{
		{"name": "always", "description": "Always", "scope": "user", "source": "user", "user_invocable": true, "active": true},
		{"name": "gostyle", "description": "Go style", "scope": "project", "source": ".claude", "user_invocable": true,
			"paths": []string{"**/*.go"}, "active": false},
		{"name": "docs", "description": "Docs rules", "scope": "project", "source": ".claude", "user_invocable": true,
			"paths": []string{"docs/**"}, "active": true},
	}})
	f.command("/skills")
	f.mustContain("2 skills", "always", "docs")
	f.mustNotContain("gostyle")
}

// TestSkillsNestedWithheldNote: Claude Code's /skills line when the Bash
// sandbox kept the project's subfolder skills out.
func TestSkillsNestedWithheldNote(t *testing.T) {
	f := skillsFixture(t)
	f.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	f.link.Respond("skills.list", obj{"trusted": true, "nested_withheld": true, "skills": []obj{
		{"name": "always", "description": "Always", "scope": "user", "source": "user", "user_invocable": true, "active": true},
	}})
	f.command("/skills")
	f.mustContain("Skills in this project's subfolders aren't loaded mid-session because the Bash sandbox has been on.")
}

// TestMentionAgentsRefetchOnExtensionsReloaded: the "@" list's agents
// are read again after extensions.reloaded (the daemon's watcher saw an
// agents folder change, OWN-064): at the next "@" when the list is
// closed, at once when it is open.
func TestMentionAgentsRefetchOnExtensionsReloaded(t *testing.T) {
	agents := []obj{{"name": "reviewer", "description": "Reviews diffs"}}
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("agent.definitions.list", func(any) (any, error) { return obj{"definitions": agents}, nil })
	}, "agent_definitions")
	f.typeText("ask @re")
	if !strings.Contains(f.screen(), "reviewer (agent)") {
		t.Fatalf("menu:\n%s", f.screen())
	}
	calls := len(f.link.CallsTo("agent.definitions.list"))
	// Open list: read again at once.
	agents = append(agents, obj{"name": "researcher", "description": "Digs"})
	f.emit(f.eph("extensions.reloaded", obj{"reason": "files_changed"}))
	if n := len(f.link.CallsTo("agent.definitions.list")); n != calls+1 {
		t.Fatalf("agent.definitions.list calls: %d, then %d", calls, n)
	}
	f.key("s")
	if !strings.Contains(f.screen(), "researcher (agent)") {
		t.Fatalf("the new agent is not offered:\n%s", f.screen())
	}
	// Closed list: read again at the next "@".
	f.m.comp.SetValue("")
	f.typeText("x")
	agents = append(agents, obj{"name": "rebaser", "description": "Rebases"})
	f.emit(f.eph("extensions.reloaded", obj{"reason": "files_changed"}))
	f.typeText(" @reb")
	if !strings.Contains(f.screen(), "rebaser (agent)") {
		t.Fatalf("the agent added while the list was closed is not offered:\n%s", f.screen())
	}
}
