package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// COMP-17: the files and folders a prompt names with "@" are read into
// the turn (feature mention_attachments) as Claude Code 2.1.339 sends
// them (captured 2026-12-10): the first "Called the ... tool" reminder is
// a user message of its own; the next user message holds the other
// reminders, each ending in a newline, then the prompt. A file outside
// the working directories is read too (only a deny rule keeps a file
// out); a missing file is left as text. The item records the rows the
// transcript shows.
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
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "secret.txt")
	must(os.WriteFile(outside, []byte("OUTSIDE\n"), 0o644))
	huge := strings.Repeat("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde\n", 5000) // 320,000 bytes
	must(os.WriteFile(filepath.Join(e.ws, "huge.txt"), []byte(huge), 0o644))
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})

	submit := func(prompt string) []providers.Message {
		t.Helper()
		var tr struct {
			ID string `json:"id"`
		}
		must(e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": prompt}, &tr))
		e.waitTurn(tr.ID, "COMPLETED")
		reqs := e.d.Fake().Requests()
		return reqs[len(reqs)-1].Messages
	}
	texts := func(m providers.Message) []string {
		var out []string
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				out = append(out, tb.Text)
			}
		}
		return out
	}

	a := filepath.Join(e.ws, "a.txt")
	dir := filepath.Join(e.ws, "src dir")
	prompt := `compare @a.txt and @"src dir" with @` + outside + ` and @nope.txt please`
	msgs := submit(prompt)
	last := len(msgs) - 1
	for last >= 0 && msgs[last].Role != providers.RoleUser {
		last-- // the first turn's system message (environment)
	}
	if last < 1 {
		t.Fatalf("messages: %+v", msgs)
	}
	first, second := texts(msgs[last-1]), texts(msgs[last])
	want1 := []string{"<system-reminder>\nCalled the Read tool with the following input: {\"file_path\":\"" + a + "\"}\n</system-reminder>"}
	want2 := []string{
		"<system-reminder>\nResult of calling the Read tool:\n1\talpha\n2\tbeta\n3\tgamma\n4\t\n</system-reminder>\n",
		"<system-reminder>\nCalled the Bash tool with the following input: {\"command\":\"ls '" + dir + "'\",\"description\":\"Lists files in " + dir + "\"}\n</system-reminder>\n",
		"<system-reminder>\nResult of calling the Bash tool:\nb.go\n</system-reminder>\n",
		"<system-reminder>\nCalled the Read tool with the following input: {\"file_path\":\"" + outside + "\"}\n</system-reminder>\n",
		"<system-reminder>\nResult of calling the Read tool:\n1\tOUTSIDE\n2\t\n</system-reminder>\n",
		prompt,
	}
	if !slices.Equal(first, want1) || msgs[last-1].Role != providers.RoleUser {
		t.Errorf("first mention message:\n%q\nwant\n%q", first, want1)
	}
	if !slices.Equal(second, want2) {
		t.Errorf("prompt message:\n%q\nwant\n%q", second, want2)
	}

	// The transcript rows.
	var rows []string
	for _, it := range itemsOfType(listItems(t, e.c, e.sid), "user_message") {
		var c struct {
			Mentions []map[string]string `json:"mentions"`
		}
		_ = json.Unmarshal(it.Content, &c)
		for _, r := range c.Mentions {
			rows = append(rows, r["type"]+" "+r["path"]+" "+r["detail"])
		}
	}
	rel, _ := filepath.Rel(e.ws, outside)
	if want := []string{"file a.txt 3 lines", "directory src dir/ ", "file " + filepath.ToSlash(rel) + " 1 line"}; !slices.Equal(rows, want) {
		t.Errorf("rows %q, want %q", rows, want)
	}

	// Read whole before and unchanged: no attachment, the row stays. Too
	// large for one Read: a system note after the prompt.
	prompt = "again @a.txt#L2-3 and @huge.txt"
	msgs = submit(prompt)
	n := len(msgs)
	note := "The user @-mentioned " + filepath.Join(e.ws, "huge.txt") + " (312.5KB). Its contents were not attached because the file is too large to read all at once. " +
		"Read it in portions with the offset and limit parameters, starting with a few hundred lines, or search for specific content instead of reading the whole file. " +
		"Only if you genuinely need all of it, call Read with allow_large: true, which reads it whole when it still fits in your context."
	if msgs[n-1].Role != providers.RoleSystem || !slices.Equal(texts(msgs[n-1]), []string{note}) ||
		msgs[n-2].Role != providers.RoleUser || !slices.Equal(texts(msgs[n-2]), []string{prompt}) {
		t.Errorf("second prompt: %q / %q", texts(msgs[n-2]), texts(msgs[n-1]))
	}
}
