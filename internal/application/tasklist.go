package application

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tasks"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// The task list (Claude Code 2.1.337's TaskCreate, TaskGet, TaskList and
// TaskUpdate, in place of TodoWrite). The tasks are files under
// ~/.sxh/tasks/<list id>/ (internal/tasks), as Claude Code keeps them
// under ~/.claude/tasks/. A session's list is its main session's (a
// subagent shares its parent's, as Claude Code's in-process subagents
// share the session's), or CLAUDE_CODE_TASK_LIST_ID. Each change is
// reported to the sessions using the list as tasks.updated; tasks.list
// returns it. Protocol: docs/protocol/workspace.md.

const tasksModuleName = "tasks"

func init() {
	RegisterModule(tasksModuleName, func() Module { return &tasksModule{} })
}

// TaskHookRunner runs the TaskCreated or TaskCompleted hooks of a
// session for a task and returns the stderr of the hooks that blocked.
type TaskHookRunner func(ctx context.Context, sessionID, event string, t tasks.Task) []string

type tasksModule struct {
	s     *Services
	store *tasks.Store

	mu       sync.Mutex
	sessions map[string]map[string]bool // list id -> sessions using it
	// used is when each session last used a task tool (TaskGet,
	// TaskList, TaskUpdate on an existing task, TaskCreate): the task
	// reminder counts turns from there.
	used map[string]time.Time
}

func (m *tasksModule) Name() string { return tasksModuleName }

func (m *tasksModule) Init(s *Services) error {
	m.s = s
	m.sessions = map[string]map[string]bool{}
	m.used = map[string]time.Time{}
	m.store = tasks.New(sxhhome.For(s.cfg.DataDir).Join(sxhhome.TasksDir))
	m.store.Subscribe(m.publish)
	s.RegisterToolProvider(m.provider)
	return nil
}

func (m *tasksModule) Recover(context.Context) error { return nil }
func (m *tasksModule) Close(context.Context) error   { return nil }

func (s *Services) tasksMod() *tasksModule {
	if m, ok := s.Module(tasksModuleName).(*tasksModule); ok && m != nil {
		return m
	}
	return nil
}

// TaskHookModule is a module that runs the TaskCreated and TaskCompleted
// hooks (the extensions module).
type TaskHookModule interface {
	RunTaskHooks(ctx context.Context, sessionID, event string, t tasks.Task) []string
}

// taskHooks finds the module that runs the task hooks (nil: none).
func (s *Services) taskHooks() TaskHookRunner {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	for _, mod := range s.ext.modules {
		if h, ok := mod.(TaskHookModule); ok {
			return h.RunTaskHooks
		}
	}
	return nil
}

// TaskStore is the task list store (nil without the module).
func (s *Services) TaskStore() *tasks.Store {
	if m := s.tasksMod(); m != nil {
		return m.store
	}
	return nil
}

// sessionLookup is a session's environment (the daemon's, overlaid with
// its settings files' env), Claude Code and SXH_ names alike.
func (s *Services) sessionLookup(ctx context.Context, sess *session.Session) netx.Lookup {
	if e := s.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
		return e.Lookup()
	}
	return netx.Aliased(nil)
}

// envBool reads a boolean variable as Claude Code does: set reports
// whether it holds a value it understands.
func envBool(lookup netx.Lookup, name string) (value, set bool) {
	v, ok := lookup(name)
	if !ok {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
}

// olderTodoModels are the models Claude Code 2.1.337 offers its task
// list tools to by default (bundle uKi): Claude models before
// claude-opus-4-8.
var olderTodoModels = map[string]bool{
	"claude-3-opus": true, "claude-3-sonnet": true, "claude-3-haiku": true, "claude-3-5-sonnet": true,
	"claude-3-5-haiku": true, "claude-3-7-sonnet": true, "claude-opus-4-0": true, "claude-opus-4-1": true,
	"claude-opus-4-5": true, "claude-opus-4-6": true, "claude-opus-4-7": true, "claude-sonnet-4-0": true,
	"claude-sonnet-4-5": true, "claude-sonnet-4-6": true, "claude-haiku-4-5": true,
}

// Todo tool modes.
const (
	todoToolsOff   = ""
	todoToolsTasks = "tasks"
	todoToolsWrite = "TodoWrite"
)

// todoToolsMode is Claude Code's cwe()/SQ() decision for a session:
// the task list tools are offered when tools.opt_in names one of them
// (or TodoWrite), in a background session, to a model Claude Code
// offers them to by default (Claude models before claude-opus-4-8, an
// application inference profile) or with CLAUDE_CODE_ENABLE_TODO_TOOLS;
// CLAUDE_CODE_ENABLE_TASKS=false offers TodoWrite in their place.
func (m *tasksModule) todoToolsMode(ctx context.Context, sess *session.Session) string {
	s := m.s
	root := s.rootSession(ctx, sess)
	lookup := s.sessionLookup(ctx, sess)
	on := s.cfg.Tools.TodoToolOn()
	if !on && root.Metadata[metaBackground] != "" {
		on = true
	}
	if !on {
		_, model := s.ModelSelection(root)
		c := providers.CanonicalClaude(model)
		on = olderTodoModels[c] || strings.Contains(model, "application-inference-profile")
	}
	if !on {
		on, _ = envBool(lookup, "CLAUDE_CODE_ENABLE_TODO_TOOLS")
	}
	if !on {
		return todoToolsOff
	}
	if v, set := envBool(lookup, "CLAUDE_CODE_ENABLE_TASKS"); set && !v {
		return todoToolsWrite
	}
	return todoToolsTasks
}

// metaBackground is the session metadata key `sxh --bg` sets (cli
// MetaBackground).
const metaBackground = "background"

// taskListID is the list a session works on: CLAUDE_CODE_TASK_LIST_ID,
// else its main session's id (Claude Code's _T).
func (m *tasksModule) taskListID(ctx context.Context, sess *session.Session) string {
	if v, ok := m.s.sessionLookup(ctx, sess)("CLAUDE_CODE_TASK_LIST_ID"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return m.s.rootSession(ctx, sess).ID
}

// TaskListOf returns the task list id of a session and its tasks.
func (s *Services) TaskListOf(ctx context.Context, sessionID string) (string, []tasks.Task, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return "", nil, err
	}
	m := s.tasksMod()
	if m == nil {
		return "", []tasks.Task{}, nil
	}
	id := m.taskListID(ctx, sess)
	m.track(id, sess.ID)
	return id, m.store.List(id), nil
}

func (m *tasksModule) track(listID, sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.sessions[listID]
	if set == nil {
		set = map[string]bool{}
		m.sessions[listID] = set
	}
	set[sessionID] = true
}

// publish reports a list's change to the sessions using it.
func (m *tasksModule) publish(listID string) {
	m.mu.Lock()
	var ids []string
	for id := range m.sessions[listID] {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	payload := map[string]any{"task_list_id": listID, "tasks": TasksPayload(m.store.List(listID))}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, id := range ids {
		if err := m.s.events.Durable(ctx, id, event.TasksUpdated, payload); err != nil {
			m.s.log.Warn("tasks: tasks.updated", "session", id, "error", err.Error())
		}
	}
}

// TasksPayload is the protocol form of tasks (snake_case fields).
func TasksPayload(list []tasks.Task) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		p := map[string]any{"id": t.ID, "subject": t.Subject, "description": t.Description, "status": t.Status,
			"blocks": nonNil(t.Blocks), "blocked_by": nonNil(t.BlockedBy)}
		if t.ActiveForm != "" {
			p["active_form"] = t.ActiveForm
		}
		if t.Owner != "" {
			p["owner"] = t.Owner
		}
		if len(t.Metadata) > 0 {
			p["metadata"] = t.Metadata
		}
		out = append(out, p)
	}
	return out
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// provider offers the task list tools, or TodoWrite, as Claude Code's
// gates decide (todoToolsMode).
func (m *tasksModule) provider(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	s := m.s
	if info.SessionID == "" {
		return nil, nil // tools.list: Claude Code's default set has neither
	}
	ctx := context.Background()
	sess, err := s.SessionGet(ctx, info.SessionID)
	if err != nil {
		return nil, nil
	}
	if on, set := s.sessionSettings(ctx, info.SessionID, info.WorkspacePath).Bool("todoFeatureEnabled"); set && !on {
		// todoFeatureEnabled false: the task list feature is off.
		return nil, nil
	}
	switch m.todoToolsMode(ctx, sess) {
	case todoToolsTasks:
		m.track(m.taskListID(ctx, sess), sess.ID)
		return builtin.NewTaskTools(builtin.TaskEnv{
			Store: m.store,
			ListID: func(ctx context.Context) string {
				cur := sess
				if id := callSessionID(ctx); id != "" && id != sess.ID {
					if other, err := s.SessionGet(ctx, id); err == nil {
						cur = other
					}
				}
				list := m.taskListID(ctx, cur)
				m.track(list, cur.ID)
				return list
			},
			Hooks: func(ctx context.Context, ev string, t tasks.Task) []string {
				run := s.taskHooks()
				if run == nil {
					return nil
				}
				id := callSessionID(ctx)
				if id == "" {
					id = sess.ID
				}
				var out []string
				for _, msg := range run(ctx, id, ev, t) {
					out = append(out, ev+" hook feedback:\n"+msg)
				}
				return out
			},
			Used: func(ctx context.Context) {
				id := callSessionID(ctx)
				if id == "" {
					id = sess.ID
				}
				m.mu.Lock()
				m.used[id] = time.Now()
				m.mu.Unlock()
			},
		}), nil
	case todoToolsWrite:
		return m.s.todoWriteTools(info)
	}
	return nil, nil
}

// callSessionID is the session a tool call runs for ("" outside one).
func callSessionID(ctx context.Context) string {
	if cc, ok := tools.CallFrom(ctx); ok {
		return cc.SessionID
	}
	return ""
}
