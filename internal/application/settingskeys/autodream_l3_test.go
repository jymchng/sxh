package settingskeys_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// MEM-AUTODREAM: autoDreamEnabled true, 24 hours and 5 other sessions
// after the last consolidation: a turn's end forks the session in the
// background with Claude Code's dream prompt; the fork may write memory
// .md files and rm them, anything else is refused with Claude Code's
// text; the session then shows "Improved N memories" and the lock file
// records the consolidation. Off by default.
func TestSettingsAutoDream(t *testing.T) {
	h := startKeys(t, "")
	mem := filepath.Join(h.dir, "mem")
	if err := os.MkdirAll(mem, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(mem, "old.md")
	if err := os.WriteFile(old, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Off by default: no fork.
	sid0 := h.session(map[string]any{"autoMemoryDirectory": mem})
	h.turn(sid0, "hi")
	ts, _ := h.d.App.Module("homestore").(interface {
		TranscriptPath(context.Context, string) string
	})
	if ts == nil {
		t.Skip("no home store in this daemon")
	}
	transcripts := filepath.Dir(ts.TranscriptPath(ctx, sid0))
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		if err := os.WriteFile(filepath.Join(transcripts, n+".jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	n0 := len(h.d.Fake().Requests())
	time.Sleep(300 * time.Millisecond)
	for _, r := range h.d.Fake().Requests()[n0:] {
		if strings.Contains(reqText(r), "# Dream: Memory Consolidation") {
			t.Fatal("a dream ran without autoDreamEnabled")
		}
	}

	// A team/ folder brings Claude Code's team memory section.
	if err := os.MkdirAll(filepath.Join(mem, "team"), 0o755); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(mem, "notes.md")
	write, _ := json.Marshal(map[string]any{"file_path": notes, "content": "- fact\n"})
	rm, _ := json.Marshal(map[string]any{"command": "rm -f " + old})
	curl, _ := json.Marshal(map[string]any{"command": "touch " + filepath.Join(h.ws, "x")})
	outside, _ := json.Marshal(map[string]any{"file_path": filepath.Join(h.ws, "x.md"), "content": "no"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "dream", Match: "# Dream: Memory Consolidation", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{
				{ID: "w1", Name: "Write", Args: write},
				{ID: "r1", Name: "Bash", Args: rm},
				{ID: "t1", Name: "Bash", Args: curl},
				{ID: "o1", Name: "Write", Args: outside},
			}},
			{Text: []string{"consolidated"}},
		}},
		{Name: "main", Match: "^go$", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}},
	}})
	sid := h.session(map[string]any{"autoMemoryDirectory": mem, "autoDreamEnabled": true})
	h.turn(sid, "go")

	var text string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && text == "" {
		items, _ := h.d.App.ConversationList(ctx, sid, 0, 1000)
		for _, it := range items {
			if it.Type == conversation.System && strings.Contains(string(it.Content), "memory_saved") {
				text = string(it.Content)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(text, "Improved 2 memories") {
		t.Fatalf("no memory_saved notice (got %q)", text)
	}
	var prompt, results string
	for _, r := range h.d.Fake().RequestsFor("dream") {
		prompt = reqText(r)
		for _, m := range r.Messages {
			for _, b := range m.Blocks {
				if tr, ok := b.(providers.ToolResultBlock); ok {
					results += tr.Content + "\n"
				}
			}
		}
	}
	for _, want := range []string{"Memory directory: `" + mem + "`", "Session transcripts: `" + transcripts + "`",
		"Sessions since last consolidation (6):", "\n- a\n", "**Tool constraints for this run:**",
		"## Team memory (`team/` subdirectory)\n\nThe `team/` subdirectory holds memories shared"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("dream prompt lacks %q:\n%s", want, prompt)
		}
	}
	if !strings.Contains(results, "Only read-only shell commands and rm (no flags except -f) of .md files under "+mem) ||
		!strings.Contains(results, "only Read, Grep, Glob, read-only Bash, and Edit/Write within "+mem+" are allowed") {
		t.Fatalf("refusals missing:\n%s", results)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("rm of a memory file did not run")
	}
	if _, err := os.Stat(filepath.Join(h.ws, "x")); err == nil {
		t.Fatal("a refused command ran")
	}
	if _, err := os.Stat(filepath.Join(mem, ".consolidate-lock")); err != nil {
		t.Fatal("no lock file")
	}
}

// Claude Code's pre-check (kjs): a rule that refuses memory writes (or
// asks for each) skips the dream, and the session is told once (wjs).
func TestSettingsAutoDreamRuleBlocks(t *testing.T) {
	h := startKeys(t, "")
	mem := filepath.Join(h.dir, "mem")
	if err := os.MkdirAll(mem, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	flag := map[string]any{"autoMemoryDirectory": mem, "autoDreamEnabled": true,
		"permissions": map[string]any{"deny": []string{"Edit(/" + mem + "/**)"}}}
	sid0 := h.session(map[string]any{"autoMemoryDirectory": mem})
	ts, _ := h.d.App.Module("homestore").(interface {
		TranscriptPath(context.Context, string) string
	})
	if ts == nil {
		t.Skip("no home store in this daemon")
	}
	h.turn(sid0, "hi")
	transcripts := filepath.Dir(ts.TranscriptPath(ctx, sid0))
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		if err := os.WriteFile(filepath.Join(transcripts, n+".jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sid := h.session(flag)
	h.turn(sid, "again")
	want := "Claude isn't saving memories to " + mem + " in the background: the deny rule \"Edit(/" + mem +
		"/**)\" (from command line arguments) blocks those writes. Saving resumes once that rule is removed or no longer covers that folder, and may then include what was skipped."
	var text string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && text == "" {
		items, _ := h.d.App.ConversationList(ctx, sid, 0, 1000)
		for _, it := range items {
			if it.Type == conversation.System && strings.Contains(string(it.Content), "isn't saving memories") {
				text = string(it.Content)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	var c struct{ Text, Level string }
	_ = json.Unmarshal([]byte(text), &c)
	if c.Text != want || c.Level != "warning" {
		t.Fatalf("notice %q", text)
	}
	for _, r := range h.d.Fake().Requests() {
		if strings.Contains(reqText(r), "# Dream: Memory Consolidation") {
			t.Fatal("a dream ran despite the deny rule")
		}
	}
	if _, err := os.Stat(filepath.Join(mem, ".consolidate-lock")); err == nil {
		t.Fatal("the lock was taken")
	}
}
