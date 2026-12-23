package version

import (
	"os"
	"strings"
	"testing"
)

// The VERSION file (the Makefile's version) and the default built into
// the binary name the same version: both are raised for every release.
func TestVersionFileMatchesTheDefault(t *testing.T) {
	raw, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if file := strings.TrimSpace(string(raw)); file != Version {
		t.Fatalf("VERSION says %q, internal/version says %q", file, Version)
	}
}
