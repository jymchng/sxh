package server_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// COMP-17: the files and folders a prompt names with "@" are read into
// the turn (feature mention_attachments) as Claude Code attaches them:
// "Called the Read tool ..." and "Result of calling the Read tool:" in
// <system-reminder> blocks before the prompt's text. A file outside the
// working directories (a Read that would ask) and a missing file are
// left as text.
func TestMentionAttachments(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	caps, err := e.c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, "mention_attachments") {
		t.Fatalf("mention_attachments is not advertised: %v", err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(e.ws, "src dir"), 0o755))
	must(os.WriteFile(filepath.Join(e.ws, "a.txt"), []byte("alpha\nbeta\ngamma\n"), 0o644))
	must(os.WriteFile(filepath.Join(e.ws, "src dir", "b.go"), []byte("package b\n"), 0o644))
	must(os.WriteFile(filepath.Join(e.ws, "src dir", ".hidden"), []byte("x"), 0o644))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	must(os.WriteFile(outside, []byte("SECRET-OUTSIDE\n"), 0o644))
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})

	prompt := `compare @a.txt, @a.txt#L2-3 and @"src dir" with @` + outside + ` and @nope.txt please`
	var tr struct {
		ID string `json:"id"`
	}
	must(e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": prompt}, &tr))
	e.waitTurn(tr.ID, "COMPLETED")
	reqs := e.d.Fake().Requests()
	var blocks []string
	for i := len(reqs[len(reqs)-1].Messages) - 1; i >= 0 && blocks == nil; i-- {
		if m := reqs[len(reqs)-1].Messages[i]; m.Role == providers.RoleUser {
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok {
					blocks = append(blocks, tb.Text)
				}
			}
		}
	}
	ws, _ := filepath.EvalSymlinks(e.ws)
	all := strings.Join(blocks, "\n")
	a := filepath.Join(e.ws, "a.txt")
	for _, want := range []string{
		"<system-reminder>\nCalled the Read tool with the following input: {\"file_path\":\"" + a + "\"}\n</system-reminder>",
		"<system-reminder>\nResult of calling the Read tool:\n",
		"alpha", "gamma",
		"Called the Read tool with the following input: {\"file_path\":\"" + a + "\",\"limit\":2,\"offset\":2}",
		"Called the Bash tool with the following input: {\"command\":\"ls '" + filepath.Join(e.ws, "src dir") + "'\",\"description\":\"Lists files in " + filepath.Join(e.ws, "src dir") + "\"}",
		"<system-reminder>\nResult of calling the Bash tool:\nb.go\n</system-reminder>",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the request lacks %q (workspace %s)\n%s", want, ws, all)
		}
	}
	if strings.Contains(all, "SECRET-OUTSIDE") || strings.Contains(all, "nope.txt\"") {
		t.Errorf("a file outside the working directories or a missing one was attached:\n%s", all)
	}
	if len(blocks) == 0 || blocks[len(blocks)-1] != prompt {
		t.Fatalf("the prompt is not the last block: %q", blocks)
	}
}
