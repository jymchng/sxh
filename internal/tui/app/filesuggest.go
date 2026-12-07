package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// fileSuggestion (Claude Code 2.1.337): {"type": "command", "command":
// "..."} replaces the built-in file index of "@" completion. The command
// runs through `sh -c` in the session's directory with a JSON document
// on stdin (session_id, cwd, query, as a hook input) and prints one path
// per line; it has 5 seconds. It follows the hook policy of the status
// line (disableAllHooks, allowManagedHooksOnly).

const fileSuggestionTimeout = 5 * time.Second

// fileSuggestionCap bounds what is read from the command.
const fileSuggestionCap = 1 << 20

// fileSuggestionCommand is the configured command, or "".
func (m *Model) fileSuggestionCommand() string {
	raw := m.hookCommandSetting(prefs.FileSuggestion)
	if len(raw) == 0 {
		return ""
	}
	var v struct {
		Type    string `json:"type"`
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Type != "command" {
		return ""
	}
	return strings.TrimSpace(v.Command)
}

// runFileSuggestion runs the command off the Update loop.
func (m *Model) runFileSuggestion(seq int, command, q string) tea.Cmd {
	info := m.s.Info()
	dir := info.WorkspacePath
	if dir == "" {
		dir = m.o.Workspace
	}
	input, _ := json.Marshal(map[string]any{
		"session_id": info.ID, "cwd": dir, "hook_event_name": "FileSuggestion", "query": q,
	})
	ctx := m.ctx
	return func() tea.Msg {
		paths, err := fileSuggestions(ctx, command, dir, input)
		out := mentionFilesMsg{seq: seq, total: len(paths)}
		if err != nil {
			// Claude Code shows no rows when the helper fails.
			out.total = 0
		}
		for _, p := range paths {
			kind := composer.MentionFile
			if strings.HasSuffix(p, "/") {
				kind = composer.MentionDir
			}
			out.files = append(out.files, composer.Mention{Kind: kind, Value: p})
		}
		return out
	}
}

// fileSuggestions runs command and returns the trimmed, non-empty lines
// of its stdout; a failure or a non-zero exit gives none.
func fileSuggestions(ctx context.Context, command, dir string, input []byte) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, fileSuggestionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		cmd.Dir = dir // the daemon may run on another machine
	}
	cmd.Stdin = bytes.NewReader(input)
	var out limitedBuffer
	cmd.Stdout = &out
	cmd.WaitDelay = 200 * time.Millisecond
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	var paths []string
	for _, l := range strings.Split(out.b.String(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			paths = append(paths, term.Sanitize(l, term.Inline))
		}
	}
	return paths, nil
}

type limitedBuffer struct{ b bytes.Buffer }

func (c *limitedBuffer) Write(p []byte) (int, error) {
	if room := fileSuggestionCap - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
