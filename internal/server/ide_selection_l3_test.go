package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
)

// 01:104 (Claude Code 2.1.346 live, captures/cc-2.1.346/ide-selection
// 06-denied.txt): an editor selection in a file a Read deny rule covers
// is neither sent to the model nor shown as a row; another file is.
func TestIDESelectionDenied(t *testing.T) {
	user := filepath.Join(t.TempDir(), "settings.json")
	writeJSONFile(t, user, `{"permissions": {"deny": ["Read(**/secret.txt)"]}}`)
	t.Setenv(settings.EnvUserFile, user)
	e := startE1(t, nil)
	ctx := context.Background()
	for _, name := range []string{"secret.txt", "open.txt"} {
		if err := os.WriteFile(filepath.Join(e.ws, name), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	submit := func(prompt, file string) string {
		t.Helper()
		var tr struct {
			ID string `json:"id"`
		}
		sel := map[string]any{"file_path": filepath.Join(e.ws, file), "text": "x\n", "line_start": 1, "line_count": 1}
		if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": prompt, "ide_selection": sel}, &tr); err != nil {
			t.Fatal(err)
		}
		e.waitTurn(tr.ID, "COMPLETED")
		reqs := e.d.Fake().Requests()
		var all []string
		for _, m := range reqs[len(reqs)-1].Messages {
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok {
					all = append(all, tb.Text)
				}
			}
		}
		return strings.Join(all, "\n")
	}
	if got := submit("hidden", "secret.txt"); strings.Contains(got, "The user selected") {
		t.Errorf("a denied file was attached:\n%s", got)
	}
	if got := submit("shown", "open.txt"); !strings.Contains(got, "The user selected the lines 1 to 1 from "+filepath.Join(e.ws, "open.txt")+":\nx\n") {
		t.Errorf("selection not attached:\n%s", got)
	}
	var rows []string
	for _, it := range itemsOfType(listItems(t, e.c, e.sid), "user_message") {
		var c struct {
			Mentions []map[string]string `json:"mentions"`
		}
		_ = json.Unmarshal(it.Content, &c)
		for _, r := range c.Mentions {
			rows = append(rows, r["type"]+" "+r["path"])
		}
	}
	if strings.Join(rows, ",") != "ide_selection open.txt" {
		t.Errorf("rows %q", rows)
	}
}
