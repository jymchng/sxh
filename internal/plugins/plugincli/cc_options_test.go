package plugincli

import (
	"os"
	"testing"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
)

// CONF-41: sxh plugin has Claude Code 2.1.339's subcommands and
// options (docs/cc-parity/cc-2.1.339-options.txt).
func TestOptionsMatchClaudeCode(t *testing.T) {
	f, err := os.Open("../../../docs/cc-parity/cc-2.1.339-options.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cc, err := cmdline.ReadOptionRecord(f)
	if err != nil {
		t.Fatal(err)
	}
	c := Tree()
	c.Link()
	sx := cmdline.OptionSets(c, "sxh plugin")
	// --mock-server is sxh's own: plugin eval runs this binary as the
	// suite's mock MCP server.
	allowed := func(path, flag string) bool { return path == "sxh plugin eval" && flag == "--mock-server" }
	for _, p := range cmdline.CompareOptions(cc, sx, "sxh plugin", allowed) {
		t.Error(p)
	}
}
