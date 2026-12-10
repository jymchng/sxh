package extmodule_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A hook input carries scratchpad_dir when the session has a scratchpad
// (CLAUDE_CODE_SCRATCHPAD_DIR), as Claude Code's does; without one the
// key is absent (Claude Code: null in its own state, not sent).
func TestHookInputScratchpadDir(t *testing.T) {
	pad := t.TempDir()
	t.Setenv("CLAUDE_CODE_SCRATCHPAD_DIR", pad)
	logf := filepath.Join(t.TempDir(), "in.jsonl")
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: `cat >> '` + logf + `'; echo >> '` + logf + `'`})
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	b, err := os.ReadFile(logf)
	if err != nil {
		t.Fatal(err)
	}
	var in map[string]any
	if err := json.Unmarshal([]byte(strings.SplitN(string(b), "\n", 2)[0]), &in); err != nil {
		t.Fatal(err)
	}
	if in["scratchpad_dir"] != pad {
		t.Fatalf("scratchpad_dir = %v, want %s (input %s)", in["scratchpad_dir"], pad, b)
	}
}
