package plugincli

import (
	"context"
	"io"
	"strings"

	"github.com/sxh-io/sxh/internal/mods/testkit"
)

// runModTests is `sxh plugin test [dir]`.
func runModTests(args []string, stdout, stderr io.Writer) int {
	dir := "."
	for _, a := range args {
		if a == "--" {
			continue
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			dir = a
			break
		}
	}
	return testkit.Run(context.Background(), dir, stdout, stderr)
}
