package permissions

import "testing"

// MEM-AUTODREAM: the memory agent's rm of memory .md files (Claude
// Code's Ro and BEt).
func TestMemoryAgentRemoval(t *testing.T) {
	dir := "/home/u/.claude/projects/p/memory"
	for cmd, want := range map[string]bool{
		"rm " + dir + "/a.md":                     true,
		"rm -f " + dir + "/a.md " + dir + "/b.md": true,
		"rm -- " + dir + "/-x.md":                 true,
		"rm -rf " + dir + "/a.md":                 false,
		"rm " + dir + "/a.txt":                    false,
		"rm " + dir + "/*.md":                     false,
		"rm a.md":                                 false,
		"rm /etc/a.md":                            false,
		"rm " + dir + "/.git/x.md":                false,
		"rm " + dir + "/agents/x.md":              false,
		"rm " + dir + "/a.md; ls":                 false,
		"rm " + dir + "/../a.md":                  false,
		"rm":                                      false,
		"ls " + dir:                               false,
	} {
		if got := MemoryAgentRemoval(cmd, dir); got != want {
			t.Errorf("MemoryAgentRemoval(%q) = %v, want %v", cmd, got, want)
		}
	}
}
