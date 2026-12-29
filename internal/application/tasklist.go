package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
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
	// watched are the lists a client shows (it asked session.tasks):
	// like Claude Code's task list view, the daemon empties such a list
	// 5 s after all its tasks are completed (resets, by list id).
	watched map[string]bool
	resets  map[string]*time.Timer
	// reminders are the item kinds the task reminder counts over, per
	// session (reminderKinds).
	reminders map[string]*reminderLog
}

func (m *tasksModule) Name() string { return tasksModuleName }

func (m *tasksModule) Init(s *Services) error {
	m.s = s
	m.sessions = map[string]map[string]bool{}
	m.watched = map[string]bool{}
	m.resets = map[string]*time.Timer{}
	m.store = tasks.New(sxhhome.For(s.cfg.DataDir).Join(sxhhome.TasksDir))
	m.store.Subscribe(m.publish)
	s.RegisterToolProvider(m.provider)
	s.AddHooks(&agent.Hooks{
		Notices: []agent.Notice{{Kind: NoticeTaskReminder, Order: agent.NoticeOrderPlanMode + 5, Build: m.reminderNotice}},
	})
	return nil
}

func (m *tasksModule) Recover(context.Context) error { return nil }
func (m *tasksModule) Close(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, t := range m.resets {
		t.Stop()
		delete(m.resets, id)
	}
	return nil
}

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
	if !on && launchNamesTodoTool(root.Config) {
		// The launch's --tools list or one of its --allowedTools rules
		// names a task list tool: Claude Code 2.1.358 then offers them
		// (deferred) to a model it does not offer them to by default
		// (live, tests/parity/told/auto-tasklist), as it does for Glob
		// and Grep (search_optin.go).
		on = true
	}
	if !on {
		provider, model := s.ModelSelection(root)
		c := providers.CanonicalClaude(model)
		on = olderTodoModels[c] || strings.Contains(model, "application-inference-profile")
		if on && s.runsAsLatestOpus(ctx, provider, model) {
			// The model that runs is the latest Opus, which is not
			// offered them (Claude Code 2.1.358, live, parity run
			// oddcli2/model-remap: --model claude-opus-4-1).
			on = false
		}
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
// else its team's name (agent teams), else its main session's id
// (Claude Code's _T).
func (m *tasksModule) taskListID(ctx context.Context, sess *session.Session) string {
	if v, ok := m.s.sessionLookup(ctx, sess)("CLAUDE_CODE_TASK_LIST_ID"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	// Agent teams: the team's list (Claude Code's tasks/<team>/).
	if am := m.s.Agents(); am != nil {
		if id, ok := am.teamTaskList(ctx, sess); ok {
			return id
		}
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
	m.mu.Lock()
	m.watched[id] = true
	m.mu.Unlock()
	list := m.store.List(id)
	m.armReset(id, list)
	return id, list, nil
}

// taskResetDelay is Claude Code's delay before a finished list is
// emptied (the task list view's 5000 ms).
var taskResetDelay = 5 * time.Second

// armReset starts, or stops, the reset of a watched list: when every
// task (other than metadata._internal ones) is completed, the list is
// emptied after taskResetDelay if it still is; the high-water mark
// stays (Claude Code's SCd).
func (m *tasksModule) armReset(listID string, list []tasks.Task) {
	open, n := false, 0
	for _, t := range list {
		if internal, _ := t.Metadata["_internal"].(bool); internal {
			continue
		}
		n++
		if t.Status != tasks.Completed {
			open = true
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.watched[listID] {
		return
	}
	if open || n == 0 {
		if t := m.resets[listID]; t != nil {
			t.Stop()
			delete(m.resets, listID)
		}
		return
	}
	if m.resets[listID] != nil {
		return
	}
	m.resets[listID] = time.AfterFunc(taskResetDelay, func() {
		m.mu.Lock()
		delete(m.resets, listID)
		m.mu.Unlock()
		m.store.Reset(listID)
	})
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
	list := m.store.List(listID)
	m.armReset(listID, list)
	payload := map[string]any{"task_list_id": listID, "tasks": TasksPayload(list)}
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

// sessionMode is the todo tool mode of a session (todoFeatureEnabled,
// "the todo / task tracking panel", hides only the client's panel): an
// agent that runs in the background
// gets only Claude Code's async allowlist, which leaves the task tools
// out (bundle Tu, UFn); a foreground one works on its main session's
// list. A teammate of an agent team keeps them (bundle Tu: with teams
// on, a teammate is also given TaskCreate, TaskGet, TaskList and
// TaskUpdate), on its team's list.
func (m *tasksModule) sessionMode(ctx context.Context, sess *session.Session, wsPath string) string {
	s := m.s
	if sess.Kind == session.KindSubagent && sess.Config[ConfigTeammate] == "" {
		if run, err := (sqlite.AgentRepo{}).GetRunTx(ctx, s.db.SQL(), sess.ID); err != nil || run == nil || run.Background {
			return todoToolsOff
		}
	}
	return m.todoToolsMode(ctx, sess)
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
	switch m.sessionMode(ctx, sess, info.WorkspacePath) {
	case todoToolsTasks:
		m.track(m.taskListID(ctx, sess), sess.ID)
		am := s.Agents()
		return builtin.NewTaskTools(builtin.TaskEnv{
			Store: m.store,
			Teams: am != nil && am.TeamsOn(ctx, sess),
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
			Team: func(ctx context.Context) (string, bool, bool) {
				am := s.Agents()
				if am == nil {
					return "", false, false
				}
				return am.teamCaller(ctx, sess)
			},
			Assigned: func(ctx context.Context, owner string, t tasks.Task) {
				if am := s.Agents(); am != nil {
					am.teamTaskAssigned(ctx, sess, owner, t)
				}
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

// ---- the task reminder (Claude Code's task_reminder / todo_reminder) ----

// NoticeTaskReminder is Claude Code's task_reminder attachment (and
// todo_reminder in the TodoWrite mode).
const NoticeTaskReminder = "task_reminder"

// Claude Code's Pie: a reminder comes when the model has not called
// TaskCreate or TaskUpdate for 10 assistant messages and 10 have passed
// since the last reminder.
const (
	reminderTurnsSinceWrite       = 10
	reminderTurnsBetweenReminders = 10
)

// Texts of bundle 2.1.337 (case "task_reminder", "todo_reminder").
const (
	taskReminderText = "The task tools haven't been used recently. If you're working on tasks that would benefit from tracking progress, consider using TaskCreate to add new tasks and TaskUpdate to update task status (set to in_progress when starting, completed when done). Also consider cleaning up the task list if it has become stale. Only use these if relevant to the current work. This is just a gentle reminder - ignore if not applicable.\n"
	todoReminderText = "The TodoWrite tool hasn't been used recently. If you're working on tasks that would benefit from tracking progress, consider using the TodoWrite tool to track progress. Also consider cleaning up the todo list if has become stale and no longer matches what you are working on. Only use it if it's relevant to the current work. This is just a gentle reminder - ignore if not applicable.\n"
)

// reminderCounts counts, as Claude Code's t4t does over the messages
// since the last compaction, the model's responses since its last
// TaskCreate/TaskUpdate (TodoWrite) call and since the last reminder. A
// response is a run of assistant text, reasoning and tool call items.
// The last reminderWindow items count (rewound ones too), newest first.
//
// PERF-DMN-04: the items are not re-read with their contents at every
// model call. The session's item kinds (reminderKinds) are kept in
// memory and extended with the items appended since the last call, read
// as metadata (type, plus the tool name or notice kind extracted by
// SQLite); the count runs over them exactly as it ran over the rows.
// Items only ever get appended with growing sequences (writes are
// serialised), and no update changes what is kept here.
func (m *tasksModule) reminderCounts(ctx context.Context, sessionID string) (sinceUse, sinceReminder int) {
	kinds, ok := m.reminderKinds(ctx, sessionID)
	if !ok {
		return 0, 0
	}
	return countReminder(kinds, true)
}

// reminderWindow is how many of the newest items the reminder looks at.
const reminderWindow = 2000

// Item kinds the reminder distinguishes.
const (
	kindOther      byte = iota // anything else
	kindResponse               // assistant text, reasoning, tool call
	kindUse                    // a TaskCreate/TaskUpdate/TodoWrite call
	kindReminder               // an earlier task reminder
	kindCompaction             // a compaction
	// kindTodoWrite is a TodoWrite call: a use of the list where
	// TodoWrite is the session's tool. Where the task tools are, the
	// call is refused ("No such tool available: TodoWrite") and does
	// not count: Claude Code 2.1.358 sent its task reminder ten
	// responses after the session's start although TodoWrite had been
	// called in between (live, parity run oddtools).
	kindTodoWrite
)

type reminderLog struct {
	seq   int64  // the newest item read
	kinds []byte // the kinds of the newest items, at most reminderWindow
}

const (
	reminderInitial = `SELECT seq, type, CASE WHEN type IN (?, ?) AND json_valid(content) THEN json_extract(content, CASE type WHEN ? THEN '$.name' ELSE '$.kind' END) END
		FROM conversation_items WHERE session_id = ? ORDER BY seq DESC LIMIT 2000` // reminderWindow
	reminderAppended = `SELECT seq, type, CASE WHEN type IN (?, ?) AND json_valid(content) THEN json_extract(content, CASE type WHEN ? THEN '$.name' ELSE '$.kind' END) END
		FROM conversation_items WHERE session_id = ? AND seq > ? ORDER BY seq`
)

// reminderKinds returns the kinds of the session's newest items, oldest
// first (at most reminderWindow).
func (m *tasksModule) reminderKinds(ctx context.Context, sessionID string) ([]byte, bool) {
	m.mu.Lock()
	log := m.reminders[sessionID]
	var seq int64
	if log != nil {
		seq = log.seq
	}
	m.mu.Unlock()
	q, args := reminderAppended, []any{string(conversation.ToolCall), string(conversation.APISystem), string(conversation.ToolCall), sessionID, seq}
	if log == nil {
		q, args = reminderInitial, args[:4]
	}
	rows, err := m.s.db.SQL().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	var got []byte
	top := seq
	for rows.Next() {
		var (
			n     int64
			typ   string
			field sql.NullString
		)
		if rows.Scan(&n, &typ, &field) != nil {
			return nil, false
		}
		got = append(got, reminderKind(conversation.ItemType(typ), field.String))
		top = max(top, n)
	}
	if rows.Err() != nil {
		return nil, false
	}
	if log == nil {
		slices.Reverse(got) // read newest first
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reminders == nil || len(m.reminders) > 1024 {
		m.reminders = map[string]*reminderLog{}
	}
	if cur := m.reminders[sessionID]; cur != nil && cur != log {
		// Another call of the session got there first: use what it
		// stored (never mix two reads).
		return slices.Clone(cur.kinds), true
	}
	next := &reminderLog{seq: top}
	if log != nil {
		next.kinds = append(slices.Clone(log.kinds), got...)
	} else {
		next.kinds = got
	}
	if n := len(next.kinds); n > reminderWindow {
		next.kinds = next.kinds[n-reminderWindow:]
	}
	m.reminders[sessionID] = next
	return next.kinds, true
}

func reminderKind(typ conversation.ItemType, field string) byte {
	switch typ {
	case conversation.AssistantMessage, conversation.Reasoning:
		return kindResponse
	case conversation.ToolCall:
		switch field {
		case builtin.TaskCreateName, builtin.TaskUpdateName:
			return kindUse
		case "TodoWrite":
			return kindTodoWrite
		}
		return kindResponse
	case conversation.Compaction:
		return kindCompaction
	case conversation.APISystem:
		if field == NoticeTaskReminder {
			return kindReminder
		}
	}
	return kindOther
}

// countReminder is the count of reminderCounts over item kinds, oldest
// first: it walks them newest first and stops at a compaction.
//
// todoWrite says that a TodoWrite call is a use of the list
// (kindTodoWrite).
func countReminder(kinds []byte, todoWrite bool) (sinceUse, sinceReminder int) {
	usedSeen, reminderSeen := false, false
	inResponse, responseUsed := false, false
	end := func() {
		if !inResponse {
			return
		}
		usedSeen = usedSeen || responseUsed
		if !usedSeen {
			sinceUse++
		}
		if !reminderSeen {
			sinceReminder++
		}
		inResponse, responseUsed = false, false
	}
	for i := len(kinds) - 1; i >= 0; i-- {
		switch k := kinds[i]; k {
		case kindResponse, kindUse, kindTodoWrite:
			inResponse = true
			responseUsed = responseUsed || k == kindUse || k == kindTodoWrite && todoWrite
			continue
		}
		end()
		if (usedSeen || sinceUse >= reminderTurnsSinceWrite) && (reminderSeen || sinceReminder >= reminderTurnsBetweenReminders) {
			return sinceUse, sinceReminder
		}
		switch kinds[i] {
		case kindCompaction:
			return sinceUse, sinceReminder
		case kindReminder:
			reminderSeen = true
		}
	}
	end()
	return sinceUse, sinceReminder
}

// reminderNotice is the task reminder (f2i/c2i): off with
// CLAUDE_CODE_TODO_REMINDER_MODE=off, only when the session has the
// tools.
func (m *tasksModule) reminderNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	kinds, ok := m.reminderKinds(ctx, info.SessionID)
	if !ok {
		return "", announced, nil
	}
	// Without TodoWrite as a use first: counting it can only shorten
	// the time since the last use.
	sinceUse, sinceReminder := countReminder(kinds, false)
	if sinceUse < reminderTurnsSinceWrite || sinceReminder < reminderTurnsBetweenReminders {
		return "", announced, nil
	}
	sess, err := m.s.SessionGet(ctx, info.SessionID)
	if err != nil {
		return "", announced, nil
	}
	if m.sessionMode(ctx, sess, info.WorkspacePath) == todoToolsWrite {
		if sinceUse, _ = countReminder(kinds, true); sinceUse < reminderTurnsSinceWrite {
			return "", announced, nil
		}
	}
	if v, ok := m.s.sessionLookup(ctx, sess)("CLAUDE_CODE_TODO_REMINDER_MODE"); ok && v == "off" {
		return "", announced, nil
	}
	var text string
	switch m.sessionMode(ctx, sess, info.WorkspacePath) {
	case todoToolsTasks:
		text = taskReminderText
		list := m.store.List(m.taskListID(ctx, sess))
		var lines []string
		for _, t := range list {
			if internal, _ := t.Metadata["_internal"].(bool); internal {
				continue
			}
			lines = append(lines, "#"+t.ID+". ["+t.Status+"] "+t.Subject)
		}
		if len(lines) > 0 {
			text += "\n\nHere are the existing tasks:\n\n" + strings.Join(lines, "\n")
		}
	case todoToolsWrite:
		text = todoReminderText
		if snap, err := m.s.SessionTodos(ctx, sess.ID); err == nil && len(snap.Todos) > 0 {
			var lines []string
			for i, t := range snap.Todos {
				lines = append(lines, strconv.Itoa(i+1)+". ["+t.Status+"] "+t.Content)
			}
			text += "\n\nHere are the existing contents of your todo list:\n\n[" + strings.Join(lines, "\n") + "]"
		}
	default:
		return "", announced, nil
	}
	return text, info.TurnID + "#" + strconv.Itoa(info.Iteration), nil
}

// launchNamesTodoTool reports a session configuration whose tools list
// (--tools) or command-line allow rules (--allowedTools) name TodoWrite
// or a task list tool.
func launchNamesTodoTool(cfg map[string]string) bool {
	names := []string{"TodoWrite", "TaskCreate", "TaskGet", "TaskList", "TaskUpdate"}
	if raw := strings.TrimSpace(cfg[ConfigTools]); raw != "" && raw != "default" && raw != ToolsNone {
		set := toolNameSet(raw)
		for _, n := range names {
			if set[n] {
				return true
			}
		}
	}
	var l cliRuleLists
	if raw := cfg[ConfigCLIPermissionRules]; raw == "" || json.Unmarshal([]byte(raw), &l) != nil {
		return false
	}
	for _, r := range l.Allow {
		name, _, _ := strings.Cut(strings.TrimSpace(r), "(")
		if slices.Contains(names, strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

// runsAsLatestOpus reports a model id that an anthropic provider runs
// as the latest Opus (claudemodel.LegacyRemap), unless
// CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP keeps it.
func (s *Services) runsAsLatestOpus(ctx context.Context, provider, model string) bool {
	if s.cfg == nil {
		return false
	}
	if pc, ok := s.cfg.Providers.Registry[provider]; !ok || pc.Type != "anthropic" {
		return false
	}
	if _, replaced := claudemodel.LegacyRemap(model); !replaced {
		return false
	}
	v, _ := netx.LookupFor(ctx)(providers.EnvKeepLegacyModel)
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return false
	}
	return true
}
