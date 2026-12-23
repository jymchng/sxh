package homestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// Row is one line of a transcript file. Conversation rows (type user,
// assistant, system, attachment) have Claude Code's fields; every row
// made from a conversation item also carries the item's place in the
// daemon's database under "sxh", so the file loses nothing the database
// has. Rows without a uuid (custom-title, last-prompt, permission-mode)
// are session facts, as in Claude Code (facts.go).
type Row struct {
	ParentUUID  *string `json:"parentUuid"`
	IsSidechain bool    `json:"isSidechain"`
	Type        string  `json:"type"`
	Subtype     string  `json:"subtype,omitempty"`
	// Message is the model-facing message of a user or assistant row.
	Message *Message `json:"message,omitempty"`
	// Content is the text of a system row.
	Content string `json:"content,omitempty"`
	Level   string `json:"level,omitempty"`
	// Attachment is the content of an attachment row: {type, ...}.
	Attachment map[string]any `json:"attachment,omitempty"`
	// Rendered and RenderedRole are how an attachment went to the model
	// (Claude Code 2.1.346): the text of each part and the role of the
	// message that carried it.
	Rendered     []RenderedPart `json:"rendered,omitempty"`
	RenderedRole string         `json:"renderedRole,omitempty"`
	// ToolUseResult is the tool's own result of a tool_result row.
	ToolUseResult json.RawMessage `json:"toolUseResult,omitempty"`
	IsMeta        bool            `json:"isMeta,omitempty"`
	// The rows of a skill's turn, as Claude Code writes them: the
	// skill's instructions are a hidden companion row of the command row
	// (isMeta, turnCompanion, rowSource "local"), and the assistant rows
	// of the turn name the skill.
	TurnCompanion    bool   `json:"turnCompanion,omitempty"`
	AttributionSkill string `json:"attributionSkill,omitempty"`
	IsCompactSummary bool   `json:"isCompactSummary,omitempty"`
	// IsVisibleInTranscriptOnly marks the summary row of a compaction.
	IsVisibleInTranscriptOnly bool `json:"isVisibleInTranscriptOnly,omitempty"`
	// LogicalParentUUID and CompactMetadata are the fields of a
	// compact_boundary system row: the row starts a new chain
	// (parentUuid null) and names the row it follows.
	LogicalParentUUID *string          `json:"logicalParentUuid,omitempty"`
	CompactMetadata   *CompactMetadata `json:"compactMetadata,omitempty"`
	// RequestRef is the id of the api-request record of the model call
	// that produced an assistant row.
	RequestRef string `json:"requestRef,omitempty"`
	// DurationMs and MessageCount are the fields of a turn_duration
	// system row: how long the turn took and how many rows the
	// conversation had when it ended.
	DurationMs   *int64 `json:"durationMs,omitempty"`
	MessageCount int    `json:"messageCount,omitempty"`
	UUID         string `json:"uuid"`
	Timestamp    string `json:"timestamp"`
	// PermissionMode is the mode a turn started in, on the message that
	// started it (Claude Code 2.1.354: a prompt, a task notification, a
	// message of an agent; not a command, nor a subagent's rows).
	PermissionMode string     `json:"permissionMode,omitempty"`
	SessionID      string     `json:"sessionId"`
	AgentID        string     `json:"agentId,omitempty"`
	CWD            string     `json:"cwd"`
	Version        string     `json:"version"`
	GitBranch      string     `json:"gitBranch,omitempty"`
	UserType       string     `json:"userType"`
	Entrypoint     string     `json:"entrypoint"`
	Sxh            *RowOrigin `json:"sxh,omitempty"`
	// The permission fields of a tool_result row (Claude Code 2.1.339):
	// how the call was allowed, or that the user rejected it before it
	// ran. RowSource is "harness" on the row sxh adds after a rejection
	// that stops the turn.
	PermissionDecision  *PermissionDecision `json:"permissionDecision,omitempty"`
	ToolDenialKind      string              `json:"toolDenialKind,omitempty"`
	ToolDenialBeforeRun bool                `json:"toolDenialBeforeRun,omitempty"`
	RowSource           string              `json:"rowSource,omitempty"`
	// The fields of Claude Code's API error message (an assistant row
	// for a turn a provider failure ended): requestId, apiErrorStatus,
	// error, apiError, errorDetails, isApiErrorMessage.
	RequestID         string `json:"requestId,omitempty"`
	APIErrorStatus    int    `json:"apiErrorStatus,omitempty"`
	Error             string `json:"error,omitempty"`
	APIError          string `json:"apiError,omitempty"`
	ErrorDetails      string `json:"errorDetails,omitempty"`
	IsAPIErrorMessage bool   `json:"isApiErrorMessage,omitempty"`
	// The fields of a stop_hook_summary system row (Claude Code's
	// summary of the Stop hooks of a turn).
	*StopHookSummary
}

// PermissionDecision is Claude Code's permissionDecision of a tool_result
// row: {"decision":"accept","source":"config"} for a call the rules or
// the mode allowed, source "user_temporary" with grantScope "once" or
// "session" for an approval, "user_permanent" for an approval that saved
// a rule to the settings.
type PermissionDecision struct {
	Decision   string `json:"decision"`
	Source     string `json:"source"`
	GrantScope string `json:"grantScope,omitempty"`
	ReasonCode string `json:"reasonCode,omitempty"`
}

// Texts and values of Claude Code's rejection rows.
const (
	userRejectedResult = "User rejected tool use"
	denialUserRejected = "user-rejected"
	rowSourceHarness   = "harness"
	// contextSourceInterrupt is agent.ContextSourceInterrupt: the context
	// item the loop records when a rejection ends the turn.
	contextSourceInterrupt = "interrupt"
)

// callDecision is what the permission system recorded for a call.
type callDecision struct {
	approved, denied bool
	byUser           bool   // decided by a person (not a hook, not the daemon)
	scope            string // the scope the approval applied
	tool             string
}

// StopHookSummary is Claude Code's stop_hook_summary: the Stop (or
// SubagentStop) hooks that ran at the end of a turn, user hooks before
// project hooks, with their errors.
type StopHookSummary struct {
	HookCount             int            `json:"hookCount"`
	HookInfos             []StopHookInfo `json:"hookInfos"`
	HookErrors            []string       `json:"hookErrors"`
	HookAdditionalContext []string       `json:"hookAdditionalContext,omitempty"`
	PreventedContinuation bool           `json:"preventedContinuation"`
	StopReason            string         `json:"stopReason"`
	HasOutput             bool           `json:"hasOutput"`
	ToolUseID             string         `json:"toolUseID"`
	TotalDurationMs       int64          `json:"totalDurationMs,omitempty"`
}

// StopHookInfo is one hook of a StopHookSummary.
type StopHookInfo struct {
	Command    string `json:"command"`
	DurationMs *int64 `json:"durationMs,omitempty"`
}

// Message is the message of a user or assistant row. Content is a
// string (a plain user prompt) or a list of content blocks.
type Message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
	Model   string `json:"model,omitempty"`
}

// RowOrigin places a row in the daemon's database.
type RowOrigin struct {
	Seq      int64  `json:"seq"`
	TurnID   string `json:"turnId,omitempty"`
	ItemType string `json:"itemType"`
	// Extra holds the item's content keys the row has no field for.
	Extra map[string]json.RawMessage `json:"extra,omitempty"`
}

// rowContext is what every row of a session's file shares.
type rowContext struct {
	sessionID string
	agentID   string // set for a subagent's file
	side      bool
	cwd       string
	branch    string
	model     string
	// toolName names the tool of a call (by call ID), for the text of
	// a result without output.
	toolName func(callID string) string
	// skillOf names the skill or command a turn runs ("" for a plain
	// prompt).
	skillOf func(turnID string) string
	// decision is what the permission system recorded for a call (nil
	// when nobody was asked).
	decision func(callID string) *callDecision
	// requestRef is the api-request record of the session's last model
	// call ("" when none was written by this daemon).
	requestRef string
}

const timeLayout = "2006-01-02T15:04:05.000Z"

// rowFor maps a conversation item to its transcript row.
func rowFor(it *conversation.Item, parent *string, rc rowContext) Row {
	row := Row{
		ParentUUID: parent, IsSidechain: rc.side, UUID: it.ID,
		Timestamp: it.CreatedAt.UTC().Format(timeLayout), SessionID: rc.sessionID, AgentID: rc.agentID,
		CWD: rc.cwd, Version: version.String(), GitBranch: rc.branch, UserType: "external", Entrypoint: "sxh-daemon",
		Sxh: &RowOrigin{Seq: it.Seq, TurnID: it.TurnID, ItemType: string(it.Type)},
	}
	var c map[string]json.RawMessage
	_ = json.Unmarshal(it.Content, &c)
	if c == nil {
		c = map[string]json.RawMessage{}
	}
	str := func(key string) string {
		var s string
		_ = json.Unmarshal(c[key], &s)
		delete(c, key)
		return s
	}
	switch it.Type {
	case conversation.UserMessage:
		row.Type = "user"
		var cmd agent.CommandRef
		if json.Unmarshal(c["slash_command"], &cmd) == nil && cmd.Name != "" {
			// A skill or command run by the user: Claude Code's command
			// tags (the line as typed stays in sxh.extra.text).
			row.Message = &Message{Role: "user", Content: agent.CommandText(cmd.Name, cmd.Args)}
			row.RowSource = "local"
			break
		}
		row.Message = &Message{Role: "user", Content: str("text")}
	case conversation.AssistantMessage:
		row.Type = "assistant"
		if rc.skillOf != nil {
			row.AttributionSkill = rc.skillOf(it.TurnID)
		}
		row.Message = &Message{Role: "assistant", Model: rc.model,
			Content: []map[string]any{{"type": "text", "text": str("text")}}}
	case conversation.Reasoning:
		row.Type = "assistant"
		row.Message = &Message{Role: "assistant", Model: rc.model,
			Content: []map[string]any{{"type": "thinking", "thinking": str("summary")}}}
	case conversation.ToolCall:
		row.Type = "assistant"
		name := str("name")
		input := toolnames.CurrentInput(name, c["arguments"])
		delete(c, "arguments")
		if len(input) == 0 || !json.Valid(input) {
			input = json.RawMessage("{}")
		}
		row.Message = &Message{Role: "assistant", Model: rc.model,
			Content: []map[string]any{{"type": "tool_use", "id": str("call_id"), "name": toolnames.Current(name), "input": input}}}
	case conversation.ToolResult:
		row.Type = "user"
		out := c["output"]
		delete(c, "output")
		var isErr bool
		_ = json.Unmarshal(c["is_error"], &isErr)
		delete(c, "is_error")
		var text string
		if json.Unmarshal(out, &text) != nil {
			text = string(out)
		}
		callID := str("call_id")
		text = resultModelText(text, isErr, c, callID, rc)
		block := map[string]any{"type": "tool_result", "tool_use_id": callID, "content": text}
		if isErr {
			block["is_error"] = true
		}
		row.Message = &Message{Role: "user", Content: []map[string]any{block}}
		var d *callDecision
		if rc.decision != nil {
			d = rc.decision(callID)
		}
		switch {
		case d != nil && d.denied && d.byUser:
			// Claude Code's rows of a rejected call.
			row.ToolUseResult, _ = json.Marshal(userRejectedResult)
			row.ToolDenialKind, row.ToolDenialBeforeRun = denialUserRejected, true
		case isErr:
			// Claude Code's toolUseResult of an error: "Error: <text>".
			row.ToolUseResult, _ = json.Marshal("Error: " + text)
		case len(out) > 0 && json.Valid(out):
			row.ToolUseResult = out
		}
		row.PermissionDecision = permissionDecisionOf(d, text, isErr)
	case conversation.Context:
		// The interruption after a rejected call is Claude Code's harness
		// row: a user row "[Request interrupted by user for tool use]"
		// with rowSource "harness". Other context is an attachment.
		var src string
		_ = json.Unmarshal(c["source"], &src)
		if src == agent.ContextSourceCommand || src == agent.ContextSourceCommandStacked {
			// The prompt of a skill or command: the hidden companion of
			// the command row (Claude Code: isMeta, turnCompanion,
			// rowSource "local").
			row.Type, row.IsMeta, row.TurnCompanion, row.RowSource = "user", true, true, "local"
			row.Message = &Message{Role: "user", Content: []map[string]any{{"type": "text", "text": str("text")}}}
			break
		}
		if src == agent.ContextSourceApprovalNote {
			// The note given with a "Yes": the user's words after the
			// call's result (Claude Code keeps it as a text block of the
			// tool_result row).
			row.Type = "user"
			row.Message = &Message{Role: "user", Content: []map[string]any{{"type": "text", "text": str("text")}}}
			break
		}
		if src == agent.ContextSourceResume {
			// The prompt of a turn resumed after a crash: Claude Code's
			// meta user row (rowSource "harness", isMeta) with
			// CLAUDE_CODE_RESUME_PROMPT.
			row.Type, row.IsMeta, row.RowSource = "user", true, rowSourceHarness
			row.Message = &Message{Role: "user", Content: []map[string]any{{"type": "text", "text": str("text")}}}
			delete(c, "source")
			break
		}
		if src != contextSourceInterrupt {
			row.Type = "attachment"
			att := map[string]any{"type": string(it.Type)}
			for k, v := range c {
				if k != "type" {
					att[k] = v
				}
			}
			row.Attachment = att
			c = nil
			break
		}
		row.Type, row.RowSource = "user", rowSourceHarness
		row.Message = &Message{Role: "user", Content: []map[string]any{{"type": "text", "text": strings.TrimSpace(str("text"))}}}
		delete(c, "source")
	case conversation.APISystem:
		var kind string
		_ = json.Unmarshal(c["kind"], &kind)
		if kind == noticeKindSkills {
			// The skill listing, as Claude Code writes it (2.1.346).
			// The item's own fields stay under "sxh".
			skillListingRow(&row, str("text"), str("state"))
			break
		}
		row.Type = "attachment"
		att := map[string]any{"type": string(it.Type)}
		for k, v := range c {
			if k != "type" {
				att[k] = v
			}
		}
		row.Attachment = att
		c = nil
	case conversation.System:
		if hookSystemRow(&row, it, c) {
			c = nil
			break
		}
		row.Type, row.Subtype, row.Level = "system", "informational", "info"
		row.Content = str("text")
		switch kind, _ := c["kind"]; strings.Trim(string(kind), `"`) {
		case agent.SystemKindRefusalRetry:
			row.Level = "notice"
		case agent.SystemKindPromptWithdrawn, application.SystemKindPromptHook:
			row.Level = "warning"
		}
	case conversation.UserShell:
		// A "!" command, as Claude Code writes it into the conversation.
		row.Type = "user"
		row.Message = &Message{Role: "user", Content: "<bash-input>" + str("command") + "</bash-input>\n" +
			"<bash-stdout>" + str("output") + "</bash-stdout>"}
	case conversation.Compaction:
		row.Type, row.IsCompactSummary, row.IsVisibleInTranscriptOnly = "user", true, true
		row.Message = &Message{Role: "user", Content: str("summary")}
	default:
		// Items Claude Code has no row type for (question, plan,
		// todo_list, steer, ...) are attachments named after the item.
		row.Type = "attachment"
		att := map[string]any{"type": string(it.Type)}
		for k, v := range c {
			if k != "type" {
				att[k] = v
			}
		}
		row.Attachment = att
		c = nil
	}
	if len(c) > 0 {
		row.Sxh.Extra = c
	}
	if row.Type == "assistant" {
		row.RequestRef = rc.requestRef
	}
	return row
}

// permissionDecisionOf is the permissionDecision of a tool_result row
// (nil for a call that did not run because it was refused).
func permissionDecisionOf(d *callDecision, text string, isErr bool) *PermissionDecision {
	switch {
	case d != nil && d.denied:
		return nil
	case d != nil && d.approved && !d.byUser:
		return &PermissionDecision{Decision: "accept", Source: "hook"}
	case d != nil && d.approved:
		switch d.scope {
		case "session":
			return &PermissionDecision{Decision: "accept", Source: "user_temporary", GrantScope: "session", ReasonCode: "unknown"}
		case "local", "workspace":
			code := "unknown"
			if d.tool == "Bash" {
				code = "bashMiss:no-rule-match"
			}
			return &PermissionDecision{Decision: "accept", Source: "user_permanent", ReasonCode: code}
		}
		return &PermissionDecision{Decision: "accept", Source: "user_temporary", GrantScope: "once", ReasonCode: "unknown"}
	}
	if isErr {
		for _, refused := range []string{"denied by permission policy", "Permission ", "The user doesn't want to proceed",
			tools.AutoUnavailablePrefix, "permission check failed"} {
			if strings.HasPrefix(text, refused) {
				return nil
			}
		}
	}
	return &PermissionDecision{Decision: "accept", Source: "config"}
}

// decisions loads what the permission system recorded for the calls of
// a session, by call ID.
func (m *Module) decisions(ctx context.Context, sessionID string) map[string]*callDecision {
	out := map[string]*callDecision{}
	list, err := m.app.ApprovalsList(ctx, sessionID, "")
	if err != nil {
		return out
	}
	for _, p := range list {
		if p.CallID == "" || (p.State != permission.Approved && p.State != permission.Denied) {
			continue
		}
		d := &callDecision{approved: p.State == permission.Approved, denied: p.State == permission.Denied, tool: p.Tool,
			byUser: p.ResolvedBy != "" && p.ResolvedBy != "system" && !strings.HasPrefix(p.ResolvedBy, "hook:")}
		if d.approved {
			if det := m.app.ApprovalDetail(ctx, p.ID); det != nil {
				var applied struct {
					Scope string `json:"scope"`
				}
				_ = json.Unmarshal(det.Applied, &applied)
				d.scope = applied.Scope
			}
		}
		out[p.CallID] = d
	}
	return out
}

// resultModelText is the text the model reads for a tool result, as
// Claude Code 2.1.337 writes it into its transcript: a result without
// text reads "(<tool> completed with no output)", or for an error its
// "Exit code N" (a stored command result, rebuilt from its exit_code,
// timed_out and timeout_ms) or "Command failed with no output" (the
// agent loop's history and the provider adapters send the same).
func resultModelText(text string, isErr bool, c map[string]json.RawMessage, callID string, rc rowContext) string {
	if strings.TrimSpace(text) != "" || len(c["parts"]) > 0 && string(c["parts"]) != "null" {
		return text
	}
	if isErr {
		var stored struct {
			ExitCode  *int  `json:"exit_code"`
			TimedOut  bool  `json:"timed_out"`
			TimeoutMs int64 `json:"timeout_ms"`
		}
		_ = json.Unmarshal(c["exit_code"], &stored.ExitCode)
		_ = json.Unmarshal(c["timed_out"], &stored.TimedOut)
		_ = json.Unmarshal(c["timeout_ms"], &stored.TimeoutMs)
		if stored.ExitCode != nil {
			return tools.FailedCommandText(*stored.ExitCode, stored.TimedOut, stored.TimeoutMs, "")
		}
		return providers.EmptyErrorResultText
	}
	name := ""
	if rc.toolName != nil {
		name = rc.toolName(callID)
	}
	return providers.EmptyResultText(name)
}

// transcriptState is a session's row of home_transcripts.
type transcriptState struct {
	path    string
	project string
	seq     int64
	title   string
	mode    string
	known   bool
	// facts is what was written beside the conversation rows.
	facts transcriptFacts
}

// storedToolName is the tool name of a session's call written in an
// earlier pass ("" when not found).
func (m *Module) storedToolName(ctx context.Context, sessionID, callID string) string {
	var name sql.NullString
	err := m.db.QueryRowContext(ctx, `SELECT json_extract(content, '$.name') FROM conversation_items
		WHERE session_id=? AND type=? AND json_extract(content, '$.call_id')=? ORDER BY seq DESC LIMIT 1`,
		sessionID, string(conversation.ToolCall), callID).Scan(&name)
	if err != nil {
		return ""
	}
	return name.String
}

// rootOf walks from a subagent session up to the session a user owns
// (the first ancestor that is not a subagent).
func (m *Module) rootOf(ctx context.Context, sess *session.Session) *session.Session {
	cur := sess
	for i := 0; i < 16 && cur.Kind == session.KindSubagent && cur.ParentSessionID != ""; i++ {
		p, err := m.app.SessionGet(ctx, cur.ParentSessionID)
		if err != nil {
			break
		}
		cur = p
	}
	return cur
}

// place decides the transcript file of a session: its own file in the
// folder of its project, or, for a subagent, a file in the subagents/
// folder of the session it works for. The project is the workspace the
// session had when its file was first written, so the file stays where
// it is when the session moves into a worktree.
func (m *Module) place(ctx context.Context, sess *session.Session) (path, project string) {
	return m.placeIn(ctx, m.view, sess)
}

func (m *Module) placeIn(ctx context.Context, v *view, sess *session.Session) (path, project string) {
	if sess.Kind != session.KindSubagent {
		// CLAUDE_CODE_PROJECT_DIR_NAME in the session's environment
		// names the folder (owner decision OWN-039).
		dir := m.layout.ProjectNamed(sess.WorkspacePath, m.app.ProjectDirName(ctx, sess))
		return filepath.Join(dir, sess.ID+".jsonl") + v.suffix, sess.WorkspacePath
	}
	root := m.rootOf(ctx, sess)
	project = root.WorkspacePath
	dir := ""
	if st, err := m.loadStateIn(ctx, v, root.ID); err == nil && st.known && st.project != "" {
		project = st.project
		if strings.HasPrefix(st.path, m.layout.Projects()+string(filepath.Separator)) {
			dir = filepath.Dir(st.path) // beside the root's transcript
		}
	}
	if dir == "" {
		dir = m.layout.ProjectNamed(project, m.app.ProjectDirName(ctx, root))
	}
	return filepath.Join(dir, root.ID, sxhhome.SubagentsDir, "agent-"+sess.ID+".jsonl") + v.suffix, project
}

// endedTurn is a turn of the session that just ended.
type endedTurn struct {
	id string
	// completed: the turn ran to its end (not failed, cancelled or
	// interrupted).
	completed bool
}

// syncSession appends the conversation items a session's transcript
// does not have yet, and the session facts that changed. ended is the
// turn of the session that just ended, if one did: a completed turn
// gets Claude Code's turn_duration row, and when the session is idle
// after it the session's facts are written again, at the tail of the
// file.
func (m *Module) syncSession(ctx context.Context, sessionID string, ended *endedTurn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.syncLocked(ctx, sessionID, ended)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		m.log.Warn("homestore: transcript", "session", sessionID, "err", err)
	}
	m.noteHealth(ctx, sessionID, err, ended != nil)
}

func (m *Module) syncLocked(ctx context.Context, sessionID string, ended *endedTurn) error {
	var err error
	m.withViews(func(v *view) {
		if e := m.syncPass(ctx, v, sessionID, ended, true); v == m.view {
			err = e
		}
	})
	return err
}

// withViews runs f for every view: the daemon's alone, or, in the golden
// test, the daemon's and the reference while no write runs, so that both
// read the same rows.
func (m *Module) withViews(f func(v *view)) {
	if m.shadow == nil {
		f(m.view)
		return
	}
	m.hold(func() {
		at := m.now()
		m.frozen.Store(&at)
		defer m.frozen.Store(nil)
		f(m.view)
		f(m.shadow)
	})
}

// factEventTypes are the event types fact rows are written from
// (factEvents).
var factEventTypes = []string{event.TurnQueued, event.TurnStarted, event.TurnQueuedDelivered, event.TurnCancelled, event.InstructionsLoaded}

// syncPass is one pass of syncLocked; retry: the pass may be made again
// once, when the file went away while it ran.
func (m *Module) syncPass(ctx context.Context, v *view, sessionID string, ended *endedTurn, retry bool) error {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return nil // deleted meanwhile
	}
	// What was written for the session, read before the database is:
	// a row written after this has raised the marks again.
	marks := m.marksOf(v, sessionID)
	st, err := m.loadStateIn(ctx, v, sessionID)
	if err != nil {
		return err
	}
	if st.known && !strings.HasPrefix(st.path, m.layout.Projects()+string(filepath.Separator)) {
		// Recorded under another directory (the data directory moved):
		// the file belongs under this one.
		st = transcriptState{}
	}
	if !st.known {
		st.path, st.project = m.placeIn(ctx, v, sess)
	}
	fresh := false
	if _, err := os.Stat(st.path); err != nil {
		// Never written, or removed (by the user or the retention
		// sweep): it is written again from the start.
		st.seq, st.title, st.mode, st.facts = 0, "", "", transcriptFacts{}
		fresh = true
		// The request records went with the file: the next request is
		// recorded in full.
		delete(v.requests, sessionID)
		delete(v.eventMark, sessionID)
		delete(v.seen, sessionID)
	}
	seen := v.seenOf(sessionID)
	rc := rowContext{sessionID: sess.ID, cwd: sess.WorkspacePath, model: sess.Config[application.ConfigModel], branch: m.gitBranch(sess.WorkspacePath)}
	names := map[string]string{} // call ID -> tool name, of the calls written in this pass
	rc.toolName = func(callID string) string {
		if n, ok := names[callID]; ok {
			return n
		}
		if n, ok := seen.calls[callID]; ok && !v.ref {
			return n
		}
		return m.storedToolName(ctx, sessionID, callID)
	}
	skills := map[string]string{}
	rc.skillOf = func(turnID string) string {
		if turnID == "" {
			return ""
		}
		name, ok := skills[turnID]
		if !ok {
			if tr, err := m.app.TurnGet(ctx, sessionID, turnID); err == nil {
				name, _, _ = tr.Command()
			}
			skills[turnID] = name
		}
		return name
	}
	var decided map[string]*callDecision
	rc.decision = func(callID string) *callDecision {
		if decided == nil {
			decided = m.decisions(ctx, sessionID)
		}
		return decided[callID]
	}
	sub := sess.Kind == session.KindSubagent
	if sub {
		rc.side, rc.agentID = true, sess.ID
		rc.sessionID = m.rootOf(ctx, sess).ID
	}
	if rs := v.requests[sessionID]; rs != nil {
		rc.requestRef = rs.lastID
	}
	// The file versions first, so that the file-history rows name them.
	if v.ref || !seen.snapsRead || seen.snapEpoch != marks.Epoch || seen.snaps != marks.Snapshots {
		if m.linkFileHistory(ctx, sess) {
			seen.snapsRead, seen.snapEpoch, seen.snaps = true, marks.Epoch, marks.Snapshots
		}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	w := &factWriter{m: m, ctx: ctx, sess: sess, st: &st, rc: rc, enc: enc, sub: sub}
	mode := ""
	if pm, _, err := m.app.PermissionMode(ctx, sessionID); err == nil {
		mode = string(pm)
	}
	if fresh && !sub {
		// Claude Code opens a session's file with its mode rows.
		w.modeFacts(mode)
	}
	// The events not looked at yet. Most have no row, so how far the
	// events were read is kept in memory (eventMark) and the state names
	// the last event that had one: a session's events are not read
	// again on every pass. They are not read at all when no event with
	// a row was written since (the write marks).
	var events []factEvent
	var latest int64
	if !sub {
		from := max(st.facts.EventSeq, v.eventMark[sessionID])
		written, epoch := int64(0), uint64(0)
		if !v.ref && m.hasMarks {
			written, epoch = m.marks.EventOf(sessionID, factEventTypes...)
		}
		if v.ref || !seen.eventsRead || seen.eventEpoch != epoch || written > from {
			latest = m.latestEvent(ctx, sessionID)
			events = m.factEvents(ctx, sessionID, from, latest)
			seen.eventsRead, seen.eventEpoch = true, epoch
		}
	}
	wrote := false
	// The items not written yet: listed when one was written since the
	// last list, or the conversation changed otherwise (a rewind).
	if v.ref || !seen.itemsRead || seen.itemEpoch != marks.Epoch || seen.itemHist != marks.History || marks.Item > st.seq {
		var prev *string // the item before the one being written
		const page = 500
		for {
			items, err := m.app.ConversationList(ctx, sessionID, st.seq, page)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				break
			}
			if prev == nil {
				if !v.ref && seen.parentOK && seen.parentHist == marks.History && st.facts.LastItem != "" && !fresh {
					// No item changed since the last one was written:
					// it is still the newest item before these.
					last := st.facts.LastItem
					prev = &last
				} else {
					prev = m.parentOf(ctx, sessionID, items[0].Seq)
				}
			}
			for _, it := range items {
				for len(events) > 0 && !events[0].at.After(it.CreatedAt) {
					w.event(events[0])
					events = events[1:]
				}
				if it.Type == conversation.ToolCall {
					var call struct {
						CallID string `json:"call_id"`
						Name   string `json:"name"`
					}
					if json.Unmarshal(it.Content, &call) == nil && call.CallID != "" {
						names[call.CallID] = call.Name
					}
				}
				if err := w.item(it, prev); err != nil {
					return err
				}
				id := it.ID
				prev = &id
				st.seq = it.Seq
				wrote = true
			}
			if len(items) < page {
				break
			}
		}
		seen.itemsRead, seen.itemEpoch, seen.itemHist = true, marks.Epoch, marks.History
	}
	for _, ev := range events {
		w.event(ev)
	}
	if ended != nil && ended.completed {
		w.turnDuration(ended.id)
	}
	if ended != nil && !ended.completed {
		w.apiErrorRow(ended.id)
	}
	if !sub {
		// The facts again once the session is idle: a prompt that was
		// queued behind the turn follows it at once, as in Claude Code.
		idle := ended != nil && sess.CurrentTurnID == ""
		w.sessionFacts(mode, idle || (fresh && wrote))
	}
	if buf.Len() == 0 && st.known {
		m.readEvents(v, sessionID, latest)
		return nil
	}
	if buf.Len() > 0 {
		write := appendExisting
		if fresh {
			write = appendFile
		}
		if err := write(st.path, buf.Bytes()); err != nil {
			if !fresh && errors.Is(err, fs.ErrNotExist) && retry {
				// Removed since this pass looked: the file is written
				// again from the start.
				return m.syncPass(ctx, v, sessionID, ended, false)
			}
			return err
		}
	}
	if sub {
		m.writeSubagentMeta(ctx, sess, st.path)
	}
	if err := m.saveStateIn(ctx, v, sessionID, st); err != nil {
		return err
	}
	if wrote {
		// The last item written is the parent of the next one until an
		// item changes.
		seen.parentOK, seen.parentHist = true, marks.History
	}
	for id, name := range names {
		if seen.calls == nil || len(seen.calls) >= maxSeenCalls {
			seen.calls = map[string]string{}
		}
		seen.calls[id] = name
	}
	m.readEvents(v, sessionID, latest)
	return nil
}

// readEvents records that the session's events were read up to seq.
func (m *Module) readEvents(v *view, sessionID string, seq int64) {
	if seq > v.eventMark[sessionID] {
		v.eventMark[sessionID] = seq
	}
}

// parentOf is the uuid a row made from the item at seq hangs under: the
// newest item before it that is still part of the conversation. After a
// rewind that is the item rewound to, so the file branches there as
// Claude Code's does.
func (m *Module) parentOf(ctx context.Context, sessionID string, seq int64) *string {
	var id string
	err := m.db.QueryRowContext(ctx, `SELECT id FROM conversation_items
		WHERE session_id=? AND seq<? AND rewound_at IS NULL ORDER BY seq DESC LIMIT 1`, sessionID, seq).Scan(&id)
	if err != nil || id == "" {
		return nil
	}
	return &id
}

// customTitle is the name a user gave the session ("" for a name the
// client derived).
func customTitle(sess *session.Session) string {
	if sess.Metadata[session.MetaNameSource] == session.NameSourceUser {
		return sess.Name
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 { // not in the middle of a rune
		n--
	}
	return s[:n]
}

// appendFile appends data to a private file, creating it and its
// directory.
func appendFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return appendOpen(path, data, os.O_CREATE)
}

// appendExisting appends data to a file that must exist: a pass that
// found a session's file adds to it, and when the file was removed
// meanwhile (by the user or the retention sweep) the error is
// fs.ErrNotExist instead of a new file holding only the pass's rows.
func appendExisting(path string, data []byte) error {
	return appendOpen(path, data, 0)
}

func appendOpen(path string, data []byte, flag int) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|flag, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// writeCustomTitle keeps custom-title.json beside the transcript, as
// Claude Code does for a renamed session: {customTitle, by, at}.
func (m *Module) writeCustomTitle(project string, sess *session.Session, title string) {
	path := filepath.Join(m.layout.ProjectNamed(project, m.app.ProjectDirName(m.ctx, sess)), sess.ID, sxhhome.CustomTitleFile)
	if title == "" {
		_ = os.Remove(path)
		return
	}
	b, _ := json.Marshal(map[string]string{"customTitle": title, "by": "user", "at": m.now().UTC().Format(timeLayout)})
	if err := sxhhome.WriteFileAtomic(path, b, 0o600); err != nil {
		m.log.Warn("homestore: custom title", "session", sess.ID, "err", err)
	}
}

// writeSubagentMeta keeps agent-<id>.meta.json beside a subagent's
// transcript, with Claude Code's keys.
func (m *Module) writeSubagentMeta(ctx context.Context, sess *session.Session, transcript string) {
	var desc, typ, model, callID, status string
	var background bool
	err := m.db.QueryRowContext(ctx, `SELECT description, subagent_type, model, parent_call_id, background, status
		FROM subagent_runs WHERE child_session_id=?`, sess.ID).Scan(&desc, &typ, &model, &callID, &background, &status)
	if err != nil {
		typ = sess.Config["agent"]
		callID = sess.ParentCallID
	}
	depth := 0
	for cur := sess; cur.Kind == session.KindSubagent && cur.ParentSessionID != "" && depth < 16; {
		depth++
		p, err := m.app.SessionGet(ctx, cur.ParentSessionID)
		if err != nil {
			break
		}
		cur = p
	}
	meta := map[string]any{
		"agentType": typ, "description": desc, "toolUseId": callID, "spawnDepth": depth,
		"model": model, "finished": status != "" && status != "running", "status": status,
		"sessionId": sess.ID, "name": sess.Name,
	}
	if background {
		meta["requestShape"] = "background"
	} else {
		meta["requestShape"] = "foreground"
	}
	b, _ := json.Marshal(meta)
	path := strings.TrimSuffix(transcript, ".jsonl") + ".meta.json"
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return
	}
	if err := sxhhome.WriteFileAtomic(path, b, 0o600); err != nil {
		m.log.Warn("homestore: subagent meta", "session", sess.ID, "err", err)
	}
}

// gitBranch is the checked-out branch of the repository holding dir,
// read through the workspace fact cache (PERF-DMN-15): the walk up to
// the repository and its HEAD file are answered from memory until one of
// them changes.
func (m *Module) gitBranch(dir string) string { return gitBranchIn(facts.Cached, dir) }

// gitBranchIn reads the checked-out branch of the repository holding
// dir from its HEAD file ("" when there is none or HEAD is detached).
func gitBranchIn(fsys facts.FS, dir string) string {
	for i := 0; i < 64; i++ {
		git := filepath.Join(dir, ".git")
		if fi, err := fsys.Stat(git); err == nil {
			if !fi.IsDir() {
				// A worktree: ".git" is a file naming the real directory.
				b, err := fsys.ReadFile(git)
				if err != nil {
					return ""
				}
				git = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:"))
				if !filepath.IsAbs(git) {
					git = filepath.Join(dir, git)
				}
			}
			head, err := fsys.ReadFile(filepath.Join(git, "HEAD"))
			if err != nil {
				return ""
			}
			ref := strings.TrimSpace(string(head))
			if strings.HasPrefix(ref, "ref: refs/heads/") {
				return strings.TrimPrefix(ref, "ref: refs/heads/")
			}
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
}

// refreshSubagentMeta rewrites the .meta.json of a subagent whose run
// changed state.
func (m *Module) refreshSubagentMeta(ctx context.Context, childID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, err := m.app.SessionGet(ctx, childID)
	if err != nil || sess.Kind != session.KindSubagent {
		return
	}
	if err := m.syncLocked(ctx, childID, nil); err != nil {
		return
	}
	if st, err := m.loadState(ctx, childID); err == nil && st.known {
		m.writeSubagentMeta(ctx, sess, st.path)
	}
}

// hookSystemRow writes a hook row (a system item whose subtype is one
// of Claude Code's hook attachment types, or stop_hook_summary) the way
// Claude Code 2.1.337 writes it: an attachment {type, hookName,
// hookEvent, toolUseID, …}, or the stop_hook_summary system row.
func hookSystemRow(row *Row, it *conversation.Item, c map[string]json.RawMessage) bool {
	var h struct {
		Subtype       string `json:"subtype"`
		HookName      string `json:"hook_name"`
		HookEvent     string `json:"hook_event"`
		Command       string `json:"command"`
		ToolUseID     string `json:"tool_use_id"`
		Content       string `json:"content"`
		Message       string `json:"message"`
		BlockingError string `json:"blocking_error"`
		Stderr        string `json:"stderr"`
		Stdout        string `json:"stdout"`
		ExitCode      int    `json:"exit_code"`
		TimeoutMs     int64  `json:"timeout_ms"`
		DurationMs    *int64 `json:"duration_ms"`
		HookCount     int    `json:"hook_count"`
		HookInfos     []struct {
			Command    string `json:"command"`
			DurationMs *int64 `json:"duration_ms"`
		} `json:"hook_infos"`
		HookErrors  []string `json:"hook_errors"`
		HookContext []string `json:"hook_additional_context"`
		Prevented   bool     `json:"prevented_continuation"`
		StopReason  string   `json:"stop_reason"`
		HasOutput   bool     `json:"has_output"`
		TotalMs     int64    `json:"total_duration_ms"`
	}
	if json.Unmarshal(it.Content, &h) != nil {
		return false
	}
	if h.ToolUseID == "" {
		h.ToolUseID = "hook-" + it.ID
	}
	if h.Subtype == "stop_hook_summary" {
		row.Type, row.Subtype, row.Level = "system", h.Subtype, "suggestion"
		sum := &StopHookSummary{
			HookCount: h.HookCount, HookInfos: []StopHookInfo{}, HookErrors: append([]string{}, h.HookErrors...),
			HookAdditionalContext: h.HookContext, PreventedContinuation: h.Prevented, StopReason: h.StopReason,
			HasOutput: h.HasOutput, ToolUseID: h.ToolUseID, TotalDurationMs: h.TotalMs,
		}
		for _, i := range h.HookInfos {
			sum.HookInfos = append(sum.HookInfos, StopHookInfo{Command: i.Command, DurationMs: i.DurationMs})
		}
		row.StopHookSummary = sum
		return true
	}
	att := map[string]any{"type": h.Subtype, "hookName": h.HookName, "hookEvent": h.HookEvent, "toolUseID": h.ToolUseID}
	switch h.Subtype {
	case "hook_non_blocking_error":
		att["stderr"], att["stdout"], att["exitCode"], att["command"] = h.Stderr, h.Stdout, h.ExitCode, h.Command
		if h.DurationMs != nil {
			att["durationMs"] = *h.DurationMs
		}
	case "hook_success":
		att["content"], att["stdout"], att["stderr"], att["exitCode"], att["command"] = h.Content, h.Stdout, h.Stderr, h.ExitCode, h.Command
		if h.DurationMs != nil {
			att["durationMs"] = *h.DurationMs
		}
	case "hook_blocking_error":
		att["blockingError"] = map[string]any{"blockingError": h.BlockingError, "command": h.Command}
	case "hook_stopped_continuation":
		att["message"] = h.Message
	case "hook_system_message":
		att["content"] = h.Content
	case "hook_cancelled":
		att["command"], att["timedOut"], att["timeoutMs"] = h.Command, true, h.TimeoutMs
	case "async_hook_response":
	default:
		return false
	}
	row.Type, row.Attachment = "attachment", att
	return true
}

// RenderedPart is one part of an attachment as the model read it.
type RenderedPart struct {
	Content string `json:"content"`
}

// noticeKindSkills is the kind of the skill-listing notice (the
// extensions module's "skills" notice).
const noticeKindSkills = "skills"

// skillListingRow makes row the skill_listing attachment row of Claude
// Code 2.1.346 (live capture docs/cc-parity/captures/cc-2.1.346/
// skill-listing-row): attachment {type, content, skillCount, isInitial,
// names, digests}, with the text the model read under "rendered" and
// renderedRole "system". text is the announcement (the heading and the
// listing lines); state is the whole listing it leaves announced, so the
// first listing of a conversation has text == state (isInitial) and a
// later one only the lines that were added.
func skillListingRow(row *Row, text, state string) {
	content := text
	if _, after, ok := strings.Cut(text, ":\n\n"); ok && !strings.HasPrefix(text, "- ") {
		content = after
	}
	content = strings.TrimRight(content, "\n")
	names, digests := []string{}, []string{}
	var name, desc string
	flush := func() {
		if name != "" {
			names = append(names, name)
			digests = append(digests, SkillListingDigest(name, desc))
		}
	}
	for _, line := range strings.Split(content, "\n") {
		if rest, ok := strings.CutPrefix(line, "- "); ok {
			flush()
			name, desc, _ = strings.Cut(rest, ": ")
			continue
		}
		desc += "\n" + line // a description of several lines
	}
	flush()
	row.Type = "attachment"
	row.Attachment = map[string]any{
		"type": "skill_listing", "content": content, "skillCount": len(names),
		"isInitial": text == state, "names": names, "digests": digests,
	}
	row.Rendered = []RenderedPart{{Content: "<system-reminder>\n" + strings.TrimRight(text, "\n") + "\n</system-reminder>"}}
	row.RenderedRole = "system"
}

// SkillListingDigest is Claude Code's digest of one listed skill
// (2.1.337 `OFt`): the first 16 hex digits of the SHA-256 of the JSON
// array [name, description], where a 13th digit after twelve digits in a
// row becomes "g". The description is the one in the listing.
func SkillListingDigest(name, description string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // as JSON.stringify
	_ = enc.Encode([]string{name, description})
	src := strings.TrimSuffix(b.String(), "\n")
	src = strings.NewReplacer(`\u2028`, "\u2028", `\u2029`, "\u2029").Replace(src)
	sum := sha256.Sum256([]byte(src))
	return markDigits(hex.EncodeToString(sum[:])[:16])
}

// markDigits replaces the digit that follows twelve digits in a row by
// "g" (Claude Code's `.replace(/(\d{12})\d/, "$1g")`).
func markDigits(s string) string {
	d := []byte(s)
	run := 0
	for i, ch := range d {
		if ch < '0' || ch > '9' {
			run = 0
			continue
		}
		if run++; run == 13 {
			d[i] = 'g'
			break
		}
	}
	return string(d)
}
