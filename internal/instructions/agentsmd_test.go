package instructions

import (
	"path/filepath"
	"reflect"
	"testing"
)

// INSTR-AGENTS-MD: cc-plugin-agents-md's modes. By default AGENTS.md
// loads only in a project without CLAUDE.md (nested ones too); "both"
// loads it beside CLAUDE.md; "claude-md" never; "managed-only" drops the
// project and user files.
func TestAgentsMDModes(t *testing.T) {
	tr := newTree(t)
	write(t, filepath.Join(tr.ws, "AGENTS.md"), "ws agents")
	write(t, filepath.Join(tr.ws, ".claude", "AGENTS.md"), "ws dot claude agents")
	write(t, filepath.Join(tr.ws, "sub", "AGENTS.md"), "sub agents")
	write(t, filepath.Join(tr.userDir, "AGENTS.md"), "user")
	inTree := func(o Options) []string { return loaded(Bundle{Files: treeOnly(tr, Discover(o).Files)}) }

	o := tr.opts()
	o.AgentsMode = ""
	want := []string{filepath.Join(tr.userDir, "AGENTS.md"), filepath.Join(tr.ws, "AGENTS.md"), filepath.Join(tr.ws, ".claude", "AGENTS.md")}
	if got := inTree(o); !reflect.DeepEqual(got, want) {
		t.Fatalf("no CLAUDE.md, default: %v", got)
	}
	if got := OnDemandFor(o, "sub/x.go"); !reflect.DeepEqual(got, []string{filepath.Join(tr.ws, "sub", "AGENTS.md")}) {
		t.Fatalf("nested AGENTS.md without CLAUDE.md: %v", got)
	}

	// A CLAUDE.md above the workspace makes it a CLAUDE.md project.
	write(t, filepath.Join(tr.repo, "CLAUDE.md"), "repo claude")
	if got := inTree(o); !reflect.DeepEqual(got, []string{filepath.Join(tr.userDir, "AGENTS.md"), filepath.Join(tr.repo, "CLAUDE.md")}) {
		t.Fatalf("CLAUDE.md project, default: %v", got)
	}
	if got := OnDemandFor(o, "sub/x.go"); len(got) != 0 {
		t.Fatalf("nested AGENTS.md in a CLAUDE.md project: %v", got)
	}
	o.Activated = []string{filepath.Join(tr.ws, "sub", "AGENTS.md")}
	if got := inTree(o); len(got) != 2 {
		t.Fatalf("activated nested AGENTS.md loaded in a CLAUDE.md project: %v", got)
	}
	o.Activated = nil

	o.AgentsMode = AgentsBoth
	want = []string{filepath.Join(tr.userDir, "AGENTS.md"), filepath.Join(tr.repo, "CLAUDE.md"), filepath.Join(tr.ws, "AGENTS.md"), filepath.Join(tr.ws, ".claude", "AGENTS.md")}
	if got := inTree(o); !reflect.DeepEqual(got, want) {
		t.Fatalf("both: %v", got)
	}
	o.AgentsMode = AgentsClaudeOnly
	if got := inTree(o); !reflect.DeepEqual(got, []string{filepath.Join(tr.userDir, "AGENTS.md"), filepath.Join(tr.repo, "CLAUDE.md")}) {
		t.Fatalf("claude-md: %v", got)
	}
	o.AgentsMode = AgentsManagedOnly
	if got := inTree(o); len(got) != 0 {
		t.Fatalf("managed-only: %v", got)
	}

	// An AGENTS.md repeating a loaded CLAUDE.md is skipped.
	write(t, filepath.Join(tr.ws, "AGENTS.md"), "repo claude\n")
	o.AgentsMode = AgentsBoth
	if got := inTree(o); len(got) != 3 {
		t.Fatalf("repeated content: %v", got)
	}
}

func TestAgentsModeSetting(t *testing.T) {
	for _, c := range []struct {
		enabled  bool
		files    any
		legacy   any
		expected string
	}{
		{true, nil, nil, AgentsFallback},
		{true, "claude-md-and-agents-md", nil, AgentsBoth},
		{true, "bogus", nil, AgentsFallback},
		{true, nil, "none", AgentsManagedOnly},
		{true, nil, "both", AgentsBoth},
		{true, nil, "weird", AgentsClaudeOnly},
		{true, "claude-md", "both", AgentsClaudeOnly},
		{false, AgentsBoth, nil, AgentsClaudeOnly},
	} {
		if got := AgentsMode(c.enabled, c.files, c.legacy); got != c.expected {
			t.Errorf("AgentsMode(%v, %v, %v) = %s, want %s", c.enabled, c.files, c.legacy, got, c.expected)
		}
	}
}
