package automode

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// The classifier's blocks follow Claude Code 2.1.337's captured
// classifier request (docs/cc-parity/captures/permission-modes/
// claude-code/classifier-stage1-block.json): the prompt ends a
// breakpoint before the session context; one block per transcript
// line; the last user line and the action end breakpoints.
func TestCacheBlocks(t *testing.T) {
	system := SystemPrompt(Rules{}, Context{User: "me", WorkingDirs: []string{"/w"}})
	h := []Entry{{Role: RoleUser, Text: "list"}, {Tool: "Bash", Input: "ls"}, {Role: RoleUser, Text: "push it"}, {Role: RoleMeta, Text: "m"}}
	user := UserContent(h, Entry{Tool: "Bash", Input: "git push --force"}, stage1Suffix)
	sys, blocks := CacheBlocks(system, user)
	if len(sys) != 2 || !sys[0].Cache || sys[1].Cache || !strings.HasPrefix(sys[1].Text, "\n## Session Context") || providers.JoinSystem(sys) != system {
		t.Fatalf("system blocks = %+v", sys)
	}
	var joined strings.Builder
	var marked []string
	for _, b := range blocks {
		tb := b.(providers.TextBlock)
		joined.WriteString(tb.Text)
		if tb.CacheBreakpoint {
			marked = append(marked, strings.TrimSpace(tb.Text))
		}
	}
	if joined.String() != user {
		t.Fatalf("blocks do not add up to the user content:\n%s", joined.String())
	}
	if len(blocks) != 1+1+5+1+1 || blocks[0].(providers.TextBlock).Text != toolsBlock(nil) {
		t.Fatalf("blocks = %d", len(blocks))
	}
	want := []string{`{"user":"push it"}`, `{"Bash":"git push --force"}`}
	if strings.Join(marked, "|") != strings.Join(want, "|") {
		t.Fatalf("breakpoints on %q, want %q", marked, want)
	}
	// Stage 2 differs only after the transcript: the same breakpoints.
	_, b2 := CacheBlocks(system, UserContent(h, Entry{Tool: "Bash", Input: "git push --force"}, stage2Suffix))
	for i := 0; i < len(blocks)-1; i++ {
		if b2[i] != blocks[i] {
			t.Fatalf("stage 2 block %d differs", i)
		}
	}
}
