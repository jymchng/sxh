package extmodule_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// MEM-04: a file another instruction file imports (@path) is loaded
// with Claude Code's InstructionsLoaded reason "include" and names its
// importer in parent_file_path.
func TestInstructionsLoadedInclude(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, map[string]string{"AGENTS.md": "Rules: see @extra.md\n", "extra.md": "Extra rule.\n"}, func(c *config.Config) {
		c.Hooks.InstructionsLoaded = hookList(log.spec("InstructionsLoaded", "", ""))
	})
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	if tr := e.run(e.c, sid, "hi"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	extra, agents := filepath.Join(e.ws, "extra.md"), filepath.Join(e.ws, "AGENTS.md")
	waitFor(t, "the include payload", func() bool {
		for _, p := range log.read("InstructionsLoaded") {
			if p["file_path"] == extra {
				if p["load_reason"] != "include" || p["parent_file_path"] != agents {
					t.Fatalf("payload %v", p)
				}
				return true
			}
		}
		return false
	})
}
