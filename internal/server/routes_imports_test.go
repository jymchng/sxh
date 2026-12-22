package server_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// External imports (Claude Code 2.1.354, live: docs/cc-parity/captures/
// cc-2.1.354/external-imports): workspace.imports.get lists the files
// outside the folder that its instruction files import, through links too;
// they reach the model only after workspace.imports.set allowed them.
func TestExternalImportsQuestion(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, outside, "o.md", "OUTSIDE-MARKER\n")
	ws := gitRepo(t, map[string]string{"CLAUDE.md": "HEAD-MARKER @" + filepath.Join(outside, "o.md") + "\n"})
	d, _ := startWS(t)
	c := d.Client(t)
	ctx := context.Background()
	info, err := c.WorkspaceImportsGet(ctx, ws)
	if err != nil || len(info.Files) != 1 || filepath.Base(info.Files[0]) != "o.md" || info.Approved || info.Asked {
		t.Fatalf("before the answer: %+v %v", info, err)
	}
	sent := func(name string) string {
		sid := newSession(t, c, ws, "controller")
		submitAndWait(t, d, c, sid, name, "COMPLETED")
		return requestText(lastRequest(t, d))
	}
	if s := sent("one"); !strings.Contains(s, "HEAD-MARKER") || strings.Contains(s, "OUTSIDE-MARKER") {
		t.Fatalf("before the answer the model got\n%s", s)
	}
	if info, err = c.WorkspaceImportsSet(ctx, ws, false); err != nil || info.Approved || !info.Asked {
		t.Fatalf("No: %+v %v", info, err)
	}
	if s := sent("two"); strings.Contains(s, "OUTSIDE-MARKER") {
		t.Fatal("a No loads the file")
	}
	if info, err = c.WorkspaceImportsSet(ctx, ws, true); err != nil || !info.Approved || !info.Asked {
		t.Fatalf("Yes: %+v %v", info, err)
	}
	if s := sent("three"); !strings.Contains(s, "OUTSIDE-MARKER") {
		t.Fatalf("after the Yes the model got\n%s", s)
	}
	for _, p := range []map[string]any{{"path": ws}, {"path": "rel", "approved": true}} {
		if err := c.Do(ctx, "workspace.imports.set", p, nil); err == nil {
			t.Errorf("%v was taken", p)
		}
	}
}
