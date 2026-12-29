package skills

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func TestDecodeProtocolExamples(t *testing.T) {
	var s Skill
	if err := json.Unmarshal([]byte(`{"name": "pdf-tools", "description": "Extract text from PDFs ...", "when_to_use": "",
	 "argument_hint": "", "scope": "user", "source": "user", "plugin": "",
	 "path": "/home/u/.config/sxh/skills/pdf/SKILL.md", "dir": "/home/u/.config/sxh/skills/pdf",
	 "model_invocable": true, "user_invocable": true, "estimated_tokens": 312, "override": "name-only"}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.EstimatedTokens != 312 || !s.ModelInvocable || s.Override != "name-only" || Source(s) != "user" {
		t.Fatalf("%+v", s)
	}
	var c Command
	if err := json.Unmarshal([]byte(`{"name": "git:commit", "kind": "command", "description": "Commit staged changes",
	  "argument_hint": "[message]", "scope": "project", "source": ".sxh", "path": "/abs/ws/.sxh/commands/git/commit.md",
	  "allowed_tools": ["Bash"], "model": ""}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.AllowedTools[0] != "Bash" {
		t.Fatalf("%+v", c)
	}
}

// Claude Code's token words: "< 20" under 20, else "~N" to the ten.
func TestTokenText(t *testing.T) {
	for n, want := range map[int]string{0: "< 20", 19: "< 20", 20: "~20", 24: "~20", 25: "~30", 312: "~310"} {
		if got := TokenText(n); got != want {
			t.Fatalf("TokenText(%d) = %q, want %q", n, got, want)
		}
	}
	if n := ListingTokens(Skill{Name: "abcd", Description: "efg"}); n != 2 { // "abcd efg" = 8 chars
		t.Fatalf("ListingTokens = %d", n)
	}
}

func TestCycleAndSave(t *testing.T) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	d := New(Data{Skills: SkillList{Skills: []Skill{{Name: "a\x1b[31m", Scope: "user", Source: "user", UserInvocable: true}}}})
	s := term.StripANSI(strings.Join(d.View(env, 100, 30), "\n"))
	if !strings.Contains(s, "✔ a") || strings.Contains(s, "[31m") {
		t.Fatalf("row:\n%s", s)
	}
	for _, want := range []string{"name-only", "user-only", ""} {
		d.HandleKey(env, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		s = term.StripANSI(strings.Join(d.View(env, 100, 30), "\n"))
		if want != "" && !strings.Contains(s, want+" · user") {
			t.Fatalf("want %q:\n%s", want, s)
		}
	}
	if !strings.Contains(s, "◯ a") {
		t.Fatalf("off:\n%s", s)
	}
	_, cmd := d.HandleAction(env, keymap.SelectCancel, "esc")
	sv, ok := cmd().(Save)
	if !ok || sv.Changes["a\x1b[31m"] != "off" || sv.Before["a\x1b[31m"] != "on" {
		t.Fatalf("save = %#v", cmd())
	}
	// No skills: Esc closes without a Save.
	e := New(Data{})
	if _, cmd := e.HandleAction(env, keymap.SelectCancel, "esc"); cmd == nil {
		t.Fatal("no close")
	} else if _, isSave := cmd().(Save); isSave {
		t.Fatal("Save with no skills")
	}
}

// Claude Code's usage text of a skill: "never used", "2× today".
func TestUsageText(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	ms := func(tm time.Time) int64 { return tm.UnixMilli() }
	for _, tc := range []struct {
		count int
		at    int64
		want  string
	}{
		{0, 0, "never used"},
		{2, ms(now.Add(-time.Hour)), "2× today"},
		{1, ms(now.Add(-20 * time.Hour)), "1× yesterday"},
		{5, ms(now.Add(-3 * 24 * time.Hour)), "5× 3d ago"},
	} {
		if got := UsageText(tc.count, tc.at, now); got != tc.want {
			t.Errorf("UsageText(%d) = %q, want %q", tc.count, got, tc.want)
		}
	}
}

// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-skills.txt)
// leaves its bundled skills out of /skills: a session with only those
// shows "No skills yet".
func TestBundledSkillsAreNotListed(t *testing.T) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	d := New(Data{Skills: SkillList{Skills: []Skill{{Name: "simplify", Scope: "bundled", Source: "bundled"}}}})
	s := term.StripANSI(strings.Join(d.View(env, 100, 30), "\n"))
	if !strings.Contains(s, "No skills yet") || strings.Contains(s, "simplify") {
		t.Fatalf("bundled only:\n%s", s)
	}
	d.Set(Data{Skills: SkillList{Skills: []Skill{{Name: "simplify", Scope: "bundled"}, {Name: "mine", Scope: "user", Source: "user"}}}})
	s = term.StripANSI(strings.Join(d.View(env, 100, 30), "\n"))
	if !strings.Contains(s, "mine") || strings.Contains(s, "simplify") || !strings.Contains(s, "1 skill") {
		t.Fatalf("mixed:\n%s", s)
	}
}

// Claude Code 2.1.358 (live, captures cc-2.1.358/extensions-tui): a
// plugin's skill is "locked by plugin", the rows carry no usage, and the
// footer starts with the arrows.
func TestRows358(t *testing.T) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(), Gate: func(string) bool { return true }}
	d := New(Data{Skills: SkillList{Skills: []Skill{
		{Name: "alpha:sk1", Scope: "user", Source: "plugin:alpha", Plugin: "alpha"},
		{Name: "uskill", Scope: "user", Source: "user", UsageCount: 2, LastUsedAt: 1},
	}}})
	s := term.StripANSI(strings.Join(d.View(env, 100, 30), "\n"))
	for _, want := range []string{"✔ alpha:sk1   locked by plugin · < 20 tokens", "✔ uskill      user · < 20 tokens", "↑/↓ to navigate · space to change · / to search · t to sort · esc to close"} {
		if !strings.Contains(s, want) {
			t.Fatalf("lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "never used") || strings.Contains(s, "2×") {
		t.Fatalf("usage shown:\n%s", s)
	}
}

// Claude Code 2.1.358 (live, captures cc-2.1.358/extensions-tui): the
// commands of the command folders are rows of /skills ("5 skills" with
// the project command pc), and Space switches them as skills.
func TestFolderCommandsAreRows(t *testing.T) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(), Gate: func(string) bool { return true }}
	d := New(Data{Skills: SkillList{
		Skills: []Skill{
			{Name: "alpha:sk1", Scope: "user", Source: "plugin:alpha", Plugin: "alpha"},
			{Name: "named", Scope: "project", Source: "project"},
			{Name: "pskill", Scope: "project", Source: "project"},
			{Name: "uskill", Scope: "user", Source: "user"},
		},
		Commands: []Skill{{Name: "pc", Description: "Project command", Scope: "project", Source: "project"}},
	}})
	s := term.StripANSI(strings.Join(d.View(env, 80, 30), "\n"))
	want := "  5 skills\n\n  ⌕ Search skills…\n\n" +
		"  ❯ ✔ alpha:sk1   locked by plugin · < 20 tokens\n" +
		"    ✔ named       project · < 20 tokens\n" +
		"    ✔ pc          project · < 20 tokens\n" +
		"    ✔ pskill      project · < 20 tokens\n" +
		"    ✔ uskill      user · < 20 tokens\n"
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		lines = append(lines, strings.TrimRight(l, " "))
	}
	if got := strings.Join(lines, "\n"); !strings.Contains(got, want) {
		t.Fatalf("the list:\n%s\nwant:\n%s", got, want)
	}
	d.HandleAction(env, keymap.SelectNext, "down")
	d.HandleAction(env, keymap.SelectNext, "down")
	d.HandleKey(env, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if ch, before := d.Changes(); ch["pc"] != "name-only" || before["pc"] != "on" || len(ch) != 1 {
		t.Fatalf("changes = %v (before %v)", ch, before)
	}
}
