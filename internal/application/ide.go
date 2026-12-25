package application

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/tools"
)

// The connected editor's context (knowledge 01:104; Claude Code 2.1.337
// code, 2.1.346 live, captures/cc-2.1.346/ide-selection):
//
//   - The editor is the session's MCP server "ide". Its selection_changed
//     notifications ({selection {start, end} {line, character}, text,
//     filePath}) and at_mentioned notifications ({filePath, lineStart?,
//     lineEnd?}) are passed to the session's clients as the ephemeral
//     events ide.selection_changed and ide.at_mentioned. A selection
//     without start or end is ignored; its line count is end.line -
//     start.line + 1, one less when the end is at character 0, and its
//     first line start.line + 1.
//   - The client shows it ([⧉ 2 lines selected], [⧉ In a.txt]) and sends
//     the selection it shows with the prompt (turn.submit ide_selection):
//     with text, Claude Code's selected_lines_in_ide; without, its
//     opened_file_in_ide. Both are system notes after the prompt; the
//     selection also gives the row `⧉ Selected N lines from <file> in
//     <editor>` under the prompt. A file a Read deny rule covers gives
//     neither.

// FeatureIDESelection advertises the behaviour.
const FeatureIDESelection = "ide_selection"

// IDEServerName is the session MCP server of the connected editor
// (internal/ide.ServerName).
const IDEServerName = "ide"

// NoticeIDEDiagnostics carries Claude Code's `diagnostics` attachment:
// the problems the connected editor reports that an Edit or Write of
// the turn added (internal/extensions/module/ide_editor.go). Its state
// is JSON {files: [{uri, diagnostics: [{message, severity, range, code,
// source}]}]}, what a client draws the row from. Claude Code skips it
// with the other per-turn attachments under
// CLAUDE_CODE_DISABLE_ATTACHMENTS and in simple mode.
const NoticeIDEDiagnostics = "ide_diagnostics"

func init() {
	attachmentClass[NoticeIDEDiagnostics] = attachPerTurn
	attachmentTypes[NoticeIDEDiagnostics] = "diagnostics"
}

// MetaIDESelection is the turn metadata holding the editor selection a
// prompt was sent with (JSON IDESelection; turn.submit ide_selection).
const MetaIDESelection = "ide_selection"

// IDESelection is an editor selection as the client sends it with a
// prompt.
type IDESelection struct {
	FilePath  string `json:"file_path"`
	Text      string `json:"text,omitempty"`
	LineStart int    `json:"line_start,omitempty"`
	LineCount int    `json:"line_count,omitempty"`
	// IDEName is the editor's name (its lock file's ideName).
	IDEName string `json:"ide_name,omitempty"`
}

// ideSelectionMax is how much of a selection the note carries (Claude
// Code's zrr: 2000 characters, then "\n... (truncated)").
const ideSelectionMax = 2000

// IDENotification passes a notification of a session's "ide" server to
// the session's clients (selection_changed, at_mentioned).
func (s *Services) IDENotification(sessionID, method string, params json.RawMessage) {
	sess, err := s.SessionGet(context.Background(), sessionID)
	if err != nil || sess.Kind == session.KindSubagent {
		return
	}
	switch method {
	case "selection_changed":
		var p struct {
			Selection *struct {
				Start *struct{ Line, Character int } `json:"start"`
				End   *struct{ Line, Character int } `json:"end"`
			} `json:"selection"`
			Text     string `json:"text"`
			FilePath string `json:"filePath"`
		}
		if json.Unmarshal(params, &p) != nil || p.Selection == nil || p.Selection.Start == nil || p.Selection.End == nil {
			return
		}
		n := p.Selection.End.Line - p.Selection.Start.Line + 1
		if p.Selection.End.Character == 0 {
			n--
		}
		s.events.Ephemeral(context.Background(), sessionID, event.IDESelectionChanged, map[string]any{
			"file_path": p.FilePath, "text": p.Text, "line_start": p.Selection.Start.Line + 1, "line_count": n,
		})
	case "at_mentioned":
		var p struct {
			FilePath  string `json:"filePath"`
			LineStart *int   `json:"lineStart"`
			LineEnd   *int   `json:"lineEnd"`
		}
		if json.Unmarshal(params, &p) != nil || p.FilePath == "" {
			return
		}
		payload := map[string]any{"file_path": p.FilePath}
		if p.LineStart != nil {
			payload["line_start"] = *p.LineStart + 1
		}
		if p.LineEnd != nil {
			payload["line_end"] = *p.LineEnd + 1
		}
		s.events.Ephemeral(context.Background(), sessionID, event.IDEAtMentioned, payload)
	}
}

// IDESelectedNote is Claude Code's selected_lines_in_ide text.
func IDESelectedNote(sel IDESelection) string {
	text := sel.Text
	if r := []rune(text); len(r) > ideSelectionMax {
		text = string(r[:ideSelectionMax]) + "\n... (truncated)"
	}
	return "The user selected the lines " + strconv.Itoa(sel.LineStart) + " to " + strconv.Itoa(sel.LineStart+sel.LineCount-1) +
		" from " + sel.FilePath + ":\n" + text + "\n\nThis may or may not be related to the current task."
}

// IDEOpenedNote is Claude Code's opened_file_in_ide text.
func IDEOpenedNote(path string) string {
	return "The user opened the file " + path + " in the IDE. This may or may not be related to the current task."
}

// ideAttachments adds the editor selection a prompt was sent with to
// what its mentions gave (nil: nothing).
func (s *Services) ideAttachments(ctx context.Context, sess *session.Session, tr *turn.Turn, out *mentionRead) *mentionRead {
	raw := tr.Metadata[MetaIDESelection]
	if sess == nil || raw == "" {
		return out
	}
	var sel IDESelection
	if json.Unmarshal([]byte(raw), &sel) != nil || sel.FilePath == "" {
		return out
	}
	if src := tr.Metadata[turn.MetaSource]; src != "" && src != SourceUser {
		return out
	}
	if s.attachmentsDisabled(ctx, sess.ID) {
		return out
	}
	path := sel.FilePath
	if !filepath.IsAbs(path) {
		path = filepath.Join(SessionCwd(sess), path)
	}
	reg, _, err := s.sessionExecutor(sess, tr.ID)
	if err != nil {
		return out
	}
	ex := tools.NewExecutor(reg, peekGate{s.perms}, s.toolTimeout, s.log, nil)
	if !ex.Allowed(ctx, readCall(sess.ID, tr.ID, filepath.Clean(path))) {
		return out // a Read deny rule covers the file
	}
	if out == nil {
		out = &mentionRead{}
	}
	switch {
	case sel.Text != "" && sel.LineStart > 0:
		if sel.LineCount < 1 {
			sel.LineCount = 1
		}
		out.notes = append(out.notes, IDESelectedNote(sel))
		name := sel.IDEName
		if name == "" {
			name = "IDE"
		}
		out.rows = append(out.rows, MentionRow{Type: "ide_selection", Path: displayPath(SessionCwd(sess), filepath.Clean(path)),
			Detail: plural(sel.LineCount, "line"), Name: name})
	case sel.Text == "":
		out.notes = append(out.notes, IDEOpenedNote(sel.FilePath))
	}
	if out.empty() {
		return nil
	}
	return out
}
