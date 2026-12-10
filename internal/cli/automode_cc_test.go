package cli

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
)

// CONF-41: sxh auto-mode has Claude Code 2.1.339's subcommands and
// options (docs/cc-parity/cc-2.1.339-options.txt).
func TestAutoModeOptionsMatchClaudeCode(t *testing.T) {
	f, err := os.Open("../../docs/cc-parity/cc-2.1.339-options.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cc, err := cmdline.ReadOptionRecord(f)
	if err != nil {
		t.Fatal(err)
	}
	c := autoModeTree(context.Background(), strings.NewReader(""), io.Discard, io.Discard)
	sx := cmdline.OptionSets(c, "sxh auto-mode")
	for _, p := range cmdline.CompareOptions(cc, sx, "sxh auto-mode", func(string, string) bool { return false }) {
		t.Error(p)
	}
}
