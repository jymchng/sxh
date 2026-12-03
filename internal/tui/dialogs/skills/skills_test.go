package skills

import (
	"encoding/json"
	"strings"
	"testing"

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
	 "model_invocable": true, "user_invocable": true, "estimated_tokens": 312}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.EstimatedTokens != 312 || !s.ModelInvocable || invocation(s) != "" {
		t.Fatalf("%+v", s)
	}
	var c Command
	if err := json.Unmarshal([]byte(`{"name": "git:commit", "kind": "command", "description": "Commit staged changes",
	  "argument_hint": "[message]", "scope": "project", "source": ".sxh", "path": "/abs/ws/.sxh/commands/git/commit.md",
	  "allowed_tools": ["execute_shell"], "model": ""}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.label() != "/git:commit [message]" || c.AllowedTools[0] != "execute_shell" {
		t.Fatalf("%+v", c)
	}
}

func TestUsageIsNeverInvented(t *testing.T) {
	if usage(0) != "" || usage(-1) != "" || usage(3) != "loaded 3× since attach" {
		t.Fatal("usage wording")
	}
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()} // no session: no counts
	d := New(Data{Skills: SkillList{Skills: []Skill{{Name: "a\x1b[31m", Scope: "user", Source: "user", EstimatedTokens: 40, UserInvocable: true}}},
		CommandsNote: "why"})
	s := term.StripANSI(strings.Join(d.View(env, 100, 30), "\n"))
	if strings.Contains(s, "used") || strings.Contains(s, "loaded") && !strings.Contains(s, "if all were loaded") {
		t.Fatalf("usage without data:\n%s", s)
	}
	if !strings.Contains(s, "~40 tok · user only") || strings.Contains(s, "[31m") {
		t.Fatalf("row:\n%s", s)
	}
	d.HandleAction(env, keymap.TabsNext, "right")
	if s = term.StripANSI(strings.Join(d.View(env, 100, 30), "\n")); !strings.Contains(s, "why") {
		t.Fatalf("commands note:\n%s", s)
	}
}
