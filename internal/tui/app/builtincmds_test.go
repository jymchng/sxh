package app

import (
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/builtincmds"
	"github.com/sxh-io/sxh/internal/tui/commands"
)

// The daemon knows the built-in commands by internal/builtincmds; it
// must list exactly the terminal's table (names and aliases).
func TestBuiltinNamesMatchTheTable(t *testing.T) {
	var got []string
	for _, c := range commands.All() {
		for _, n := range append([]string{c.Name}, c.Aliases...) {
			if !strings.HasPrefix(n, "midturn-") { // registered by tests
				got = append(got, n)
			}
		}
	}
	sort.Strings(got)
	if strings.Join(got, " ") != strings.Join(builtincmds.Names, " ") {
		t.Fatalf("internal/builtincmds.Names differs from the command table:\n table: %v\n list:  %v", got, builtincmds.Names)
	}
}
