package application

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Memory wiring of the workspace area: the memory tool, the prompt
// section and the memory.* operations. Protocol: docs/protocol/memory.md.

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// MemoryEnabled reports whether memory is available in this daemon.
func (s *Services) MemoryEnabled() bool {
	if s.cfg.Memory.Disabled {
		return false
	}
	_, err := s.wsModule()
	return err == nil
}

// storeFor returns the memory store of a workspace. The repository key
// (shared by linked worktrees) is resolved once per workspace path.
func (m *workspaceModule) storeFor(ctx context.Context, workspacePath string) *memory.Store {
	m.mu.Lock()
	key, ok := m.repoKeys[workspacePath]
	m.mu.Unlock()
	if !ok {
		key = workspace.RepoKey(ctx, workspacePath)
		if ctx.Err() == nil {
			m.mu.Lock()
			m.repoKeys[workspacePath] = key
			m.mu.Unlock()
		}
	}
	return m.mem.Store(key)
}

// storeForSession is storeFor plus the agent scope of a subagent whose
// definition asked for its own memory (session config agent_memory),
// with the project scope moved to the autoMemoryDirectory setting when
// one applies.
func (m *workspaceModule) storeForSession(ctx context.Context, sessionID, workspacePath string) *memory.Store {
	st := m.agentStore(ctx, sessionID, workspacePath)
	if dir := m.s.namedProjectMemoryDir(ctx, sessionID); dir != "" {
		// CLAUDE_CODE_PROJECT_DIR_NAME names the project's folder.
		st = st.WithProjectRoot(dir)
	}
	if sessionID != "" {
		if dir := m.s.autoMemoryDirectory(ctx, sessionID, workspacePath); dir != "" {
			st = st.WithProjectRoot(dir)
		}
	}
	return st
}

func (m *workspaceModule) agentStore(ctx context.Context, sessionID, workspacePath string) *memory.Store {
	st := m.storeFor(ctx, workspacePath)
	if sessionID == "" {
		return st
	}
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return st
	}
	sess, _ = m.s.withMainAgent(sess) // a main-thread agent's memory: key
	agentType, mode, ok := strings.Cut(sess.Config[ConfigAgentMemory], ":")
	if !ok {
		return st
	}
	m.mu.Lock()
	key := m.repoKeys[workspacePath]
	m.mu.Unlock()
	// The project and local scopes live in the project (Claude Code's
	// original working directory): the workspace of the session tree's
	// root, so a subagent isolated in a worktree keeps the project's.
	projectDir := workspacePath
	for root, i := sess, 0; i < 32 && root.ParentSessionID != ""; i++ {
		p, err := m.s.SessionGet(ctx, root.ParentSessionID)
		if err != nil {
			break
		}
		root, projectDir = p, p.WorkspacePath
	}
	return m.mem.AgentStore(key, projectDir, agentType, mode)
}

// autoMemoryEnabled reports whether the model reads and writes the
// memory directories in a session: setting autoMemoryEnabled, any
// scope, default true (Claude Code 2.1.337). When false the memory
// section of the system prompt is left out and Write and Edit get no
// automatic access to the memory directories; the memory.* client
// methods keep working.
func (s *Services) autoMemoryEnabled(ctx context.Context, sessionID, workspacePath string) bool {
	if sessionID == "" {
		return true
	}
	// CLAUDE_CODE_DISABLE_AUTO_MEMORY and bare mode come first (Claude
	// Code's aA and nFe).
	if sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID); err == nil {
		switch autoMemorySwitch(s.sessionLookup(ctx, sess)) {
		case "off":
			return false
		case "forced_on":
			return true
		}
	}
	on, set := s.sessionSettings(ctx, sessionID, workspacePath).Bool("autoMemoryEnabled")
	return on || !set
}

// autoMemoryDirectory returns the project memory directory the
// autoMemoryDirectory setting names ("" = the default directory). As in
// Claude Code 2.1.337 the first scope that sets the key wins, in the
// order managed, flag, profile, local, user; the project settings
// (checked in, so anyone with commit access could point it elsewhere)
// are ignored. A value that is not a usable absolute path (after "~/"
// expansion) leaves the default directory.
func (s *Services) autoMemoryDirectory(ctx context.Context, sessionID, workspacePath string) string {
	e := s.sessionSettings(ctx, sessionID, workspacePath).Entry("autoMemoryDirectory")
	if e == nil || !e.Set {
		return ""
	}
	for _, sc := range []settings.Scope{settings.ScopeManaged, settings.ScopeFlag, settings.ScopeProfile, settings.ScopeLocal, settings.ScopeUser} {
		v, ok := e.ByScope[sc].(string)
		if !ok {
			continue
		}
		home, _ := os.UserHomeDir()
		dir, ok := memory.ExpandDirectory(v, home)
		if !ok {
			return ""
		}
		return dir
	}
	return ""
}

func (s *Services) memoryStore(ctx context.Context, sessionID string) (*memory.Store, error) {
	m, err := s.wsModule()
	if err != nil {
		return nil, err
	}
	if s.cfg.Memory.Disabled {
		return nil, NewCodedError(codeUnavailable, "unavailable", "memory is disabled in the daemon configuration (memory.disabled)")
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return m.storeForSession(ctx, sess.ID, sess.WorkspacePath), nil
}

// memErr maps store errors onto protocol errors.
func memErr(err error) error {
	msg := strings.TrimPrefix(err.Error(), "memory: ")
	switch {
	case errors.Is(err, memory.ErrNotFound):
		return fmt.Errorf("%w: %s", ErrNotFound, msg)
	case errors.Is(err, memory.ErrExists), errors.Is(err, memory.ErrIsDirectory):
		return fmt.Errorf("%w: %s", ErrConflict, msg)
	case errors.Is(err, memory.ErrInvalidPath), errors.Is(err, memory.ErrTooLarge), errors.Is(err, memory.ErrUnknown):
		return invalidParams("%s", msg)
	}
	return err
}

// emitMemory publishes one memory.updated per changed file. The files
// are the durable state: a failed event write is logged, not returned.
func (s *Services) emitMemory(ctx context.Context, sessionID, by, turnID string, changes []memory.Change) {
	ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, c := range changes {
		payload := map[string]any{"scope": c.Scope, "path": c.Path, "op": c.Op, "by": by}
		if turnID != "" {
			payload["turn_id"] = turnID
		}
		if c.Op == memory.OpRenamed {
			payload["from_scope"], payload["from_path"] = c.FromScope, c.FromPath
		}
		if err := s.events.Durable(ectx, sessionID, event.MemoryUpdated, payload); err != nil {
			s.log.Warn("workspace: memory.updated", "session", sessionID, "error", err.Error())
		}
	}
}

// memorySection is the ContextBuilder for the memory guidance: Claude
// Code's "# Memory" section in a main conversation, then the agent's
// "# Persistent Agent Memory" for an agent with its own memory. A
// subagent gets only the latter (after its own prompt).
func (m *workspaceModule) memorySection(ctx context.Context, info agent.TurnInfo) (string, error) {
	if m.s.cfg.Memory.Disabled || info.WorkspacePath == "" || !m.s.autoMemoryEnabled(ctx, info.SessionID, info.WorkspacePath) {
		return "", nil
	}
	st := m.storeForSession(ctx, info.SessionID, info.WorkspacePath)
	// Claude Code's text says the directory exists: make it so.
	for _, scope := range []string{memory.ScopeProject, memory.ScopeAgent} {
		if dir := st.Root(scope); dir != "" {
			_ = os.MkdirAll(dir, 0o700)
		}
	}
	agentMem := st.AgentSection()
	if sess, err := m.s.SessionGet(ctx, info.SessionID); err == nil && sess.Config[ConfigAgentPrompt] == AgentPromptSubagent {
		return agentMem, nil
	}
	section := st.Section()
	if m.s.legacyModel(ctx, info) {
		// Claude Code 2.1.339's older prompt's "# auto memory".
		section = ccprompt.LegacyAutoMemory(st.Root(memory.ScopeProject))
		if rest, dir := ccprompt.LegacyAutoMemoryMoved(st.Root(memory.ScopeProject)); agentMem == "" && agent.MoveDynamic(ctx, dir) {
			return rest, nil
		}
	}
	if agentMem != "" {
		section += "\n\n" + agentMem
	}
	if agent.MoveDynamic(ctx, section) {
		return "", nil
	}
	return section, nil
}

// legacyModel reports whether the turn's model gets Claude Code's older
// prompt (providers.LegacyClaude).
func (s *Services) legacyModel(ctx context.Context, info agent.TurnInfo) bool {
	if info.Model == "" {
		return false
	}
	lookup := netx.Aliased(nil)
	if sess, err := s.SessionGet(ctx, info.SessionID); err == nil {
		if e := s.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
			lookup = e.Lookup()
		}
	}
	return providers.LegacyClaude(info.Model, lookup)
}

// memoryDirs returns the memory directories of a session, where the
// permission gate lets the model read and write without asking.
func (m *workspaceModule) memoryDirs(sessionID string) []string {
	if m.s.cfg.Memory.Disabled {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || !m.s.autoMemoryEnabled(ctx, sess.ID, sess.WorkspacePath) {
		return nil
	}
	st := m.storeForSession(ctx, sess.ID, sess.WorkspacePath)
	var out []string
	// The user memory is shown to the model (its index is in the
	// instructions block), so its files are read and kept up to date
	// without a prompt too.
	for _, scope := range []string{memory.ScopeProject, memory.ScopeAgent, memory.ScopeUser} {
		if dir := st.Root(scope); dir != "" {
			out = append(out, dir)
		}
	}
	return out
}

// MemoryListResult is the content of memory.list.
type MemoryListResult struct {
	Entries []memory.Entry
	Roots   map[string]string
	// IndexOver names, by scope, the load limit a MEMORY.md is over
	// (memory.IndexOver); empty while auto memory is off.
	IndexOver map[string]string
}

// MemoryList lists the memory files visible to a session.
func (s *Services) MemoryList(ctx context.Context, sessionID string) (MemoryListResult, error) {
	store, err := s.memoryStore(ctx, sessionID)
	if err != nil {
		return MemoryListResult{}, err
	}
	out := MemoryListResult{Entries: []memory.Entry{}, Roots: map[string]string{}}
	loaded := false // whether the indexes are read into the conversation
	if sess, err := s.SessionGet(ctx, sessionID); err == nil {
		loaded = s.autoMemoryEnabled(ctx, sess.ID, sess.WorkspacePath)
	}
	for _, scope := range memory.Scopes() {
		entries, err := store.List(scope)
		if err != nil {
			return MemoryListResult{}, memErr(err)
		}
		out.Entries = append(out.Entries, entries...)
		out.Roots[scope] = store.Root(scope)
		if content, _, err := store.Read(scope, memory.IndexFile); err == nil && loaded {
			if over := memory.IndexOver(content); over != "" {
				if out.IndexOver == nil {
					out.IndexOver = map[string]string{}
				}
				out.IndexOver[scope] = over
			}
		}
	}
	return out, nil
}

// MemoryGet reads one memory file.
func (s *Services) MemoryGet(ctx context.Context, sessionID, scope, path string) (string, memory.Entry, error) {
	store, err := s.memoryStore(ctx, sessionID)
	if err != nil {
		return "", memory.Entry{}, err
	}
	content, entry, err := store.Read(scope, path)
	if err != nil {
		return "", memory.Entry{}, memErr(err)
	}
	return content, entry, nil
}

// MemoryPut writes one memory file.
func (s *Services) MemoryPut(ctx context.Context, sessionID, scope, path, content string, createOnly bool, by string) (memory.Entry, bool, error) {
	store, err := s.memoryStore(ctx, sessionID)
	if err != nil {
		return memory.Entry{}, false, err
	}
	mode := memory.WriteAny
	if createOnly {
		mode = memory.WriteCreate
	}
	entry, created, err := store.Write(scope, path, content, mode)
	if err != nil {
		return memory.Entry{}, false, memErr(err)
	}
	op := memory.OpUpdated
	if created {
		op = memory.OpCreated
	}
	s.emitMemory(ctx, sessionID, byOr(by), "", []memory.Change{{Scope: entry.Scope, Path: entry.Path, Op: op}})
	return entry, created, nil
}

// MemoryDelete deletes a memory file or directory and returns the paths
// of the removed files.
func (s *Services) MemoryDelete(ctx context.Context, sessionID, scope, path, by string) ([]string, error) {
	store, err := s.memoryStore(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	removed, err := store.Delete(scope, path)
	if err != nil {
		return nil, memErr(err)
	}
	paths := []string{}
	var changes []memory.Change
	for _, e := range removed {
		if e.Dir {
			continue
		}
		paths = append(paths, e.Path)
		changes = append(changes, memory.Change{Scope: e.Scope, Path: e.Path, Op: memory.OpDeleted})
	}
	s.emitMemory(ctx, sessionID, byOr(by), "", changes)
	return paths, nil
}

// MemoryRemember appends a user note to the scope's index file.
func (s *Services) MemoryRemember(ctx context.Context, sessionID, scope, text, by string) (memory.Entry, string, error) {
	r, err := s.MemoryRememberTyped(ctx, sessionID, scope, "", text, by, false)
	return r.Entry, r.Line, err
}

// RememberResult is the outcome of MemoryRememberTyped.
type RememberResult struct {
	Entry memory.Entry
	Line  string
	// NearDuplicates are index lines similar to the note, found before it
	// was saved (MEM-14).
	NearDuplicates []string
	// Saved is false for a check (nothing written).
	Saved bool
}

// MemoryRememberTyped appends a user note, optionally typed (user,
// feedback, project, reference), to the scope's index file and reports
// near-duplicates already in it. check only reports them.
func (s *Services) MemoryRememberTyped(ctx context.Context, sessionID, scope, typ, text, by string, check bool) (RememberResult, error) {
	store, err := s.memoryStore(ctx, sessionID)
	if err != nil {
		return RememberResult{}, err
	}
	if scope == "" {
		scope = memory.ScopeProject
	}
	line, err := memory.RememberTypedLine(time.Now().UTC().Format("2006-01-02"), typ, text)
	if err != nil {
		return RememberResult{}, memErr(err)
	}
	var dups []string
	if content, _, err := store.Read(scope, memory.IndexFile); err == nil {
		dups = memory.NearDuplicates(content, text)
	}
	if check {
		return RememberResult{Line: strings.TrimSuffix(line, "\n"), NearDuplicates: dups}, nil
	}
	entry, created, err := store.Append(scope, memory.IndexFile, line)
	if err != nil {
		return RememberResult{}, memErr(err)
	}
	op := memory.OpUpdated
	if created {
		op = memory.OpCreated
	}
	s.emitMemory(ctx, sessionID, byOr(by), "", []memory.Change{{Scope: entry.Scope, Path: entry.Path, Op: op}})
	return RememberResult{Entry: entry, Line: strings.TrimSuffix(line, "\n"), NearDuplicates: dups, Saved: true}, nil
}

func byOr(by string) string {
	if by == "" {
		return "system"
	}
	return by
}
