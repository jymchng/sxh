package extmodule

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/tools"
)

// The connected editor beyond its selection (requirement EXT-21; Claude
// Code 2.1.337's code, docs/cc-parity/knowledge/08-mcp.md and
// docs/protocol/ide.md). The editor is the session's MCP server "ide";
// the daemon holds the connection, so it does what Claude Code's
// process does with it:
//
//   - diagnostics (feature ide_diagnostics): the problems of a file are
//     read before Edit or Write changes it, and before the next model
//     call the new ones are told to the model (internal/ide.Tracker);
//   - a proposed edit as a diff in the editor (feature ide_diff): a
//     client that shows the permission prompt of an Edit or Write asks
//     for it with ide.diff.open; the answer given in the editor answers
//     the prompt, through the same decision as permission.approve (its
//     updated_input when the person changed the text);
//   - the model is offered only the editor's getDiagnostics and
//     executeCode tools; every other mcp__ide__ tool is the daemon's;
//   - the editor is told the daemon's process id when it connects
//     (ide_connected), and its diff tabs are closed when a prompt starts.

// Features of the editor integration.
const (
	FeatureIDEDiagnostics = "ide_diagnostics"
	FeatureIDEDiff        = "ide_diff"
)

// MethodIDEDiffOpen shows a pending Edit or Write in the editor.
const MethodIDEDiffOpen = "ide.diff.open"

// ideDecider is who a decision made in the editor is recorded as.
const ideDecider = "ide"

// Outcomes of ide.diff_closed.
const (
	ideDiffSaved    = "saved"
	ideDiffAccepted = "accepted"
	ideDiffRejected = "rejected"
	ideDiffAnswered = "answered"
	ideDiffFailed   = "failed"
)

// ideMaxDiffFile is the largest file shown as a diff in the editor.
const ideMaxDiffFile = 10 << 20

func init() {
	server.RegisterFeatures(FeatureIDEDiagnostics, FeatureIDEDiff)
}

// ideEditor is the module's editor state.
type ideEditor struct {
	mu       sync.Mutex
	trackers map[string]*ide.Tracker // session id
	diffs    map[string]*ideDiff     // approval id
	// tabs is held while every diff tab is closed, and taken by a new
	// diff before its tab opens: see closeTabs.
	tabs sync.Mutex
}

// closeTabs closes the editor's left-over diff tabs, unless the daemon
// shows a diff of any session: sessions (and subagents) share an editor,
// closeAllDiffTabs closes the tabs of all of them, and a closed tab
// accepts its edit. The prompt of one session must not approve the edit
// another one waits with. A diff is in e.diffs before it takes tabs, so
// it is seen here, or its tab opens after the close.
func (e *ideEditor) closeTabs(call ide.Caller) {
	e.tabs.Lock()
	defer e.tabs.Unlock()
	e.mu.Lock()
	n := len(e.diffs)
	e.mu.Unlock()
	if n > 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = call(ctx, ide.ToolCloseAllDiffTabs, map[string]any{})
}

type ideDiff struct {
	sessionID, approvalID string
	ideName, tab          string
	cancel                context.CancelFunc
	// settled: the editor's answer is being applied, or the prompt was
	// answered elsewhere.
	settled bool
}

var ideEditors sync.Map // *Module -> *ideEditor

func (m *Module) ideEd() *ideEditor {
	if v, ok := ideEditors.Load(m); ok {
		return v.(*ideEditor)
	}
	v, _ := ideEditors.LoadOrStore(m, &ideEditor{trackers: map[string]*ide.Tracker{}, diffs: map[string]*ideDiff{}})
	return v.(*ideEditor)
}

func (e *ideEditor) tracker(sessionID string) *ide.Tracker {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.trackers[sessionID]
	if t == nil {
		t = ide.NewTracker()
		e.trackers[sessionID] = t
	}
	return t
}

// registerIDE wires the editor integration into the application.
func (m *Module) registerIDE(s *application.Services) {
	s.AddHooks(&agent.Hooks{
		BeforeToolCall: []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){m.ideBeforeEdit},
		Notices: []agent.Notice{
			{Kind: application.NoticeIDEDiagnostics, Order: agent.NoticeOrderStyleReminder + 2, Build: m.ideDiagnosticsNotice},
		},
	})
	s.RegisterTurnStartHook(m.ideTurnStart)
	for _, typ := range []string{event.PermissionApproved, event.PermissionDenied, event.PermissionExpired} {
		s.OnEvent(typ, m.ideApprovalSettled)
	}
	for _, typ := range []string{event.SessionArchived, event.SessionTerminated, event.SessionCompleted, event.SessionFailed} {
		s.OnEvent(typ, func(_ context.Context, env events.Envelope) { m.ideDropSession(env.SessionID) })
	}
}

// ideServer is the session's connected editor: the pool key and state.
func (m *Module) ideServer(ctx context.Context, sessionID string) (string, mcp.State, bool) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return "", mcp.State{}, false
	}
	st, ok := m.pool.State(snap.key, ide.ServerName)
	if !ok || st.Status != mcp.StatusConnected {
		return "", mcp.State{}, false
	}
	return snap.key, st, true
}

// ideCaller calls the editor's tools (Claude Code's callIdeRpc). The
// context bounds the call.
func (m *Module) ideCaller(key string) ide.Caller {
	return func(ctx context.Context, tool string, args map[string]any) ([]ide.Content, error) {
		raw, err := json.Marshal(args)
		if err != nil {
			return nil, err
		}
		res, err := m.pool.CallToolWithin(ctx, key, ide.ServerName, tool, raw, m.pool.CallTimeout())
		if err != nil {
			return nil, err
		}
		out := make([]ide.Content, len(res.Content))
		for i, c := range res.Content {
			out[i] = ide.Content{Type: c.Type, Text: c.Text}
		}
		if res.IsError {
			msg := "the editor reported an error"
			if len(out) > 0 && out[0].Text != "" {
				msg = out[0].Text
			}
			return nil, errors.New(msg)
		}
		return out, nil
	}
}

// ---- diagnostics ----

func ideEditTool(name string) bool { return name == "Edit" || name == "Write" }

// ideFilePath is the absolute file of an Edit or Write input ("" when
// it names none), and the path as the input spells it.
func ideFilePath(input json.RawMessage, cwd string) (abs, given string) {
	var in struct {
		FilePath string `json:"file_path"`
		Path     string `json:"path"`
	}
	if json.Unmarshal(input, &in) != nil {
		return "", ""
	}
	given = in.FilePath
	if given == "" {
		given = in.Path
	}
	if given == "" {
		return "", ""
	}
	abs = given
	if !filepath.IsAbs(abs) {
		if cwd == "" {
			return "", given
		}
		abs = filepath.Join(cwd, abs)
	}
	return filepath.Clean(abs), given
}

// ideBeforeEdit records the editor's problems of a file before Edit or
// Write changes it (Claude Code's beforeFileEdited).
func (m *Module) ideBeforeEdit(ctx context.Context, call *agent.ToolCallInfo) (*tools.Result, error) {
	if !ideEditTool(call.Name) {
		return nil, nil
	}
	key, st, ok := m.ideServer(ctx, call.SessionID)
	if !ok || st.Server.Name == ide.JetBrainsServerName {
		return nil, nil
	}
	cwd := call.WorkspacePath
	if sess, err := m.app.SessionGet(ctx, call.SessionID); err == nil {
		cwd = application.SessionCwd(sess)
	}
	path, _ := ideFilePath(call.Input, cwd)
	if path == "" {
		return nil, nil
	}
	m.ideEd().tracker(call.SessionID).BeforeEdit(ctx, m.ideCaller(key), path)
	return nil, nil
}

// ideDiagnosticsState is the state of an ide_diagnostics notice: what a
// client draws its row from.
type ideDiagnosticsState struct {
	Files []ide.DiagFile `json:"files"`
}

// ideDiagnosticsNotice tells the model the problems the turn's edits
// added (Claude Code's `diagnostics` attachment).
func (m *Module) ideDiagnosticsNotice(ctx context.Context, info agent.TurnInfo, _ string) (string, string, error) {
	e := m.ideEd()
	e.mu.Lock()
	t := e.trackers[info.SessionID]
	e.mu.Unlock()
	if t == nil {
		return "", "", nil
	}
	key, _, ok := m.ideServer(ctx, info.SessionID)
	if !ok {
		return "", "", nil
	}
	files := t.New(ctx, m.ideCaller(key))
	text := ide.NewDiagnosticsNote(files)
	if text == "" {
		return "", "", nil
	}
	text, _ = messaging.Neutralize(text)
	state, _ := json.Marshal(ideDiagnosticsState{Files: files})
	return text, string(state), nil
}

// ideTurnStart forgets the baselines and closes the editor's diff tabs
// when a prompt starts (Claude Code's handleQueryStart and
// closeAllDiffTabs).
func (m *Module) ideTurnStart(ctx context.Context, t application.TurnStart) (application.TurnStartDecision, error) {
	e := m.ideEd()
	e.mu.Lock()
	tr := e.trackers[t.SessionID]
	e.mu.Unlock()
	if tr != nil {
		tr.Reset()
	}
	if key, _, ok := m.ideServer(ctx, t.SessionID); ok {
		go e.closeTabs(m.ideCaller(key))
	}
	return application.TurnStartDecision{}, nil
}

// ideConnected runs when the pool reports a state of a server named
// "ide": a new connection is told the daemon's process id (Claude
// Code's ide_connected) and starts with fresh diagnostics state.
func (m *Module) ideConnected(st mcp.State) {
	if st.Name != ide.ServerName || st.Status != mcp.StatusConnected {
		return
	}
	m.pool.Notify(st.Workspace, ide.ServerName, "ide_connected", map[string]any{"pid": os.Getpid()})
	e := m.ideEd()
	for _, sid := range m.sessionsOfKey(st.Workspace) {
		e.mu.Lock()
		t := e.trackers[sid]
		e.mu.Unlock()
		if t != nil {
			t.Reconnected()
		}
	}
}

func (m *Module) ideDropSession(sessionID string) {
	e := m.ideEd()
	e.mu.Lock()
	delete(e.trackers, sessionID)
	var cancels []context.CancelFunc
	for _, d := range e.diffs {
		if d.sessionID == sessionID {
			cancels = append(cancels, d.cancel)
		}
	}
	e.mu.Unlock()
	for _, c := range cancels {
		c()
	}
}

// ---- the diff in the editor ----

// IDEDiffResult is ide.diff.open's answer.
type IDEDiffResult struct {
	// Opened: the editor was asked to show the change; its answer will
	// answer the prompt.
	Opened  bool   `json:"opened"`
	IDEName string `json:"ide_name,omitempty"`
	TabName string `json:"tab_name,omitempty"`
	// Reason says why not: not_connected, not_pending, not_an_edit,
	// notebook, unreadable, too_large, no_change.
	Reason string `json:"reason,omitempty"`
}

// ideProposed is the whole file as a pending Edit or Write would leave
// it. ok=false: the change cannot be shown (reason).
func ideProposed(tool string, input json.RawMessage, old string, exists bool) (proposed string, reason string) {
	switch tool {
	case "Write":
		var in struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(input, &in) != nil {
			return "", "not_an_edit"
		}
		proposed = in.Content
	case "Edit":
		var in struct {
			OldString  string `json:"old_string"`
			NewString  string `json:"new_string"`
			ReplaceAll bool   `json:"replace_all"`
		}
		if json.Unmarshal(input, &in) != nil {
			return "", "not_an_edit"
		}
		switch {
		case in.OldString == "":
			if exists && old != "" {
				return "", "no_change"
			}
			proposed = in.NewString
		case !strings.Contains(old, in.OldString):
			// The tool may still find it (it forgives quote styles);
			// the terminal shows that diff.
			return "", "no_change"
		case in.ReplaceAll:
			proposed = strings.ReplaceAll(old, in.OldString, in.NewString)
		default:
			proposed = strings.Replace(old, in.OldString, in.NewString, 1)
		}
	default:
		return "", "not_an_edit"
	}
	if proposed == old && exists {
		return "", "no_change"
	}
	return proposed, ""
}

// ideUpdatedInput is the input of an edit accepted with the text the
// person left in the editor (Claude Code: one whole-file replacement).
func ideUpdatedInput(tool, given, old, text string) json.RawMessage {
	var v map[string]any
	if tool == "Write" {
		v = map[string]any{"file_path": given, "content": text}
	} else {
		v = map[string]any{"file_path": given, "old_string": old, "new_string": text, "replace_all": false}
	}
	b, _ := json.Marshal(v)
	return b
}

// IDEDiffOpen implements ide.diff.open: the pending Edit or Write of an
// approval is shown as a diff in the session's editor. The call answers
// at once; the editor's answer answers the prompt later. A prompt
// already shown there answers opened again.
func (m *Module) IDEDiffOpen(ctx context.Context, approvalID, ideName string, editorInWindows bool) (IDEDiffResult, error) {
	a, err := m.app.ApprovalGet(ctx, approvalID)
	if err != nil {
		return IDEDiffResult{}, err
	}
	no := func(reason string) (IDEDiffResult, error) { return IDEDiffResult{Reason: reason}, nil }
	if a.State != permission.Pending {
		return no("not_pending")
	}
	if !ideEditTool(a.Tool) {
		return no("not_an_edit")
	}
	e := m.ideEd()
	e.mu.Lock()
	if d := e.diffs[approvalID]; d != nil {
		e.mu.Unlock()
		return IDEDiffResult{Opened: true, IDEName: d.ideName, TabName: d.tab}, nil
	}
	e.mu.Unlock()
	key, _, ok := m.ideServer(ctx, a.SessionID)
	if !ok {
		return no("not_connected")
	}
	sess, err := m.app.SessionGet(ctx, a.SessionID)
	if err != nil {
		return IDEDiffResult{}, err
	}
	path, given := ideFilePath(a.Input, application.SessionCwd(sess))
	if path == "" {
		return no("not_an_edit")
	}
	if strings.EqualFold(filepath.Ext(path), ".ipynb") {
		return no("notebook")
	}
	old, exists := "", false
	if fi, err := os.Stat(path); err == nil {
		if fi.IsDir() || fi.Size() > ideMaxDiffFile {
			return no("too_large")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return no("unreadable")
		}
		old, exists = string(b), true
	} else if !os.IsNotExist(err) {
		return no("unreadable")
	}
	proposed, reason := ideProposed(a.Tool, a.Input, old, exists)
	if reason != "" {
		return no(reason)
	}
	if ideName == "" {
		ideName = "IDE"
	}
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	dctx, cancel := context.WithCancel(context.Background())
	d := &ideDiff{sessionID: a.SessionID, approvalID: approvalID, ideName: ideName, tab: ide.TabName(path, hex.EncodeToString(rnd[:])), cancel: cancel}
	e.mu.Lock()
	if cur := e.diffs[approvalID]; cur != nil {
		e.mu.Unlock()
		cancel()
		return IDEDiffResult{Opened: true, IDEName: cur.ideName, TabName: cur.tab}, nil
	}
	e.diffs[approvalID] = d
	e.mu.Unlock()
	m.app.Events().Ephemeral(ctx, a.SessionID, event.IDEDiffOpened, map[string]any{"approval_id": approvalID, "ide_name": ideName, "tab_name": d.tab})
	go m.ideRunDiff(dctx, d, m.ideCaller(key), a.Tool, ide.EditorPath(path, editorInWindows), given, old, proposed)
	return IDEDiffResult{Opened: true, IDEName: ideName, TabName: d.tab}, nil
}

// ideRunDiff waits for the editor's answer and applies it.
func (m *Module) ideRunDiff(ctx context.Context, d *ideDiff, call ide.Caller, tool, editorPath, given, old, proposed string) {
	e := m.ideEd()
	// A close of every tab that is under way ends first (closeTabs).
	e.tabs.Lock()
	e.tabs.Unlock() //nolint:staticcheck // waits, guards nothing
	content, err := call(ctx, ide.ToolOpenDiff, map[string]any{
		"old_file_path": editorPath, "new_file_path": editorPath, "new_file_contents": proposed, "tab_name": d.tab,
	})
	outcome := ideDiffFailed
	var kind ide.DiffOutcome
	var text string
	if err == nil {
		kind, text, err = ide.DiffAnswer(content)
	}
	e.mu.Lock()
	answeredElsewhere := d.settled
	d.settled = true
	e.mu.Unlock()
	switch {
	case answeredElsewhere:
		outcome = ideDiffAnswered
	case err != nil:
		// The editor hung up, failed or answered something else: the
		// prompt stays for the terminal.
		m.app.Logger().Warn("extensions: the editor did not show the diff", "session", d.sessionID, "err", err)
	default:
		bg := context.WithoutCancel(ctx)
		dec := application.ApprovalDecision{Approved: true}
		outcome = ideDiffAccepted
		switch {
		case kind == ide.DiffRejected, kind == ide.DiffSaved && text == old:
			// Refused, or saved as the file already was (Claude Code:
			// no change left is a refusal).
			dec, outcome = application.ApprovalDecision{}, ideDiffRejected
		case kind == ide.DiffSaved && text != proposed:
			dec.UpdatedInput, outcome = ideUpdatedInput(tool, given, old, text), ideDiffSaved
		case kind == ide.DiffSaved:
			outcome = ideDiffSaved
		}
		if _, _, derr := m.app.ApprovalDecideWith(bg, d.approvalID, ideDecider, dec); derr != nil {
			outcome = ideDiffAnswered // decided meanwhile
		}
	}
	// The tab goes in every case (Claude Code's close_tab).
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, _ = call(cctx, ide.ToolCloseTab, map[string]any{"tab_name": d.tab})
	cancel()
	d.cancel()
	e.mu.Lock()
	delete(e.diffs, d.approvalID)
	e.mu.Unlock()
	m.app.Events().Ephemeral(context.Background(), d.sessionID, event.IDEDiffClosed, map[string]any{"approval_id": d.approvalID, "outcome": outcome})
}

// ideApprovalSettled closes the editor's diff of a prompt that was
// answered (in the terminal, by a rule, by a timeout).
func (m *Module) ideApprovalSettled(_ context.Context, env events.Envelope) {
	var p struct {
		ID string `json:"approval_id"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.ID == "" {
		return
	}
	e := m.ideEd()
	e.mu.Lock()
	d := e.diffs[p.ID]
	if d != nil && !d.settled {
		d.settled = true
		e.mu.Unlock()
		d.cancel()
		return
	}
	e.mu.Unlock()
}
