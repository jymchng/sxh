package bundledskills

import (
	"strings"
	"testing"
)

type terminalFacts struct{ testFacts }

func (terminalFacts) Terminal() bool { return true }

// A terminal session's /update-config lists the settings keys and names
// the files with their schemas; a -p run gets the whole schema (Claude
// Code 2.1.354, live, zst).
func TestUpdateConfigInTerminal(t *testing.T) {
	s, _ := Lookup("update-config")
	for _, args := range []string{"", "[hooks-only] add one"} {
		print, term := s.Render(args, &testFacts{}), s.Render(args, &terminalFacts{})
		if strings.Contains(print, "Base directory") || !strings.HasPrefix(term, "Base directory for this skill: ") {
			t.Fatalf("%q: base directory: print %.60q, terminal %.60q", args, print, term)
		}
		if args == "" && (!strings.Contains(print, "## Full Settings JSON Schema") ||
			!strings.Contains(term, "\n## All Settings\n") || strings.Contains(term, "Full Settings JSON Schema")) {
			t.Fatalf("schema: print %d bytes, terminal %d bytes", len(print), len(term))
		}
	}
}

// /loop asks for the longest Monitor its session has: 30 minutes in a
// terminal, 10 in a -p run.
func TestLoopMonitorTime(t *testing.T) {
	s, _ := Lookup("loop")
	for _, args := range []string{"check it", ""} {
		if got := s.Render(args, &testFacts{}); !strings.Contains(got, "timeout_ms: 600000") {
			t.Fatalf("%q -p: %s", args, got)
		}
		got := s.Render(args, &terminalFacts{})
		if !strings.Contains(got, "timeout_ms: 1800000") || strings.Contains(got, "10 minutes and") {
			t.Fatalf("%q terminal: %s", args, got)
		}
	}
}
