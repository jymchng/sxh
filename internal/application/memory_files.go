package application

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace/facts"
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
		if r, err := facts.Cached.EvalSymlinks(dir); err == nil { // PERF-DMN-15 (P1-WS)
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

// memoryFile reports whether path (symlink-free) is a file of the
// session's memory directories: the automatic memory's and the agent's
// (builtin.SetMemoryFiles).
func (s *Services) memoryFile(ctx context.Context, sessionID, path string) bool {
	m, err := s.wsModule()
	if err != nil {
		return false
	}
	auto, agentRoot := m.autoMemoryRoots(ctx, sessionID)
	return under(path, append(auto, agentRoot)...)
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
func (m *workspaceModule) stampMemory(sessionID, path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	stamped := memory.Stamp(string(data), sessionID, time.Now())
	if stamped == string(data) {
		return false
	}
	if err := os.WriteFile(path, []byte(stamped), 0o600); err != nil {
		m.s.log.Warn("memory: stamp", "path", path, "error", err.Error())
		return false
	}
	builtin.NoteFileWritten(sessionID, path, []byte(stamped))
	return true
}

// DataMemoryActivity marks (tools.Result.Data) a file tool call in a
// memory directory: "read", "write" or "search".
const DataMemoryActivity = "memory"

// memoryToolKinds are the file tools that count as memory activity.
var memoryToolKinds = map[string]string{"Read": "read", "Write": "write", "Edit": "write", "Grep": "search", "Glob": "search"}

// memoryFileHook is the AfterToolCall hook of the memory files.
func (m *workspaceModule) memoryFileHook(ctx context.Context, call *agent.ToolCallInfo, res *tools.Result) {
	if call == nil || res == nil || res.IsError {
		return
	}
	kind := memoryToolKinds[call.Name]
	if kind == "" {
		return
	}
	// The file the call touched, as the tool resolved it (Read, Write
	// and Edit say: a write replaces the file's folder entry, so asking
	// again would reach the file system at every write, PERF-GUARD-09);
	// else (Grep, Glob, another tool's result) the path given, its links
	// resolved.
	path := res.Real
	if path == "" {
		path = tools.ResourceOf(call.Definition, call.Input)
		if path == "" {
			return
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(call.WorkspacePath, path)
		}
		if r, err := facts.Cached.EvalSymlinks(path); err == nil { // PERF-DMN-15
			path = r
		}
	}
	auto, agentRoot := m.autoMemoryRoots(ctx, call.SessionID)
	if len(auto) == 0 && agentRoot == "" {
		return
	}
	// The transcript counts the call as memory activity ("recalled 1
	// memory, wrote 1 memory"), as Claude Code does for its file tools
	// in the memory directories.
	if all := append(append([]string(nil), auto...), agentRoot); under(path, all...) || (kind == "search" && under(path+string(filepath.Separator), all...)) {
		if res.Data == nil {
			res.Data = map[string]any{}
		}
		res.Data[DataMemoryActivity] = kind
	}
	switch call.Name {
	case "Grep", "Glob":
	case "Read":
		// Text results only (an image or a PDF carries parts).
		if len(res.Parts) > 0 || res.Output == "" || !under(path, auto...) {
			return
		}
		if fi, err := facts.Cached.Stat(path); err == nil { // PERF-DMN-15
			res.Output = memory.AgeReminder(fi.ModTime(), time.Now()) + res.Output
		}
	default:
		if strings.HasSuffix(path, ".md") && under(path, auto...) && m.stampMemory(call.SessionID, path) && call.Name == "Write" {
			// The stamp changed the file after the write: Claude Code
			// 2.1.351's result has no "file state is current" note then
			// (live, D347-20: a new memory file).
			res.Output = strings.TrimSuffix(res.Output, builtin.NoteStateCurrent)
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

// NoticeAutoMemory is the notice of a switched Auto-memory setting.
const NoticeAutoMemory = "auto_memory"

// autoMemoryStates holds, per session, what the model knows about the
// Auto-memory setting: base is whether the conversation's system prompt
// was built with the memory instructions, last the state it was last
// told ("on" or "off"), said whether a notice was sent.
var autoMemoryStates = struct {
	sync.Mutex
	m map[string]*autoMemoryState
}{m: map[string]*autoMemoryState{}}

type autoMemoryState struct {
	base bool
	last string
	said bool
}

// autoMemoryNotice is Claude Code 2.1.346's note of a switched
// Auto-memory setting (fact 02:44): a conversation that began with the
// memory instructions is told once when the setting goes off, and once
// when it comes back. A conversation that began without them is told
// nothing, and neither is a subagent. announced is the state the
// current history view last told ("" at the start and after a
// compaction, where the system prompt is as the setting is now).
func (m *workspaceModule) autoMemoryNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if m.s.cfg.Memory.Disabled || info.SessionID == "" || info.WorkspacePath == "" {
		return "", announced, nil
	}
	if sess, err := m.s.SessionGet(ctx, info.SessionID); err != nil || sess.Config[ConfigAgentPrompt] == AgentPromptSubagent {
		return "", announced, nil
	}
	cur := "off"
	if m.s.autoMemoryEnabled(ctx, info.SessionID, info.WorkspacePath) {
		cur = "on"
	}
	autoMemoryStates.Lock()
	defer autoMemoryStates.Unlock()
	st := autoMemoryStates.m[info.SessionID]
	switch {
	case st == nil && announced != "":
		// A daemon that restarted: the history says what was told.
		st = &autoMemoryState{base: true, last: announced, said: true}
	case st == nil, announced == "" && st.said:
		st = &autoMemoryState{base: cur == "on", last: cur}
	}
	autoMemoryStates.m[info.SessionID] = st
	if !st.base || cur == st.last {
		return "", announced, nil
	}
	st.last, st.said = cur, true
	if cur == "off" {
		return memory.AutoMemoryOffNotice, cur, nil
	}
	return memory.AutoMemoryOnNotice, cur, nil
}

// noteIndexLoaded records a MEMORY.md index loaded into the context as
// the session's view of the file: Write may then replace it while it is
// unchanged on disk, and refuses once another session added lines to it
// (Claude Code 2.1.347, D347-20). A cut index is a partial view.
func noteIndexLoaded(sessionID string, idx memory.IndexEntry) {
	real := idx.Path
	if r, err := facts.Cached.EvalSymlinks(real); err == nil { // PERF-DMN-15
		real = r
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return
	}
	builtin.NoteFileLoaded(sessionID, real, data, idx.Content == strings.TrimSpace(string(data)))
}
