package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.358 (live, auto-agent-dups): of the files of one
// folder that give one name, the file that sorts last is the agent,
// whatever order the folder lists them in.
func TestDuplicateAgentNamesLastFileWins(t *testing.T) {
	dir := t.TempDir()
	// Made in an order that is neither sorted nor reversed.
	for _, n := range []string{"zzdup", "adup", "ztools"} {
		body := "---\nname: ztools\ndescription: ztools from " + n + ".md\n---\nBody of " + n + ".\n"
		if err := os.WriteFile(filepath.Join(dir, n+".md"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "other.md"), []byte("---\nname: other\ndescription: another\n---\nBody.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	defs, diags := loadDir(dir, "project", "")
	if len(defs) != 2 {
		t.Fatalf("definitions: %+v", defs)
	}
	for _, d := range defs {
		if d.Name == "ztools" && (d.Description != "ztools from zzdup.md" || filepath.Base(d.Path) != "zzdup.md" || !strings.Contains(d.SystemPrompt, "Body of zzdup.")) {
			t.Fatalf("ztools is %s (%q)", d.Path, d.Description)
		}
	}
	var lost []string
	for _, d := range diags {
		if strings.Contains(d.Reason, `duplicate name "ztools"`) {
			lost = append(lost, filepath.Base(d.Path))
		}
	}
	if strings.Join(lost, ",") != "adup.md,ztools.md" {
		t.Fatalf("files reported as duplicates: %v (%+v)", lost, diags)
	}
}
