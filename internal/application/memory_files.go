package application

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// The memory files under the file tools, as Claude Code 2.1.337 treats
// them (its memdir PostToolUse callback and Read's age reminder):
//
//   - a .md file of the memory directory written with Write or Edit gets
//     its frontmatter stamped (memory.Stamp: node_type, originSessionId,
//     modified);
//   - after a write to a MEMORY.md index near or over its read limit the
//     model is told to compact it (memory.IndexSizeNotice), as the
//     additional context of a PostToolUse hook;
//   - Read of a memory file more than a day old starts with the age
//     reminder (memory.AgeReminder). Claude Code never checks what a
//     memory claims (owner decision 2026-12-09: MEM-15's claim checker
//     is dropped).

// autoMemoryRoots are the symlink-free roots of a session's automatic
// memory: the project's and the user's directories (nil when automatic
// memory is off). The agent memory is listed apart (agentRoot).
func (m *workspaceModule) autoMemoryRoots(ctx context.Context, sessionID string) (auto []string, agentRoot string) {
	if m.s.cfg.Memory.Disabled || sessionID == "" {
		return nil, ""
	}
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || !m.s.autoMemoryEnabled(ctx, sess.ID, sess.WorkspacePath) {
		return nil, ""
	}
	st := m.storeForSession(ctx, sess.ID, sess.WorkspacePath)
	real := func(dir string) string {
		if dir == "" {
			return ""
		}
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			return r
		}
		return filepath.Clean(dir)
	}
	for _, scope := range []string{memory.ScopeProject, memory.ScopeUser} {
		if dir := real(st.Root(scope)); dir != "" {
			auto = append(auto, dir)
		}
	}
	return auto, real(st.Root(memory.ScopeAgent))
}

// under reports whether path is a file below one of the directories.
func under(path string, dirs ...string) bool {
	for _, d := range dirs {
		if d != "" && strings.HasPrefix(path, strings.TrimRight(d, string(filepath.Separator))+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// stampMemory stamps a memory file the model just wrote with Write or
// Edit, and records the stamped text as read by the session (so its
// next Edit applies).
func (m *workspaceModule) stampMemory(sessionID, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	stamped := memory.Stamp(string(data), sessionID, time.Now())
	if stamped == string(data) {
		return
	}
	if err := os.WriteFile(path, []byte(stamped), 0o600); err != nil {
		m.s.log.Warn("memory: stamp", "path", path, "error", err.Error())
		return
	}
	builtin.NoteFileWritten(sessionID, path, []byte(stamped))
}

// memoryFileHook is the AfterToolCall hook of the memory files.
func (m *workspaceModule) memoryFileHook(ctx context.Context, call *agent.ToolCallInfo, res *tools.Result) {
	if call == nil || res == nil || res.IsError || !touchTools[call.Name] {
		return
	}
	path := tools.ResourceOf(call.Definition, call.Input)
	if path == "" {
		return
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(call.WorkspacePath, path)
	}
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	auto, agentRoot := m.autoMemoryRoots(ctx, call.SessionID)
	if len(auto) == 0 && agentRoot == "" {
		return
	}
	switch call.Name {
	case "Read":
		// Text results only (an image or a PDF carries parts).
		if len(res.Parts) > 0 || res.Output == "" || !under(path, auto...) {
			return
		}
		if fi, err := os.Stat(path); err == nil {
			res.Output = memory.AgeReminder(fi.ModTime(), time.Now()) + res.Output
		}
	default:
		if strings.HasSuffix(path, ".md") && under(path, auto...) {
			m.stampMemory(call.SessionID, path)
		}
		// The index of the project's memory, or of an agent's.
		if filepath.Base(path) != memory.IndexFile {
			return
		}
		isIndex := path == filepath.Join(agentRoot, memory.IndexFile)
		if len(auto) > 0 && path == filepath.Join(auto[0], memory.IndexFile) {
			isIndex = true
		}
		if !isIndex {
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		if text, _ := memory.IndexSizeNotice(string(data)); text != "" {
			note := "<system-reminder>\nPostToolUse:" + call.Name + " hook additional context: " + text + "\n</system-reminder>"
			if res.Followup != "" {
				res.Followup += "\n"
			}
			res.Followup += note
		}
	}
}
