package mcpcli

import (
	"os"
	"testing"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
)

// CONF-41: sxh mcp has Claude Code 2.1.341's subcommands and options
// (docs/cc-parity/cc-2.1.341-options.txt).
func TestOptionsMatchClaudeCode(t *testing.T) {
	f, err := os.Open("../../../docs/cc-parity/cc-2.1.341-options.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cc, err := cmdline.ReadOptionRecord(f)
	if err != nil {
		t.Fatal(err)
	}
	sx := map[string]map[string]bool{"sxh mcp": {}}
	for _, c := range commands {
		flags := map[string]bool{}
		for _, o := range c.opts {
			for _, f := range []string{o.short, o.long} {
				if f != "" {
					flags[f] = true
				}
			}
		}
		sx["sxh mcp "+c.name] = flags
	}
	// "mcp list --json" came in 2.1.349, hidden from its help page (O-04).
	hidden := func(path, flag string) bool { return path == "sxh mcp list" && flag == "--json" }
	for _, p := range cmdline.CompareOptions(cc, sx, "sxh mcp", hidden) {
		t.Error(p)
	}
}
