package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CONF-41: the help page of each Claude Code command is Claude Code
// 2.1.337's (study 1.2), with sxh's names. testdata/help holds the
// expected pages, made from Claude Code's by replacing claude with sxh;
// the few deliberate differences are edited into them (auth login and
// logout, which sxh does not have, say so; auth set and remove are sxh
// additions, AUTH-01).
func TestCommandHelpMatchesClaudeCode(t *testing.T) {
	files, err := filepath.Glob("testdata/help/*.txt")
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden help pages: %v", err)
	}
	for _, file := range files {
		want, _ := os.ReadFile(file)
		name := strings.TrimSuffix(filepath.Base(file), ".txt")
		cmd := rootCommand()
		cmd.Link()
		for _, part := range strings.Split(name, "_") {
			if cmd = cmd.Find(part); cmd == nil {
				t.Fatalf("%s: no command %q", name, part)
			}
		}
		// Words and order, not line breaks: "sxh" is shorter than
		// "Claude Code", so lines wrap at other places (the layout itself
		// is checked against Claude Code's pages in internal/cli/cmdline).
		if got := cmd.Help(80); strings.Join(strings.Fields(got), " ") != strings.Join(strings.Fields(string(want)), " ") {
			t.Errorf("%s --help:\n--- got\n%s\n--- want\n%s", name, got, want)
		}
	}
}

// writeGolden rewrites one golden page from the current help (go test
// -run TestWriteHelpGolden -args name); for the deliberate differences.
func TestWriteHelpGolden(t *testing.T) {
	name := os.Getenv("SXH_WRITE_HELP_GOLDEN")
	if name == "" {
		t.Skip("set SXH_WRITE_HELP_GOLDEN=<command>")
	}
	cmd := rootCommand()
	cmd.Link()
	for _, part := range strings.Split(name, "_") {
		cmd = cmd.Find(part)
	}
	if err := os.WriteFile(filepath.Join("testdata/help", name+".txt"), []byte(cmd.Help(80)), 0o644); err != nil {
		t.Fatal(err)
	}
}
