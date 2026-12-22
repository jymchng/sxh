package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// D354-85: a search cut for a message sent now does not claim a time
// limit, and says when it has nothing to show (Claude Code 2.1.354, live,
// capture cc-2.1.354/search-cut-short).
func TestSearchCutShort(t *testing.T) {
	message, cancel := context.WithCancelCause(context.Background())
	cancel(fmt.Errorf("sent now: %w", tools.ErrMessageStop))
	limit := context.Background()
	esc, cancelEsc := context.WithCancelCause(context.Background())
	cancelEsc(errors.New("the user stopped it"))
	for _, tc := range []struct {
		name         string
		ctx          context.Context
		found, isErr bool
		want         string
	}{
		{"message, matches", message, true, false, "The search stopped before it finished, because a new message interrupted it. These results are incomplete: more matches may exist.\n\nFound 1 file\na.txt"},
		{"message, none", message, false, true, "[Request interrupted by user for tool use]\n\nThe search stopped before it finished, because a new message interrupted it. It is incomplete: no results are shown, but matches may exist."},
		{"time limit, matches", limit, true, false, "The search stopped before it finished, most likely at its time limit, so these results are incomplete: more matches may exist. Search a more specific path or pattern.\n\nFound 1 file\na.txt"},
		{"time limit, none", limit, false, true, "Ripgrep search timed out after 3 seconds. The search may have matched files but did not complete in time. Try searching a more specific path or pattern."},
	} {
		r := cutShort(tc.ctx, 3*time.Second, tc.found, "Found 1 file\na.txt", nil)
		if r.Output != tc.want || r.IsError != tc.isErr {
			t.Errorf("%s: error %v, %q", tc.name, r.IsError, r.Output)
		}
		if by, _ := r.Data[tools.DataStoppedByMessage].(bool); by != (tc.ctx == message) {
			t.Errorf("%s: stopped_by_message %v", tc.name, by)
		}
	}
	if tools.StoppedForMessage(esc) {
		t.Error("the user's stop is no message")
	}
}

// Grep and Glob end at a message sent now instead of searching on.
func TestSearchStopsForMessage(t *testing.T) {
	dir := t.TempDir()
	for i := range 600 { // the walk looks at its context every 256 entries
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.txt", i)), []byte("needle\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(tools.ErrMessageStop)
	for name, tool := range map[string]tools.Tool{"Grep": &searchText{ws: ws}, "Glob": &searchFiles{ws: ws}} {
		pattern := map[string]string{"Grep": "needle", "Glob": "*.txt"}[name]
		in, _ := json.Marshal(map[string]string{"pattern": pattern})
		r, err := tool.Execute(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(r.Output, "because a new message interrupted it.") || r.Data[tools.DataStoppedByMessage] != true {
			t.Errorf("%s: %.200q %v", name, r.Output, r.Data)
		}
	}
}
