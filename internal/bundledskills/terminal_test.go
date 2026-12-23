package bundledskills

import (
	"os"
	"path/filepath"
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

// The types of plugin-authoring give the tools as the session offers them
// (live 2.1.354): a terminal's Monitor may wait 30 minutes, a -p run's 10.
func TestPluginTypesOfTheSession(t *testing.T) {
	s, _ := Lookup("plugin-authoring")
	read := func(f Facts) string {
		dir, err := ExtractFor(s, f)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "types", "claude-code.d.ts"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	print, term := read(&testFacts{}), read(&terminalFacts{})
	for text, in := range map[string][2]bool{
		"are capped to 600000ms": {true, false}, "are capped to 1800000ms": {false, true},
		"who can raise the max with BASH_MAX_TIMEOUT_MS": {true, false},
	} {
		if strings.Contains(print, text) != in[0] || strings.Contains(term, text) != in[1] {
			t.Errorf("%q: print %v, terminal %v", text, strings.Contains(print, text), strings.Contains(term, text))
		}
	}
}
