package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/codemode/repl"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Claude Code 2.1.346's experimental Code Mode (docs/protocol/code-mode.md):
// the model's one tool is REPL, a JavaScript script whose globals call
// the session's other tools. Each inner call takes the model's own tool
// path (permissions, hooks, rows) under its own name.

// CodeModeModuleName is the module's name.
const CodeModeModuleName = "codemode"

// Session configuration keys of Code Mode (set by the daemon only).
const (
	// ConfigCodeMode is the session's Code Mode state: on, off, opt_in
	// or "" (not asked for).
	ConfigCodeMode = "code_mode"
	// ConfigCodeModeReason is why Code Mode is off.
	ConfigCodeModeReason = "code_mode_reason"
	// ConfigCodeModeRan is "1" once a REPL call ran in the session.
	ConfigCodeModeRan = "code_mode_ran"
	// ConfigCodeModeLeft is "1" once the session moved to the ordinary
	// tools for good (resumed with Code Mode off).
	ConfigCodeModeLeft = "code_mode_left"
)

// Keys of ~/.sxh.json.
const (
	globalCodeModeAccepted     = "codeModeCaveatsAcceptedV1"
	globalCodeModeAutoAccepted = "codeModeAutoModeCaveatAcceptedV1"
)

// codeModeDispatchWait is how long a background-lane REPL call waits for
// its script before it answers with a receipt.
var codeModeDispatchWait = 20 * time.Second

// dispatchWait is the dispatch wait, SXH_CODE_MODE_DISPATCH_MS when set
// (tests).
func dispatchWait() time.Duration {
	if v, err := strconv.Atoi(os.Getenv("SXH_CODE_MODE_DISPATCH_MS")); err == nil && v > 0 {
		return time.Duration(v) * time.Millisecond
	}
	return codeModeDispatchWait
}

func init() {
	RegisterModule(CodeModeModuleName, func() Module { return &codeModeModule{} })
}

type codeModeModule struct {
	s *Services

	mu     sync.Mutex
	realms map[string]*repl.Realm
	// fresh marks realms made in this process for a session whose
	// earlier scripts ran in another (their globals are gone).
	fresh map[string]bool
	// pools are the tools of each session's last model call.
	pools map[string][]tools.Definition
	// pending are the background scripts whose outcome the model has
	// not read yet, by session.
	pending map[string]map[int]bool
	// closing: the daemon stops; scripts it ends are left to the next
	// daemon's lost events.
	closing bool

	engineOnce sync.Once
	engineErr  error
}

func (*codeModeModule) Name() string { return CodeModeModuleName }

// Recover answers the background scripts the last daemon left running
// with Claude Code's lost event (CODEMODE-14).
func (m *codeModeModule) Recover(context.Context) error {
	path := m.pendingPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	_ = os.Remove(path)
	var left map[string][]int
	if json.Unmarshal(raw, &left) != nil {
		return nil
	}
	for sid, evals := range left {
		for _, n := range evals {
			_ = m.s.events.Durable(context.Background(), sid, event.CodeModeScript, map[string]any{
				"eval": n, "state": "ended", "outcome": "lost",
			})
			text := codemode.LostEvent(n, codemode.LostExited)
			go func() {
				if _, err := m.s.deliverNotice(context.Background(), sid, text, SourceSubagent, map[string]string{
					MetaTrigger: TriggerTaskNotification, "code_mode_eval": fmt.Sprint(n),
				}); err != nil {
					m.s.log.Warn("codemode: lost event not delivered", "session", sid, "eval", n, "err", err)
				}
			}()
		}
	}
	return nil
}

// pendingPath is the file of the background scripts still running, so a
// daemon that starts after this one can answer them as lost.
func (m *codeModeModule) pendingPath() string {
	return filepath.Join(m.s.cfg.DataDir, "code-mode-pending.json")
}

// dispatched counts a background script whose receipt was given; false
// when it already settled.
func (m *codeModeModule) dispatched(sessionID string, eval int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pending[sessionID]
	if p == nil {
		p = map[int]bool{}
		m.pending[sessionID] = p
	}
	if v, ok := p[eval]; ok && !v {
		delete(p, eval)
		return false
	}
	p[eval] = true
	m.savePendingLocked()
	return true
}

// savePendingLocked writes the running background scripts (m.mu held).
func (m *codeModeModule) savePendingLocked() {
	if m.closing || m.s == nil || m.s.cfg.DataDir == "" {
		return
	}
	left := map[string][]int{}
	for sid, p := range m.pending {
		for n, running := range p {
			if running {
				left[sid] = append(left[sid], n)
			}
		}
	}
	path := m.pendingPath()
	if len(left) == 0 {
		_ = os.Remove(path)
		return
	}
	if raw, err := json.Marshal(left); err == nil {
		_ = os.WriteFile(path, raw, 0o600)
	}
}

func (m *codeModeModule) Close(context.Context) error {
	m.mu.Lock()
	m.closing = true
	realms := m.realms
	m.realms = map[string]*repl.Realm{}
	m.mu.Unlock()
	for _, r := range realms {
		r.Close()
	}
	return nil
}

func (m *codeModeModule) Init(s *Services) error {
	m.s = s
	m.realms = map[string]*repl.Realm{}
	m.fresh = map[string]bool{}
	m.pools = map[string][]tools.Definition{}
	m.pending = map[string]map[int]bool{}
	for _, k := range []string{ConfigCodeMode, ConfigCodeModeReason, ConfigCodeModeRan, ConfigCodeModeLeft} {
		s.RegisterConfigValidator(k, func(ctx context.Context, c ConfigCheck) error {
			if _, client := CallerFrom(ctx); client {
				return fmt.Errorf("%w: %s is set by the daemon (session.code_mode)", ErrInvalidConfig, c.Key)
			}
			return nil
		})
	}
	s.RegisterToolProvider(m.provider)
	s.RegisterSessionDeleteObserver(func(_ context.Context, sess *session.Session) { m.drop(sess.ID) })
	s.AddHooks(&agent.Hooks{
		FinalToolFilters: []agent.ToolFilter{m.filter},
		Sections:         []agent.Section{{Kind: "code_mode", Build: m.section}},
	})
	s.registerCodeMode(m)
	return nil
}

func (m *codeModeModule) drop(sessionID string) {
	m.mu.Lock()
	r := m.realms[sessionID]
	delete(m.realms, sessionID)
	delete(m.fresh, sessionID)
	delete(m.pools, sessionID)
	delete(m.pending, sessionID)
	m.savePendingLocked()
	m.mu.Unlock()
	if r != nil {
		r.Close()
	}
}

// engineOK runs the engine self-check once.
func (m *codeModeModule) engineOK() bool {
	m.engineOnce.Do(func() { m.engineErr = repl.SelfCheck() })
	return m.engineErr == nil
}

// ---- the decision ----

// CodeModeRequest is session.code_mode's input.
type CodeModeRequest struct {
	SessionID string
	// Env is the client's own value of the variable (nil: not set).
	Env *string
	// Interactive: a person sits at the client (the opt-in can be
	// asked).
	Interactive bool
	// Background: a background job (sxh --bg).
	Background bool
	// Answer is the person's answer to the opt-in: "accept" or
	// "decline" ("" when not asked).
	Answer string
}

// CodeModeState is session.code_mode's result.
type CodeModeState struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Line is the start-up line ("" for none); Warning marks the ⚠
	// form.
	Line    string `json:"line,omitempty"`
	Warning bool   `json:"warning,omitempty"`
	// Status is the /status value.
	Status string `json:"status,omitempty"`
	// Notice is what the session's resume changed ("" for nothing).
	Notice string `json:"notice,omitempty"`
}

func stateOf(d codemode.Decision) CodeModeState {
	line, warn := d.Line()
	return CodeModeState{State: d.State, Reason: d.Reason, Line: line, Warning: warn, Status: codemode.StatusValue(d.State, d.Reason)}
}

func (s *Services) registerCodeMode(m *codeModeModule) { s.codeMode = m }

// SessionCodeMode decides whether a session runs in Code Mode, at its
// start (session.code_mode): the client sends its own value of the
// variable; settings, tool options, the opt-in and the engine check do
// the rest (codemode.Decide). The decision is kept in the session's
// configuration until the next call.
func (s *Services) SessionCodeMode(ctx context.Context, req CodeModeRequest) (CodeModeState, error) {
	m := s.codeMode
	if m == nil {
		return CodeModeState{}, fmt.Errorf("%w: Code Mode is not available in this daemon", ErrConflict)
	}
	sess, err := s.SessionGet(ctx, req.SessionID)
	if err != nil {
		return CodeModeState{}, err
	}
	home := sxhhome.For(s.cfg.DataDir)
	switch req.Answer {
	case "", "accept", "decline":
	default:
		return CodeModeState{}, invalidParams("answer must be accept or decline")
	}
	if req.Answer == "accept" {
		if err := home.UpdateGlobal(func(g *sxhhome.Global) error {
			g.SetRaw(globalCodeModeAccepted, json.RawMessage("true"))
			return nil
		}); err != nil {
			d := codemode.Decision{State: codemode.StateOff, Reason: codemode.ReasonCouldNotSave}
			return m.store(ctx, sess.ID, d, "")
		}
	}
	in := codemode.Inputs{Name: codemode.Env, Interactive: req.Interactive}
	if req.Env != nil {
		in.Shell = codemode.V(*req.Env)
	}
	snap := s.sessionSettings(ctx, sess.ID, sess.WorkspacePath)
	in.User, in.Project, in.Flag, in.Managed = codeModeLayers(snap)
	in.ToolsLeaveOut = m.toolsLeaveOut(ctx, sess.ID)
	in.Declined = req.Answer == "decline"
	in.Background = req.Background
	in.Accepted = codeModeAccepted(home)
	in.EngineOK = true
	if in.Shell.Set || in.User.Set || in.Flag.Set || in.Managed.Set {
		// The engine check runs only when Code Mode is asked for.
		in.EngineOK = m.engineOK()
	}
	d := codemode.Decide(in)
	notice := ""
	if !d.On() && sess.Config[ConfigCodeModeRan] == "1" && sess.Config[ConfigCodeModeLeft] != "1" {
		// A Code Mode session resumed without it moves to the ordinary
		// tools for good.
		notice = codemode.MovedToOrdinary
	}
	return m.store(ctx, sess.ID, d, notice)
}

func (m *codeModeModule) store(ctx context.Context, sessionID string, d codemode.Decision, notice string) (CodeModeState, error) {
	changes := map[string]string{ConfigCodeMode: d.State, ConfigCodeModeReason: d.Reason}
	if notice != "" {
		changes[ConfigCodeModeLeft] = "1"
	}
	if _, err := m.s.SessionConfigure(context.WithoutCancel(withoutCaller(ctx)), sessionID, changes, "system"); err != nil {
		return CodeModeState{}, err
	}
	st := stateOf(d)
	st.Notice = notice
	return st, nil
}

// withoutCaller drops the protocol caller from ctx (the daemon sets its
// own keys).
func withoutCaller(ctx context.Context) context.Context {
	return context.WithValue(ctx, callerKey{}, nil)
}

func codeModeAccepted(home sxhhome.Layout) bool {
	g, err := home.ReadGlobal()
	if err != nil || g == nil {
		return false
	}
	var ok bool
	_ = json.Unmarshal(g.Raw(globalCodeModeAccepted), &ok)
	return ok
}

// codeModeLayers reads the variable from the settings layers: user
// (sxh's and Claude Code's user settings), project (ignored by the
// decision: project and local settings can't set it), flag
// (--settings) and managed.
func codeModeLayers(snap *settings.Snapshot) (user, project, flag, managed codemode.Value) {
	if snap == nil {
		return
	}
	look := func(vals map[string]string) codemode.Value {
		for _, n := range []string{codemode.EnvClaude, codemode.Env} {
			if v, ok := vals[n]; ok {
				return codemode.V(v)
			}
		}
		return codemode.Value{}
	}
	merge := func(a, b codemode.Value) codemode.Value {
		// A 0 in either wins; else the later layer.
		switch {
		case a.Set && a.Val == "0":
			return a
		case b.Set:
			return b
		}
		return a
	}
	for _, l := range snap.EnvLayers() {
		vals := l.Values
		if l.Path != "" {
			vals = fileEnv(l.Path)
		}
		v := look(vals)
		switch l.Label {
		case "claude-user", string(settings.ScopeUser):
			user = merge(user, v)
		case "claude-project", string(settings.ScopeProject), "claude-local", string(settings.ScopeLocal):
			project = merge(project, v)
		case string(settings.ScopeFlag), string(settings.ScopeProfile):
			flag = merge(flag, v)
		case "claude-managed", string(settings.ScopeManaged):
			managed = merge(managed, v)
		}
	}
	return
}

// fileEnv reads the "env" object of a settings file.
func fileEnv(path string) map[string]string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var f struct {
		Env map[string]any `json:"env"`
	}
	if json.Unmarshal(b, &f) != nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range f.Env {
		out[k] = fmt.Sprint(v)
	}
	return out
}

// toolsLeaveOut reports whether the session's tool options (--tools,
// --disallowedTools, --restricted, a deny rule) leave REPL out.
func (m *codeModeModule) toolsLeaveOut(ctx context.Context, sessionID string) bool {
	defs := []tools.Definition{replDefinition()}
	if h := m.s.hooks(); h != nil {
		info := agent.TurnInfo{SessionID: sessionID}
		for _, f := range h.ToolFilters {
			if f != nil {
				defs = f(ctx, info, defs)
			}
		}
	}
	for _, d := range defs {
		if d.Name == codemode.ToolName {
			return false
		}
	}
	return true
}

// ---- tools and prompt ----

func replDefinition() tools.Definition {
	return tools.Definition{Name: codemode.ToolName, Description: codemode.Description,
		InputSchema: json.RawMessage(codemode.InputSchema), Effects: []tools.Effect{tools.EffectShell}}
}

func pollDefinition() tools.Definition {
	return tools.Definition{Name: codemode.PollTool, Description: codemode.PollDescription,
		InputSchema: json.RawMessage(codemode.PollSchema), Effects: []tools.Effect{tools.EffectRead}, ConcurrencySafe: true}
}

func (m *codeModeModule) provider(ws *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if info.SessionID == "" || info.Config[ConfigCodeMode] != codemode.StateOn {
		return nil, nil
	}
	return []tools.Tool{&replTool{m: m, ws: ws.Root()}, &pollTool{m: m}}, nil
}

// backgroundLane reports whether a permission mode runs scripts in the
// background lane (auto and bypass).
func backgroundLane(mode string) bool {
	return mode == "auto" || mode == "bypassPermissions"
}

func (m *codeModeModule) sessionConfig(ctx context.Context, sessionID string) map[string]string {
	sess, err := m.s.SessionGet(context.WithoutCancel(ctx), sessionID)
	if err != nil || sess == nil {
		return nil
	}
	return sess.Config
}

// filter offers REPL alone (and Poll in the background lane) to a Code
// Mode session, and keeps both from any other session.
func (m *codeModeModule) filter(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	cfg := m.sessionConfig(ctx, info.SessionID)
	on := cfg[ConfigCodeMode] == codemode.StateOn
	out := make([]tools.Definition, 0, 2)
	if !on {
		for _, d := range defs {
			if d.Name != codemode.ToolName && d.Name != codemode.PollTool {
				out = append(out, d)
			}
		}
		return out
	}
	m.mu.Lock()
	m.pools[info.SessionID] = defs
	m.mu.Unlock()
	bg := backgroundLane(cfg[ConfigPermissionMode])
	for _, d := range defs {
		if d.Name == codemode.ToolName || (bg && d.Name == codemode.PollTool) {
			out = append(out, d)
		}
	}
	return out
}

func (m *codeModeModule) section(ctx context.Context, info agent.TurnInfo) (string, error) {
	cfg := m.sessionConfig(ctx, info.SessionID)
	if cfg[ConfigCodeMode] != codemode.StateOn {
		if cfg[ConfigCodeModeLeft] == "1" {
			return codemode.ToolsChanged, nil
		}
		return "", nil
	}
	m.mu.Lock()
	pool := m.pools[info.SessionID]
	m.mu.Unlock()
	o := repl.PromptOptions{Tools: scriptTools(pool), Windows: runtime.GOOS == "windows"}
	if backgroundLane(cfg[ConfigPermissionMode]) {
		o.Own, o.Background = []string{codemode.PollTool}, true
	}
	sess, _ := m.s.SessionGet(ctx, info.SessionID)
	o.Agent = sess != nil && sess.Kind == session.KindSubagent
	return repl.Prompt(o), nil
}

// scriptTools are the tools a script can call: the pool without Code
// Mode's own tools.
func scriptTools(pool []tools.Definition) []repl.ToolInfo {
	out := make([]repl.ToolInfo, 0, len(pool))
	for _, d := range pool {
		switch d.Name {
		case codemode.ToolName, codemode.PollTool, "ToolSearch":
			continue
		}
		out = append(out, repl.ToolInfo{Name: d.Name, Description: d.Description, InputSchema: d.InputSchema})
	}
	return out
}

func (m *codeModeModule) realm(sessionID string, ran bool) (*repl.Realm, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.realms[sessionID]; r != nil {
		return r, false, nil
	}
	r, err := repl.New()
	if err != nil {
		return nil, false, err
	}
	m.realms[sessionID] = r
	return r, ran, nil
}

// ---- the REPL tool ----

type replTool struct {
	m  *codeModeModule
	ws string
}

func (t *replTool) Definition() tools.Definition { return replDefinition() }

// WaitsForUser: a script waits for its inner calls' prompts; its own
// limits stop it.
func (t *replTool) WaitsForUser() bool { return true }

// Summary is the row's text: the script's description.
func (t *replTool) Summary(input json.RawMessage) string {
	var in struct {
		Description string `json:"description"`
	}
	_ = json.Unmarshal(input, &in)
	return in.Description
}

type replInput struct {
	Code        string `json:"code"`
	Description string `json:"description"`
	Timeout     int    `json:"timeout"`
}

func (t *replTool) Execute(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
	var in replInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return tools.Result{Output: "REPL: invalid input: " + err.Error(), IsError: true}, nil
	}
	cc, _ := tools.CallFrom(ctx)
	cfg := t.m.sessionConfig(ctx, cc.SessionID)
	if cfg[ConfigCodeMode] != codemode.StateOn {
		return tools.Result{Output: codemode.CannotRunAnymore, IsError: true, NotRun: true}, nil
	}
	mode := cfg[ConfigPermissionMode]
	if mode == "auto" {
		if f := tools.ResponseFrom(ctx); (f != nil && f.HookChanged.Load()) || tools.HookChanged(ctx) {
			return tools.Result{Output: codemode.HookChangedCode, IsError: true, NotRun: true,
				Data: map[string]any{"code_mode": map[string]any{"label": codemode.LabelAutoUnchecked}}}, nil
		}
	}
	realm, lost, err := t.m.realm(cc.SessionID, cfg[ConfigCodeModeRan] == "1")
	if err != nil {
		return tools.Result{Output: codemode.EngineCheckFailed, IsError: true, NotRun: true}, nil
	}
	if cfg[ConfigCodeModeRan] != "1" {
		_, _ = t.m.s.SessionConfigure(context.WithoutCancel(withoutCaller(ctx)), cc.SessionID, map[string]string{ConfigCodeModeRan: "1"}, "system")
	}
	h := &replHost{m: t.m, ctx: ctx, ws: t.ws, sessionID: cc.SessionID, pool: tools.ToolPool(ctx),
		run: tools.NestedRunnerFrom(ctx), async: backgroundLane(mode)}
	if mode == "auto" {
		h.review = &tools.ScriptReview{Code: in.Code, ByPerson: cc.ByPerson}
	}
	if h.run == nil {
		return tools.Result{Output: "REPL: scripts run only in a turn of the agent loop", IsError: true, NotRun: true}, nil
	}
	opts := repl.Options{Code: in.Code, Description: in.Description, TimeoutMs: in.Timeout, Host: h}
	if h.async {
		opts.Async, opts.DispatchWait = true, dispatchWait()
		opts.WallCap = codemode.BackgroundCapHours * time.Hour
		sid := cc.SessionID
		opts.OnSettle = func(out codemode.Output) { t.m.settled(sid, out) }
	}
	out := realm.Run(ctx, opts)
	if out.Receipt && t.m.dispatched(cc.SessionID, out.Eval) {
		// The script runs on: /tasks lists it until it ends.
		_ = t.m.s.events.Durable(context.WithoutCancel(ctx), cc.SessionID, event.CodeModeScript, map[string]any{
			"eval": out.Eval, "state": "running", "description": in.Description, "snippet": scriptSnippet(in),
			"call_id": cc.CallID, "turn_id": cc.TurnID,
		})
	}
	if lost {
		out.Notes = append([]string{codemode.VMLost}, out.Notes...)
	}
	out.Notes = append(out.Notes, h.notes()...)
	return t.result(cc, out, h), nil
}

// result turns a script's output into the tool result.
func (t *replTool) result(cc tools.CallContext, out codemode.Output, h *replHost) tools.Result {
	text, cut := out.Text()
	if cut {
		if path := t.m.writeUncut(cc, out); path != "" {
			out.UncutOutputNote = codemode.UncutNote(path)
			text, _ = out.Text()
		}
	}
	if out.Receipt {
		text += "\n" + codemode.DispatchedNote
	}
	res := tools.Result{Output: text, IsError: out.Error != "" && !out.Receipt}
	view := map[string]any{"code": out.Code, "tools_used": out.ToolsUsed}
	if out.Label != "" {
		view["label"] = out.Label
	}
	if out.Cancelled != "" {
		view["cancelled"] = out.Cancelled
	}
	if out.Eval != 0 {
		view["eval"] = out.Eval
	}
	if out.Receipt {
		view["dispatched"] = true
	}
	res.Data = map[string]any{"code_mode": view, codemode.DataOutput: out.Record()}
	if h.userStopped() {
		res.Data[tools.DataUserStopped] = true
	}
	for _, im := range out.Images {
		res.Parts = append(res.Parts, tools.Part{Type: tools.PartImage, MediaType: im.MediaType, Data: im.Data})
	}
	for _, d := range out.Documents {
		res.Parts = append(res.Parts, tools.Part{Type: tools.PartDocument, MediaType: d.MediaType, Data: d.Data})
	}
	if len(res.Parts) > 0 {
		res.Parts = append([]tools.Part{{Type: tools.PartText, Text: text}}, res.Parts...)
	}
	return res
}

// writeUncut writes a cut output whole beside the session's tool
// results; "" when it can't.
func (m *codeModeModule) writeUncut(cc tools.CallContext, out codemode.Output) string {
	dir := filepath.Join(m.s.cfg.DataDir, "tool-results", cc.SessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	path := filepath.Join(dir, "repl-"+cc.CallID+".txt")
	text := out.Code + "\n\n" + out.Stdout + "\n" + out.Result + out.Error
	if os.WriteFile(path, []byte(text), 0o600) != nil {
		return ""
	}
	return path
}

func scriptSnippet(in replInput) string {
	t := strings.Join(strings.Fields(in.Code), " ")
	if r := []rune(t); len(r) > 80 {
		t = string(r[:80]) + "…"
	}
	return t
}

// settled delivers the outcome of a background script.
func (m *codeModeModule) settled(sessionID string, out codemode.Output) {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return
	}
	p := m.pending[sessionID]
	if p == nil {
		p = map[int]bool{}
		m.pending[sessionID] = p
	}
	if _, ok := p[out.Eval]; ok {
		delete(p, out.Eval)
	} else {
		p[out.Eval] = false // settled before its receipt was counted
	}
	m.savePendingLocked()
	m.mu.Unlock()
	outcome := "completed"
	switch {
	case out.Cancelled != "":
		outcome = "stopped"
	case out.Error != "":
		outcome = "failed"
	}
	_ = m.s.events.Durable(context.Background(), sessionID, event.CodeModeScript, map[string]any{
		"eval": out.Eval, "state": "ended", "outcome": outcome,
	})
	go func() {
		if _, err := m.s.deliverNotice(context.Background(), sessionID, out.EventText(), SourceSubagent, map[string]string{
			MetaTrigger: TriggerTaskNotification, "code_mode_eval": fmt.Sprint(out.Eval),
		}); err != nil {
			m.s.log.Warn("codemode: script outcome not delivered", "session", sessionID, "eval", out.Eval, "err", err)
		}
	}()
}

// ---- the host of a script's calls ----

type replHost struct {
	m         *codeModeModule
	ctx       context.Context
	ws        string
	sessionID string
	pool      []tools.Definition
	run       tools.NestedRunner
	review    *tools.ScriptReview
	async     bool

	mu      sync.Mutex
	stopped bool
	stopAll string // continue:false from a hook: every further call is refused
	// messages and errors are the hook feedback of the inner calls,
	// each once (at most 200 messages and 50 errors).
	messages, errors []string
	seen             map[string]bool
	cappedM, cappedE bool
}

// hookFeedback keeps an inner call's hook feedback for the script's
// result.
func (h *replHost) hookFeedback(res tools.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.seen == nil {
		h.seen = map[string]bool{}
	}
	for _, text := range []string{res.Followup, res.SystemNote} {
		text = strings.TrimSpace(text)
		if text == "" || h.seen[text] {
			continue
		}
		h.seen[text] = true
		isErr := strings.Contains(strings.ToLower(text), "hook error")
		switch {
		case isErr && len(h.errors) >= 50:
			h.cappedE = true
		case isErr:
			h.errors = append(h.errors, text)
		case len(h.messages) >= 200:
			h.cappedM = true
		default:
			h.messages = append(h.messages, text)
		}
	}
}

// notes are the hook texts sent with the script's result.
func (h *replHost) notes() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := append(append([]string(nil), h.errors...), h.messages...)
	if h.cappedE {
		out = append(out, codemode.HookErrorsCapped)
	}
	if h.cappedM {
		out = append(out, codemode.HookMessagesCapped)
	}
	if h.stopAll != "" {
		out = append(out, "A hook returned continue: false, so the code's further tool calls were refused: "+h.stopAll)
	}
	return out
}

func (h *replHost) userStopped() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopped
}

func (h *replHost) Tools() []repl.ToolInfo { return scriptTools(h.pool) }

func (h *replHost) def(name string) (tools.Definition, bool) {
	for _, d := range h.pool {
		if d.Name == name {
			return d, true
		}
	}
	return tools.Definition{}, false
}

func (h *replHost) Call(ctx context.Context, name string, input json.RawMessage) repl.CallResult {
	switch name {
	case codemode.ToolName, codemode.PollTool:
		return repl.CallResult{Output: fmt.Sprintf(codemode.NotInCode, name), IsError: true, Refused: true}
	}
	h.mu.Lock()
	stopAll := h.stopAll
	h.mu.Unlock()
	if stopAll != "" {
		return repl.CallResult{Output: codemode.HookContinueFalse, IsError: true, Refused: true}
	}
	d, ok := h.def(name)
	if !ok {
		return repl.CallResult{Output: tools.NoSuchTool + name, IsError: true, Refused: true}
	}
	if h.async && name == "Bash" {
		var in struct {
			Background bool `json:"run_in_background"`
		}
		if json.Unmarshal(input, &in) == nil && in.Background {
			return repl.CallResult{Output: codemode.RunInBackgroundOff, IsError: true, Refused: true}
		}
	}
	// The call keeps the turn's values (the session, the response's
	// flags) and the script's own life.
	cctx := mergeValues(ctx, h.ctx)
	if h.review != nil {
		cctx = tools.WithScriptReview(cctx, h.review)
	}
	cctx = tools.WithPromptWait(cctx, repl.PauseFrom(ctx))
	out := h.run(cctx, tools.NestedCall{Definition: d, Input: input})
	res := out.Result
	h.hookFeedback(res)
	cr := repl.CallResult{Output: res.Output, Data: res.Data, IsError: res.IsError}
	if res.IsError && res.NotRun {
		cr.Refused = true
	}
	if res.Output == tools.UserRejected {
		// No or Esc at the prompt of an inner call stops the script.
		cr.Stop = true
		h.mu.Lock()
		h.stopped = true
		h.mu.Unlock()
	}
	if reason, ok := res.Data[agent.DataHookStopped].(string); ok {
		// A hook returned continue: false: the rest of the script's
		// calls are refused.
		h.mu.Lock()
		h.stopAll = orText(reason, "continue: false")
		h.mu.Unlock()
	}
	for _, p := range res.Parts {
		switch p.Type {
		case tools.PartImage:
			cr.Images = append(cr.Images, codemode.Media{MediaType: p.MediaType, Data: p.Data})
		case tools.PartDocument:
			cr.Documents = append(cr.Documents, codemode.Media{MediaType: p.MediaType, Data: p.Data})
		}
	}
	return cr
}

// ReadFile reads a file for edit(), write() and file(): a file in the
// workspace directly, any other through an inner Read call.
func (h *replHost) ReadFile(ctx context.Context, path string) (string, bool, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(h.ws, path)
	}
	path = filepath.Clean(path)
	if rel, err := filepath.Rel(h.ws, path); err == nil && !strings.HasPrefix(rel, "..") {
		b, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return "", true, nil
		}
		return string(b), false, err
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return "", true, nil
	}
	d, ok := h.def("Read")
	if !ok {
		return "", false, fmt.Errorf("%s", codemode.ReadNeedsApproval)
	}
	input, _ := json.Marshal(map[string]any{"file_path": path})
	out := h.run(mergeValues(ctx, h.ctx), tools.NestedCall{Definition: d, Input: input})
	if out.Result.IsError {
		return "", false, fmt.Errorf("%s", firstLineOf(out.Result.Output))
	}
	b, err := os.ReadFile(path)
	return string(b), false, err
}

func orText(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// mergedCtx is a context with the life (deadline, cancel) of one and
// the values of another, the first's values first.
type mergedCtx struct {
	context.Context
	values context.Context
}

func (c mergedCtx) Value(k any) any {
	if v := c.Context.Value(k); v != nil {
		return v
	}
	return c.values.Value(k)
}

func mergeValues(life, values context.Context) context.Context {
	return mergedCtx{Context: life, values: values}
}

// ---- the Poll tool ----

type pollTool struct{ m *codeModeModule }

func (t *pollTool) Definition() tools.Definition { return pollDefinition() }
func (t *pollTool) WaitsForUser() bool           { return true }

// pollWait is the longest one Poll call waits.
var pollWait = 10 * time.Minute

func (t *pollTool) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	cc, _ := tools.CallFrom(ctx)
	t.m.mu.Lock()
	r := t.m.realms[cc.SessionID]
	t.m.mu.Unlock()
	if r == nil || len(r.Running()) == 0 {
		return tools.Result{Output: codemode.PollNothing}, nil
	}
	still := r.Wait(ctx, pollWait)
	// Give the delivery of the outcome a moment to land.
	time.Sleep(50 * time.Millisecond)
	if len(still) == 0 {
		return tools.Result{Output: "Every background script has ended; its outcome arrives as an event.", Data: map[string]any{"running": []int{}}}, nil
	}
	return tools.Result{Output: codemode.StatusEvent(still), Data: map[string]any{"running": still}}, nil
}

// CodeModeRunning lists a session's scripts still running (/tasks).
func (s *Services) CodeModeRunning(sessionID string) []repl.Info {
	m := s.codeMode
	if m == nil {
		return nil
	}
	m.mu.Lock()
	r := m.realms[sessionID]
	m.mu.Unlock()
	if r == nil {
		return nil
	}
	return r.Running()
}

// CodeModeStop stops one of a session's scripts (/tasks).
func (s *Services) CodeModeStop(sessionID string, id int) string {
	m := s.codeMode
	if m == nil {
		return "no such script"
	}
	m.mu.Lock()
	r := m.realms[sessionID]
	m.mu.Unlock()
	if r == nil {
		return "no such script"
	}
	return r.Abort(id, codemode.StoppedByPerson, "person")
}

// subagentCodeMode reports whether a subagent spawned from a session
// with config parent works in Code Mode: its parent does, and it is a
// fork or its tools list names REPL (Claude Code 2.1.346).
func subagentCodeMode(parent map[string]string, fork bool, agentTools []string) bool {
	return parent[ConfigCodeMode] == codemode.StateOn && (fork || slices.Contains(agentTools, codemode.ToolName))
}
