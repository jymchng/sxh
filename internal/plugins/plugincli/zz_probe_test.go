package plugincli

import (
	"os"
	"strings"
	"testing"
)

// Scratch probe of implementer c2: removed before the report.
func TestZZProbe(t *testing.T) {
	a := os.Getenv("ZZ_ARGS")
	if a == "" {
		t.Skip()
	}
	if d := os.Getenv("ZZ_DIR"); d != "" {
		t.Chdir(d)
	}
	code := Run(strings.Split(a, "|"), os.Stdout, os.Stdout)
	os.Stdout.WriteString("[exit " + string(rune('0'+code)) + "]\n")
}
