package server_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OWN-022: CLAUDE_CODE_DISABLE_ATTACHMENTS and simple mode
// (CLAUDE_CODE_SIMPLE, --bare) cut the notices of a model call as Claude
// Code 2.1.341 does (captures cc-2.1.341/disable-attachments; 2.1.337
// oVi under f3r). With the variable alone the system message is the
// agent types, the environment, the model and the date, in that order,
// with no deferred tools and no skill listing. In simple mode there is
// no notice at all, the system prompt is the identity line and
// "CWD: …\nDate: …", and the git status is not sent.
func TestAttachmentsGate(t *testing.T) {
	type sent struct {
		system   string
		notices  string
		messages string
	}
	run := func(t *testing.T, env map[string]string, configure map[string]any) (*e1, sent) {
		t.Helper()
		for k, v := range env {
			t.Setenv(k, v)
		}
		e := startE1(t, nil)
		ctx := context.Background()
		if _, err := exec.LookPath("git"); err == nil {
			for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "init"}} {
				cmd := exec.Command("git", args...)
				cmd.Dir = e.ws
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
		}
		if configure != nil {
			configure["session_id"] = e.sid
			if err := e.c.Do(ctx, "session.configure", configure, nil); err != nil {
				t.Fatal(err)
			}
		}
		e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
		var tr struct {
			ID string `json:"id"`
		}
		if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": "say hi"}, &tr); err != nil {
			t.Fatal(err)
		}
		e.waitTurn(tr.ID, "COMPLETED")
		reqs := e.d.Fake().Requests()
		req := reqs[len(reqs)-1]
		out := sent{system: req.System}
		for _, m := range req.Messages {
			text := m.Text()
			out.messages += string(m.Role) + ": " + text + "\n"
			if m.Role == providers.RoleSystem {
				out.notices += text + "\n"
			}
		}
		return e, out
	}
	const (
		envHead    = "# Environment"
		agentsHead = "Available agent types"
		dateHead   = "Today's date is "
		skillsHead = "The following skills are available"
		gitHead    = "# gitStatus"
	)

	t.Run("default", func(t *testing.T) {
		_, s := run(t, nil, nil)
		for _, want := range []string{envHead, agentsHead, dateHead, skillsHead} {
			if !strings.Contains(s.notices, want) {
				t.Fatalf("no %q in the notices:\n%s", want, s.notices)
			}
		}
		if strings.Index(s.notices, envHead) > strings.Index(s.notices, agentsHead) {
			t.Fatalf("the environment does not come first:\n%s", s.notices)
		}
		if strings.Contains(s.system, "CWD: ") {
			t.Fatalf("bare prompt in a normal session:\n%s", s.system)
		}
	})
	for _, name := range []string{"CLAUDE_CODE_DISABLE_ATTACHMENTS", "SXH_DISABLE_ATTACHMENTS"} {
		t.Run(name, func(t *testing.T) {
			_, s := run(t, map[string]string{name: "0"}, nil) // any value
			a, env, model, date := strings.Index(s.notices, agentsHead), strings.Index(s.notices, envHead),
				strings.Index(s.notices, "You are powered by the model"), strings.Index(s.notices, dateHead)
			if a < 0 || env < a || model < env || date < model {
				t.Fatalf("want the agent types, the environment, the model, the date (at %d %d %d %d):\n%s", a, env, model, date, s.notices)
			}
			for _, not := range []string{skillsHead, "deferred tools", "<total_tokens>"} {
				if strings.Contains(s.notices, not) {
					t.Fatalf("%q was sent:\n%s", not, s.notices)
				}
			}
			if strings.Contains(s.system, "CWD: ") || !strings.Contains(s.system, "\n") {
				t.Fatalf("the system prompt is not the default one:\n%.300s", s.system)
			}
		})
	}
	simple := func(t *testing.T, e *e1, s sent) {
		t.Helper()
		if strings.TrimSpace(s.notices) != "" {
			t.Fatalf("notices were sent in simple mode:\n%s", s.notices)
		}
		lines := strings.Split(s.system, "\n")
		if len(lines) != 3 || lines[1] != "CWD: "+e.ws || lines[2] != "Date: "+time.Now().Format("2006-01-02") {
			// A run over midnight would fail here once.
			t.Fatalf("system prompt %q, want the identity line, CWD: %s and the date", s.system, e.ws)
		}
		if strings.Contains(s.messages, gitHead) || strings.Contains(s.messages, envHead) {
			t.Fatalf("context was sent in simple mode:\n%s", s.messages)
		}
		if !strings.Contains(s.messages, "say hi") {
			t.Fatalf("the prompt was not sent:\n%s", s.messages)
		}
	}
	t.Run("CLAUDE_CODE_SIMPLE", func(t *testing.T) {
		e, s := run(t, map[string]string{"CLAUDE_CODE_SIMPLE": "1"}, nil)
		simple(t, e, s)
	})
	t.Run("bare", func(t *testing.T) {
		e, s := run(t, nil, map[string]any{"reduced_mode": "bare"})
		simple(t, e, s)
	})
	t.Run("CLAUDE_CODE_SIMPLE=0", func(t *testing.T) {
		_, s := run(t, map[string]string{"CLAUDE_CODE_SIMPLE": "0"}, nil) // not simple mode (live 2.1.341)
		if !strings.Contains(s.notices, envHead) || !strings.Contains(s.notices, skillsHead) {
			t.Fatalf("CLAUDE_CODE_SIMPLE=0 cut the notices:\n%s", s.notices)
		}
	})
}
