package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Auto-dream: background memory consolidation, as Claude Code 2.1.337
// runs it (gate tengu_onyx_plover; setting autoDreamEnabled). sxh keeps
// it off unless the setting autoDreamEnabled is true (owner decision
// 2026-12-08: there is no server-side default to follow).
//
// After a turn of a main session ends, when automatic memory is on: if
// at least 24 hours passed since the last consolidation (the mtime of
// <memory dir>/.consolidate-lock) and at least 5 other sessions of the
// project wrote their transcript since then, and no scan ran in the last
// 10 minutes, the daemon takes the lock (its pid in the file; a lock
// younger than an hour whose holder is alive is respected) and forks the
// session in the background with Claude Code's dream prompt. The fork
// may only read (Read, Grep, Glob, read-only shell commands), write and
// edit .md files of the memory directory and rm them; anything else is
// refused with Claude Code's texts. It reports to nobody: when it ends,
// the session shows "Improved N memories" when it changed memory files.
// A fork that fails rolls the lock back, so the next turn may try again.

// MetaAutoDream marks a dream fork session; its value is the memory
// directory.
const MetaAutoDream = "auto_dream"

const (
	dreamLockFile     = ".consolidate-lock"
	dreamLockStale    = time.Hour
	dreamScanThrottle = 10 * time.Minute
	dreamMinHours     = 24
	dreamMinSessions  = 5
)

// dreamState is the per-daemon auto-dream state.
type dreamState struct {
	mu       sync.Mutex
	lastScan time.Time
	// runs are the running dreams by child session: the lock's prior
	// mtime and the memory files before the run.
	runs   map[string]*dreamRun
	warned map[string]bool // sessions told a rule stops the dream
}

type dreamRun struct {
	parent, dir string
	prior       time.Time
	before      map[string]time.Time
}

type dreamSpawnKey struct{}

// dreamSpawn returns the dream being spawned (nil for any other spawn).
func dreamSpawn(ctx context.Context) *dreamRun {
	v, _ := ctx.Value(dreamSpawnKey{}).(*dreamRun)
	return v
}

// registerDream records a dream fork as soon as its session exists, so
// its first tool call already meets the dream's policy.
func (m *AgentsModule) registerDream(childID string, r *dreamRun) {
	m.dream.mu.Lock()
	defer m.dream.mu.Unlock()
	if m.dream.runs == nil {
		m.dream.runs = map[string]*dreamRun{}
	}
	m.dream.runs[childID] = r
}

// autoDreamOn reports whether a session may start a dream: the setting
// is true and automatic memory is on.
func (s *Services) autoDreamOn(ctx context.Context, sess *session.Session) bool {
	if s.cfg.Memory.Disabled || sess.Kind == session.KindSubagent || sess.Metadata[MetaAutoDream] != "" {
		return false
	}
	on, set := s.sessionSettings(ctx, sess.ID, sess.WorkspacePath).Bool("autoDreamEnabled")
	return on && set && s.autoMemoryEnabled(ctx, sess.ID, sess.WorkspacePath)
}

// lastConsolidated is the lock file's mtime (zero when absent).
func lastConsolidated(dir string) time.Time {
	fi, err := os.Stat(filepath.Join(dir, dreamLockFile))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

// acquireDreamLock takes the lock; ok is false when another live process
// holds it. prior is the last consolidation time.
func acquireDreamLock(dir string) (prior time.Time, ok bool) {
	path := filepath.Join(dir, dreamLockFile)
	if fi, err := os.Stat(path); err == nil {
		prior = fi.ModTime()
		raw, _ := os.ReadFile(path)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && time.Since(prior) < dreamLockStale && pid != os.Getpid() && pidAlive(pid) {
			return prior, false
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return prior, false
	}
	me := strconv.Itoa(os.Getpid())
	if err := os.WriteFile(path, []byte(me), 0o644); err != nil {
		return prior, false
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(raw)) != me {
		return prior, false
	}
	return prior, true
}

// rollbackDreamLock restores the last consolidation time, so the next
// trigger may run again.
func rollbackDreamLock(dir string, prior time.Time) {
	path := filepath.Join(dir, dreamLockFile)
	if prior.IsZero() {
		_ = os.Remove(path)
		return
	}
	if os.WriteFile(path, nil, 0o644) == nil {
		_ = os.Chtimes(path, prior, prior)
	}
}

// sessionsTouchedSince lists the transcripts of dir changed after t,
// other than the current one (Claude Code's listSessionsTouchedSince).
func sessionsTouchedSince(dir, current string, t time.Time) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".jsonl") || filepath.Join(dir, name) == current {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.ModTime().After(t) {
			out = append(out, strings.TrimSuffix(name, ".jsonl"))
		}
	}
	return out
}

// memoryFiles maps the .md files of a memory directory to their mtimes.
func memoryFiles(dir string) map[string]time.Time {
	out := map[string]time.Time{}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != dir && (d.Name() == ".git" || d.Name() == "agents") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			if fi, err := d.Info(); err == nil {
				out[p] = fi.ModTime()
			}
		}
		return nil
	})
	return out
}

// maybeAutoDream runs after a turn of a session ends.
func (m *AgentsModule) maybeAutoDream(ctx context.Context, env events.Envelope) {
	if env.Type != event.TurnCompleted {
		return
	}
	ctx = context.WithoutCancel(ctx)
	sess, err := m.s.SessionGet(ctx, env.SessionID)
	if err != nil || !m.s.autoDreamOn(ctx, sess) {
		return
	}
	ws, err := m.s.wsModule()
	if err != nil {
		return
	}
	dir := ws.storeForSession(ctx, sess.ID, sess.WorkspacePath).Root(memory.ScopeProject)
	ts, _ := m.s.Module("homestore").(interface {
		TranscriptPath(context.Context, string) string
	})
	if dir == "" || ts == nil {
		return
	}
	current := ts.TranscriptPath(ctx, sess.ID)
	if current == "" {
		return
	}
	last := lastConsolidated(dir)
	hours := time.Since(last).Hours()
	if hours < dreamMinHours {
		return
	}
	m.dream.mu.Lock()
	if time.Since(m.dream.lastScan) < dreamScanThrottle {
		m.dream.mu.Unlock()
		m.s.log.Debug("[autoDream] scan throttle", "since", time.Since(m.dream.lastScan).Round(time.Second))
		return
	}
	m.dream.lastScan = time.Now()
	m.dream.mu.Unlock()
	transcripts := filepath.Dir(current)
	touched := sessionsTouchedSince(transcripts, current, last)
	if len(touched) < dreamMinSessions {
		m.s.log.Debug(fmt.Sprintf("[autoDream] skip — %d sessions since last consolidation, need %d", len(touched), dreamMinSessions))
		return
	}
	// Claude Code's pre-check (kjs): a rule that would refuse the memory
	// writes, or ask for each, skips the dream; the user is told once
	// per session (wjs).
	if m.s.perms != nil {
		if r, err := m.s.perms.MemoryWriteRule(ctx, sess.ID, sess.WorkspacePath, filepath.Join(dir, "MEMORY.md")); err == nil && r != nil {
			m.s.log.Debug("[autoDream] skip — a rule would refuse memory writes", "rule", r.Text)
			m.dream.mu.Lock()
			if m.dream.warned == nil {
				m.dream.warned = map[string]bool{}
			}
			first := !m.dream.warned[sess.ID]
			m.dream.warned[sess.ID] = true
			m.dream.mu.Unlock()
			if first {
				m.appendSystem(ctx, sess.ID, map[string]any{"text": permissions.MemoryWriteRuleNotice(r, dir), "level": "warning"})
			}
			return
		}
	}
	prior, ok := acquireDreamLock(dir)
	if !ok {
		return
	}
	m.s.log.Info(fmt.Sprintf("[autoDream] firing — %.1fh since last, %d sessions to review", hours, len(touched)))
	before := memoryFiles(dir)
	prompt := ccprompt.DreamPrompt(dir, transcripts, ccprompt.DreamToolConstraints(touched), m.dreamOptions(ctx, sess.ID, dir))
	run := &dreamRun{parent: sess.ID, dir: dir, prior: prior, before: before}
	cctx := tools.WithCall(context.WithValue(ctx, dreamSpawnKey{}, run), tools.CallContext{
		SessionID: sess.ID, Emit: func(string, map[string]any) {},
	})
	res, err := m.runTask(cctx, builtin.TaskRequest{Description: "dreaming", Prompt: prompt, SubagentType: agents.Fork, Background: true})
	child, _ := res.Data["child_session_id"].(string)
	if err != nil || res.IsError || child == "" {
		m.s.log.Warn("[autoDream] fork failed", "err", err, "result", res.Output)
		if child != "" {
			m.dream.mu.Lock()
			delete(m.dream.runs, child)
			m.dream.mu.Unlock()
		}
		rollbackDreamLock(dir, prior)
	}
}

// dreamEnded settles a dream fork that ended: a failed one rolls the
// lock back; one that changed memory files shows "Improved N memories"
// in its parent session. ok is false for a session that is not a dream.
func (m *AgentsModule) dreamEnded(ctx context.Context, childID, status string) bool {
	m.dream.mu.Lock()
	r := m.dream.runs[childID]
	delete(m.dream.runs, childID)
	m.dream.mu.Unlock()
	if r == nil {
		if sess, err := m.s.SessionGet(ctx, childID); err == nil && sess.Metadata[MetaAutoDream] != "" {
			return true // a dream of an earlier daemon run
		}
		return false
	}
	if status != agents.StatusCompleted {
		m.s.log.Warn("[autoDream] fork failed", "status", status)
		if status != agents.StatusCancelled {
			rollbackDreamLock(r.dir, r.prior)
		}
		return true
	}
	after := memoryFiles(r.dir)
	var touched []string
	for p, t := range after {
		if b, ok := r.before[p]; !ok || !b.Equal(t) {
			touched = append(touched, p)
		}
	}
	for p := range r.before {
		if _, ok := after[p]; !ok {
			touched = append(touched, p)
		}
	}
	if len(touched) == 0 {
		return true
	}
	noun := "memories"
	if len(touched) == 1 {
		noun = "memory"
	}
	m.appendSystem(ctx, r.parent, map[string]any{
		"text": fmt.Sprintf("Improved %d %s", len(touched), noun), "subtype": "memory_saved",
		"verb": "Improved", "written_paths": touched,
	})
	return true
}

// dreamOptions chooses the optional parts of the dream prompt: the team
// memory section when the memory directory has a team/ folder (where
// Claude Code mounts a team memory store), the connector note when the
// session has MCP servers (their results are in the transcripts). sxh
// has no shared memory tools: that note is left out.
func (m *AgentsModule) dreamOptions(ctx context.Context, sessionID, dir string) ccprompt.DreamOptions {
	var o ccprompt.DreamOptions
	if fi, err := os.Stat(filepath.Join(dir, "team")); err == nil && fi.IsDir() {
		o.TeamMemory = true
	}
	m.s.ext.mu.RLock()
	f := m.s.ext.guideSetup
	m.s.ext.mu.RUnlock()
	if f != nil {
		if _, _, servers := f(ctx, sessionID); len(servers) > 0 {
			o.Connectors = true
		}
	}
	return o
}

// appendSystem adds a system item to a session's latest turn.
func (m *AgentsModule) appendSystem(ctx context.Context, sessionID string, content map[string]any) {
	raw, _ := json.Marshal(content)
	parent, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return
	}
	turnID := parent.CurrentTurnID
	if turnID == "" {
		if list, err := m.s.TurnList(ctx, parent.ID, 1); err == nil && len(list) > 0 {
			turnID = list[0].ID
		}
	}
	item, err := conversation.New(parent.ID, turnID, conversation.System, raw)
	if err != nil {
		return
	}
	if _, err := m.s.events.Commit(ctx, parent.ID, func(tx *sqlTx) error {
		return m.s.repos.Items.AppendTx(ctx, tx, item)
	}, NewEvent(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type)})); err != nil {
		m.s.log.Warn("[autoDream] system item", "err", err)
	}
}

// dreamMemoryDir is the permission service's memory-agent lookup: the
// memory directory of a running dream fork ("" for any other session).
func (m *AgentsModule) dreamMemoryDir(sessionID string) string {
	m.dream.mu.Lock()
	defer m.dream.mu.Unlock()
	if r := m.dream.runs[sessionID]; r != nil {
		return r.dir
	}
	return ""
}

// dreamGate is the memory agent's tool policy (Claude Code's Ejs): only
// Read, Grep, Glob, read-only shell commands, rm of memory .md files,
// and Write/Edit of .md files within the memory directory.
func (m *AgentsModule) dreamGate(ctx context.Context, call *agent.ToolCallInfo) (*tools.Result, error) {
	dir := m.dreamMemoryDir(call.SessionID)
	if dir == "" {
		return nil, nil
	}
	deny := func(msg string) (*tools.Result, error) {
		return &tools.Result{Output: msg, IsError: true}, nil
	}
	if strings.HasPrefix(call.Name, "mcp__") {
		return deny("MCP tools are not available to the memory agent")
	}
	var in struct {
		Command  string `json:"command"`
		FilePath string `json:"file_path"`
	}
	_ = json.Unmarshal(call.Input, &in)
	switch call.Name {
	case "Read", "Grep", "Glob":
		return nil, nil
	case "Bash":
		if permissions.ReadOnlyShellCommand(in.Command) || permissions.MemoryAgentRemoval(in.Command, dir) {
			return nil, nil
		}
		return deny("Only read-only shell commands and rm (no flags except -f) of .md files under " + dir +
			" (not protected subdirectories like .git or agents) are permitted in this context (ls, find, grep, cat, stat, wc, head, tail, and similar)")
	case "Write", "Edit":
		if permissions.MemoryMarkdown(in.FilePath, dir) {
			return nil, nil
		}
	}
	return deny("only Read, Grep, Glob, read-only Bash, and Edit/Write within " + dir + " are allowed")
}
