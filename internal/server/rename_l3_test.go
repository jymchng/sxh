package server_test

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// /rename as Claude Code 2.1.337: session.generate_name names a session
// from its conversation (rename_generate_name), and the record's meta
// messages reach the model in <system-reminder> blocks.
func TestGenerateNameAndRecordMeta(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	caps, err := c.Capabilities(ctx)
	if err != nil || !hasString(caps.Features, "local_command_meta") || !hasString(caps.Features, "session_generate_name") ||
		!hasString(caps.Methods, "session.generate_name") {
		t.Fatalf("capabilities: %v %v", err, caps.Features)
	}
	var r struct {
		Name string `json:"name"`
	}
	if err := c.Do(ctx, "session.generate_name", map[string]any{"session_id": sid}, &r); err != nil || r.Name != "" {
		t.Fatalf("no conversation: %v %q", err, r.Name)
	}

	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{MatchSystem: "kebab-case name", Steps: []fake.ScriptStep{{Text: []string{`{"name":"Fix-calc-add"}`}}}, Then: "repeat_last"},
		{Match: "fix the calc add", Steps: []fake.ScriptStep{{Text: []string{"done"}}}, Then: "repeat_last"},
		{Match: "go on", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"},
	}})
	submitAndWait(t, d, c, sid, "fix the calc add", "COMPLETED")
	if err := c.Do(ctx, "session.generate_name", map[string]any{"session_id": sid}, &r); err != nil || r.Name != "Fix-calc-add" {
		t.Fatalf("generate_name: %v %q", err, r.Name)
	}
	var req *providers.Request
	for _, q := range d.Fake().Requests() {
		if q.System == ccprompt.SessionNameSystem {
			req = &q
		}
	}
	if req == nil || !strings.Contains(strings.Join(userTexts(*req), "\n"), "<conversation>\nfix the calc add\ndone\n</conversation>") {
		t.Fatalf("name request: %+v", req)
	}

	meta := `The user named this session "calc". This may indicate the session's focus or intent.`
	if err := c.Do(ctx, "session.record_local_command", map[string]any{
		"session_id": sid, "command": "rename", "args": "calc", "stdout": "Session renamed to: calc", "display": "system",
		"meta": []string{meta},
	}, nil); err != nil {
		t.Fatal(err)
	}
	err = c.Do(ctx, "session.record_local_command", map[string]any{
		"session_id": sid, "command": "rename", "stdout": "x", "meta": []string{" "},
	}, nil)
	wantCode(t, err, -32602, "empty meta")
	submitAndWait(t, d, c, sid, "go on", "COMPLETED")
	got := withoutUserContext(lastRequest(t, d))
	found := false
	for _, m := range got.Messages {
		for _, b := range m.Blocks {
			// In the prompt's message, a newline after it (the record
			// joins the next prompt: Claude Code 2.1.351).
			if tb, ok := b.(providers.TextBlock); ok && strings.TrimSuffix(tb.Text, "\n") == "<system-reminder>\n"+meta+"\n</system-reminder>" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("meta not sent:\n%s", strings.Join(userTexts(got), "\n"))
	}
}

// session.update {unique}: a name another live session holds gets a
// suffix (Claude Code's /rename collision).
func TestRenameUniqueAmongLiveSessions(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	caps, err := c.Capabilities(ctx)
	if err != nil || !hasString(caps.Features, "session_name_unique") {
		t.Fatalf("capabilities: %v %v", err, caps.Features)
	}
	a := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	b := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	var r struct {
		Name string `json:"name"`
	}
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": a, "name": "Calc Fix", "unique": true}, &r); err != nil || r.Name != "Calc Fix" {
		t.Fatalf("first: %v %q", err, r.Name)
	}
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": b, "name": "calc  fix", "unique": true}, &r); err != nil ||
		!regexp.MustCompile(`^calc  fix-[a-z]+-[a-z]+$`).MatchString(r.Name) {
		t.Fatalf("collision: %v %q", err, r.Name)
	}
	// Without unique the name is taken as is.
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": b, "name": "Calc Fix"}, &r); err != nil || r.Name != "Calc Fix" {
		t.Fatalf("plain: %v %q", err, r.Name)
	}
}
