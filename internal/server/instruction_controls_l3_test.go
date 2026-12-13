package server_test

import (
	"context"
	"strings"
	"testing"
)

// Claude Code's instruction controls, read in the session's
// environment: CLAUDE_CODE_DISABLE_CLAUDE_MDS loads no instruction file
// (auto memory stays); bare mode (CLAUDE_CODE_SIMPLE, set by --bare)
// loads none and turns auto memory off; CLAUDE_CODE_DISABLE_AUTO_MEMORY
// turns auto memory off with 1 and forces it on with 0, over bare mode.
// In bare mode the system prompt is Claude Code's bare one (OWN-022: the
// identity line, CWD and Date), which has no memory section even when
// auto memory is forced on.
func TestInstructionControlsFromEnvironment(t *testing.T) {
	const memoryGuidance = "You have a persistent file-based memory at"
	for _, c := range []struct {
		name         string
		env          map[string]string
		instructions bool
		memory       bool
	}{
		{"default", nil, true, true},
		{"disable CLAUDE.md files", map[string]string{"CLAUDE_CODE_DISABLE_CLAUDE_MDS": "1"}, false, true},
		{"sxh name", map[string]string{"SXH_DISABLE_CLAUDE_MDS": "1"}, false, true},
		{"bare", map[string]string{"SXH_SIMPLE": "1"}, false, false},
		{"bare, memory forced on", map[string]string{"CLAUDE_CODE_SIMPLE": "1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "0"}, false, false},
		{"no auto memory", map[string]string{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			repo := gitRepo(t, map[string]string{"AGENTS.md": "R-AGENTS-MARKER\n", ".sxh/rules/go.md": "---\npaths: \"*.go\"\n---\nGO-RULE-MARKER\n"})
			d, userDir := startWS(t)
			writeFile(t, userDir, "instructions.md", "U-INSTR-MARKER\n")
			ctx := context.Background()
			cl := d.Client(t)
			sid := newSession(t, cl, repo, "controller")
			l, err := cl.InstructionsList(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(l.Files) > 0; got != c.instructions {
				t.Fatalf("instructions.list: %d files, want loaded=%v", len(l.Files), c.instructions)
			}
			submitAndWait(t, d, cl, sid, "hi", "COMPLETED")
			req := lastRequest(t, d)
			first := req.Messages[0].Text()
			if got := strings.Contains(first, "R-AGENTS-MARKER") && strings.Contains(first, "U-INSTR-MARKER"); got != c.instructions {
				t.Fatalf("instruction files in the prompt = %v, want %v:\n%s", got, c.instructions, first)
			}
			if got := strings.Contains(req.System, memoryGuidance); got != c.memory {
				t.Fatalf("memory guidance = %v, want %v", got, c.memory)
			}
		})
	}
}

// Safe mode (--safe-mode: session config reduced_mode = safe) loads no
// instruction file, as Claude Code 2.1.339 says in its notice: "all
// customizations are off (CLAUDE.md, skills, plugins, hooks, MCP,
// agents, and more)".
func TestSafeModeLoadsNoInstructionFiles(t *testing.T) {
	repo := gitRepo(t, map[string]string{"AGENTS.md": "R-AGENTS-MARKER\n"})
	d, userDir := startWS(t)
	writeFile(t, userDir, "instructions.md", "U-INSTR-MARKER\n")
	ctx := context.Background()
	cl := d.Client(t)
	sid := newSession(t, cl, repo, "controller")
	if l, err := cl.InstructionsList(ctx, sid); err != nil || len(l.Files) == 0 {
		t.Fatalf("before: %+v %v", l, err)
	}
	if err := cl.Do(ctx, "session.configure", map[string]any{"session_id": sid, "reduced_mode": "safe"}, nil); err != nil {
		t.Fatal(err)
	}
	l, err := cl.InstructionsList(ctx, sid)
	if err != nil || len(l.Files) != 0 {
		t.Fatalf("safe mode lists %d instruction files (%v)", len(l.Files), err)
	}
	submitAndWait(t, d, cl, sid, "hi", "COMPLETED")
	if first := lastRequest(t, d).Messages[0].Text(); strings.Contains(first, "R-AGENTS-MARKER") || strings.Contains(first, "U-INSTR-MARKER") {
		t.Fatalf("instruction files in a safe-mode prompt:\n%s", first)
	}
}
