package history

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Claude Code 2.1.337 attaches, after a compaction, the files the model
// had read (bundle Bzs): the restoreFiles most recently modified, each
// whole when it holds at most restoreFileTokens tokens (else a note
// that it was read), at most restoreTotalTokens in all; a file whose
// Read call the compaction kept, an instructions (memory) file and the
// plan file are left out. The files attached count as read again: Edit
// and Write need no new read.
const (
	restoreFiles       = 5     // hNt
	restoreFileTokens  = 5000  // J5
	restoreTotalTokens = 50000 // Azs
	// restoreCandidates bounds the paths a compaction records.
	restoreCandidates = 50
)

// NoticeRestoredFiles is the kind of the files attached after a
// compaction (Claude Code's file and compact_file_reference
// attachments).
const NoticeRestoredFiles = "post_compact_files"

// instructionFiles are the memory files Claude Code never restores.
var instructionFiles = map[string]bool{"CLAUDE.md": true, "CLAUDE.local.md": true, "AGENTS.md": true}

// restoredFilesNotice gives the files read before the latest
// compaction, once per compaction (the state is its id).
func (m *Module) restoredFilesNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if info.SessionID == "" {
		return "", announced, nil
	}
	// Metadata first (PERF-DMN-04): only the compaction items, through
	// the (session_id, type, seq) index. The view of the compactions alone
	// orders them as the full view does (View keeps entries sorted by
	// position and only a compaction moves), so its last entry is the
	// latest compaction of the full view.
	db := m.svc.DB().SQL()
	comps, err := m.hist.VisibleOfTypesTx(ctx, db, info.SessionID, 0, string(ItemCompaction))
	if err != nil || len(comps) == 0 {
		return "", announced, nil
	}
	cview := View(comps)
	if len(cview) == 0 || cview[len(cview)-1].ID == announced {
		return "", announced, nil
	}
	latest := cview[len(cview)-1]
	c, err := DecodeCompaction(latest)
	if err != nil || len(c.RestoreFiles) == 0 {
		return "", latest.ID, nil
	}
	// The Read calls the view keeps after it: the tool calls from its
	// first position on, placed in the view with the compactions.
	from := c.FromSeq
	if from <= 0 {
		from = 1
	}
	calls, err := m.hist.VisibleOfTypesTx(ctx, db, info.SessionID, from-1, string(conversation.ToolCall))
	if err != nil {
		return "", announced, nil
	}
	view := View(mergeBySeq(comps, calls))
	at := -1
	for i, it := range view {
		if it.ID == latest.ID {
			at = i
		}
	}
	kept := keptReads(view[at+1:], info.WorkspacePath)
	plan, _ := m.svc.PlanFile(info.SessionID)
	var blocks []string
	var total int64
	n := 0
	for _, path := range c.RestoreFiles {
		if n == restoreFiles {
			break
		}
		if kept[path] || path == plan || instructionFiles[filepath.Base(path)] || strings.Contains(path, string(filepath.Separator)+"memory"+string(filepath.Separator)) {
			continue
		}
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		n++
		var text string
		data, err := os.ReadFile(path)
		if err == nil && utf8.Valid(data) && EstimateText(string(data)) <= restoreFileTokens {
			input, _ := json.Marshal(map[string]string{"file_path": path})
			text = "Called the Read tool with the following input: " + string(input) + "\n\n" +
				"Result of calling the Read tool:\n" + builtin.NumberLines(strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n"))
		} else {
			text = "Note: " + path + " was read before the last conversation was summarized, but the contents are too large to include. Use Read tool if you need to access it."
			data = nil
		}
		t := EstimateText(text)
		if total+t > restoreTotalTokens {
			continue
		}
		total += t
		if data != nil {
			builtin.RestoreFileRead(info.SessionID, path, data)
		}
		blocks = append(blocks, text)
	}
	return strings.Join(blocks, agent.SystemNoticeSeparator), latest.ID, nil
}

// mergeBySeq merges two item lists sorted by sequence.
func mergeBySeq(a, b []conversation.Item) []conversation.Item {
	out := make([]conversation.Item, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i].Seq <= b[j].Seq {
			out = append(out, a[i])
			i++
		} else {
			out = append(out, b[j])
			j++
		}
	}
	out = append(out, a[i:]...)
	return append(out, b[j:]...)
}

// keptReads are the files whose Read call items holds (absolute paths).
func keptReads(items []conversation.Item, workspace string) map[string]bool {
	out := map[string]bool{}
	for _, it := range items {
		if it.Type != conversation.ToolCall {
			continue
		}
		var c struct {
			Name      string `json:"name"`
			Arguments struct {
				FilePath string `json:"file_path"`
				Path     string `json:"path"`
			} `json:"arguments"`
		}
		if json.Unmarshal(it.Content, &c) != nil || c.Name != "Read" {
			continue
		}
		p := c.Arguments.FilePath
		if p == "" {
			p = c.Arguments.Path
		}
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) && workspace != "" {
			p = filepath.Join(workspace, p)
		}
		out[filepath.Clean(p)] = true
		if r, err := filepath.EvalSymlinks(p); err == nil {
			out[r] = true
		}
	}
	return out
}

// noteFiles are the files of a compaction's notes: those the session
// read or changed, the most recent first, without the instruction
// files, the memory files and the plan file (as the files restored
// before 2.1.358), restoreCandidates at most.
func (m *Module) noteFiles(sessionID string, used []string) []string {
	plan, _ := m.svc.PlanFile(sessionID)
	var out []string
	for _, path := range used {
		if len(out) == restoreCandidates {
			break
		}
		if path == plan || instructionFiles[filepath.Base(path)] || strings.Contains(path, string(filepath.Separator)+"memory"+string(filepath.Separator)) {
			continue
		}
		out = append(out, path)
	}
	return out
}
