// Package prefs is where the terminal client keeps its preferences, in
// the places Claude Code 2.1.337 keeps its own (docs/cc-parity/
// source-notes/configuration-2.1.337.md sections 4.3 and 9.2):
//
//   - User: the user settings file (~/.sxh/settings.json), read and
//     written through the daemon (settings.get, settings.update with
//     scope "user"), under Claude Code's key names;
//   - Local: the project's .sxh/settings.local.json, through the daemon
//     too (scope "local");
//   - Global: the top level of the global state file (~/.sxh.json), which
//     the client writes itself (sxhhome.UpdateGlobal).
//
// Preferences Claude Code has no key for are members of one object of
// the user settings, "sxhTui".
//
// Values is an immutable snapshot the client reads from; Store does the
// I/O. A setting of a settings file is read as merged by the daemon, so
// a project, flag or managed value overrides the user's, as in Claude
// Code.
package prefs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Place is the file a preference is written to.
type Place uint8

const (
	User Place = iota
	Local
	Global
)

// String names the place as the user knows it.
func (p Place) String() string {
	switch p {
	case Local:
		return ".sxh/settings.local.json"
	case Global:
		return "~/.sxh.json"
	}
	return "~/.sxh/settings.json"
}

func (p Place) scope() string {
	if p == Local {
		return "local"
	}
	return "user"
}

// Pref names one preference: its place and the path of its key.
// ["verbose"], ["permissions", "defaultMode"], ["modelSettings",
// "<model id>", "effortLevel"].
type Pref struct {
	Place Place
	Path  []string
}

// U, L and G build a preference of the user settings, the local settings
// and the global state file.
func U(path ...string) Pref { return Pref{Place: User, Path: path} }
func L(path ...string) Pref { return Pref{Place: Local, Path: path} }
func G(path ...string) Pref { return Pref{Place: Global, Path: path} }

// TUI is a member of the sxh-only object of the user settings.
func TUI(name string) Pref { return U("sxhTui", name) }

// Name is the key as written in the file ("permissions.defaultMode").
func (p Pref) Name() string { return strings.Join(p.Path, ".") }

func (p Pref) id() string { return string(rune('0'+p.Place)) + strings.Join(p.Path, "\x00") }

// The preferences of the client, by Claude Code's key where it has one.
var (
	Theme           = U("theme")
	EditorMode      = U("editorMode")
	VimRemaps       = U("vimInsertModeRemaps")
	Verbose         = U("verbose")
	NotifChannel    = U("preferredNotifChannel")
	AutoCompact     = U("autoCompactEnabled")
	AutoCompactWin  = U("autoCompactWindow")
	IdleCompaction  = U("idleCompaction")
	SpinnerTips     = U("spinnerTipsEnabled")
	ReducedMotion   = U("prefersReducedMotion")
	AlwaysThinking  = U("alwaysThinkingEnabled")
	PromptSuggest   = U("promptSuggestionEnabled")
	AwaySummary     = U("awaySummaryEnabled")
	Checkpointing   = U("fileCheckpointingEnabled")
	EnableWorkflows = U("enableWorkflows")
	DisableWorkflow = U("disableWorkflows")
	WorkflowKeyword = U("workflowKeywordTriggerEnabled")
	ProgressBar     = U("terminalProgressBarEnabled")
	TurnDuration    = U("showTurnDuration")
	TodoFeature     = U("todoFeatureEnabled")
	TimeFormat      = U("timeFormat")
	TimeZone        = U("timeZone")
	// Client keys of Claude Code the TUI reads (CONF-160..179).
	RespondToBash        = U("respondToBashCommands")
	ShowClearContextPlan = U("showClearContextOnPlanAccept")
	// PlanSidebar: /plan has the model write a plan for review instead of
	// entering plan mode (Claude Code 2.1.346's plan sidebar, OWN-044).
	// Claude Code's own key for it is not in its string tables; this
	// name is sxh's.
	PlanSidebar           = TUI("planSidebar")
	TitleFromRename       = U("terminalTitleFromRename")
	EmojiCompletion       = U("emojiCompletionEnabled")
	Announcements         = U("companyAnnouncements")
	NumStartups           = G("numStartups")
	MaxProseWidth         = U("maxProseWidth")
	AXScreenReader        = U("axScreenReader")
	ViewMode              = U("viewMode")
	CCTui                 = U("tui")
	SkipAutoPrompt        = U("skipAutoPermissionPrompt")
	SeenAutoDefaultNotice = G("hasSeenAutoDefaultNotice")
	SeenAutoDefaultNudge  = G("hasSeenAutoDefaultNudge")
	DisableAgentView      = U("disableAgentView")
	TeammateMode          = U("teammateMode")
	WheelAcceleration     = U("wheelScrollAccelerationEnabled")
	PRURLTemplate         = U("prUrlTemplate")
	FooterLinksRegexes    = U("footerLinksRegexes")
	FileSuggestion        = U("fileSuggestion")
	SubagentStatusLine    = U("subagentStatusLine")
	BreakReminder         = U("breakReminder")
	QuietHours            = U("quietHours")
	Spellcheck            = U("spellcheck")
	ThinkingSummaries     = U("showThinkingSummaries")
	ClawdFileProgress     = U("clawdFileProgressEnabled")
	KeybindingFlavor      = U("keybindingFlavor")
	DefaultMode           = U("permissions", "defaultMode")
	WorktreeBaseRef       = U("worktree", "baseRef")
	AutoModeInPlan        = U("useAutoModeDuringPlan")
	AutoScroll            = U("autoScrollEnabled")
	Language              = U("language")
	QuestionTimeout       = U("askUserQuestionTimeout")
	DialogExpiry          = U("dialogExpiry")
	CrossSession          = U("crossSessionInbound")
	RemoteReceipts        = U("remoteMessageReceipts")
	InputNeededPush       = U("inputNeededNotifEnabled")
	AgentPush             = U("agentPushNotifEnabled")
	MainAgent             = U("agent")
	EnableArtifact        = U("enableArtifact")
	DisableArtifact       = U("disableArtifact")
	// AutoUpdatesChannel and MinimumVersion are followed by sxh update.
	AutoUpdatesChannel = U("autoUpdatesChannel")
	MinimumVersion     = U("minimumVersion")
	SyntaxOff          = U("syntaxHighlightingDisabled")
	Timestamps         = U("showMessageTimestamps")
	Model              = U("model")
	// FastMode is /fast's saved choice; FastModePerSession (read only)
	// keeps it to the session.
	FastMode           = U("fastMode")
	FastModePerSession = U("fastModePerSessionOptIn")
	ModelSettings      = U("modelSettings")
	StatusLine         = U("statusLine")
	// DisableAllHooks and AllowManagedHooksOnly gate the status line.
	DisableAllHooks       = U("disableAllHooks")
	AllowManagedHooksOnly = U("allowManagedHooksOnly")
	SkipDangerous         = U("skipDangerousModePermissionPrompt")
	// AvailableModels is read only: the models /model offers.
	AvailableModels = U("availableModels")
	// DeniedModels, AvailableModelsMatch and EnforceAvailableModels are
	// read only: the rest of the model policy.
	DeniedModels           = U("deniedModels")
	AvailableModelsMatch   = U("availableModelsMatch")
	EnforceAvailableModels = U("enforceAvailableModels")

	OutputStyle = L("outputStyle")
	DefaultView = L("defaultView")

	RespectGitignore = G("respectGitignore")
	CopyFullResponse = G("copyFullResponse")
	CopyOnSelect     = G("copyOnSelect")
	DefaultToAgents  = G("defaultToAgentsView")
	LeftArrowAgents  = G("leftArrowOpensAgents")
	// FleetViewGroupMode is the agents view's grouping, written by its
	// switch-views key (Claude Code: "state", "directory" or "group").
	FleetViewGroupMode = G("fleetViewGroupMode")
	ExternalEditorCtx  = G("externalEditorContext")
	PRStatusFooter     = G("prStatusFooterEnabled")
	AutoConnectIDE     = G("autoConnectIde")
	WorkflowSize       = G("workflowSizeGuideline")
	DiffTool           = G("diffTool")
	// DiffSidebarOpen and DiffSidebarBaseMode keep the side diff panel
	// (/diff) and its mode (session, uncommitted, branch), as Claude
	// Code's global file does.
	DiffSidebarOpen     = G("diffSidebarOpen")
	DiffSidebarBaseMode = G("diffSidebarBaseMode")

	Motion       = TUI("motion")
	Mouse        = TUI("mouse")
	Title        = TUI("title")
	FooterStatus = TUI("footerStatus")
	SpinnerVerbs = TUI("spinnerVerbs")
	// CCSpinnerVerbs is Claude Code's spinnerVerbs object; it wins over
	// the sxhTui alias.
	CCSpinnerVerbs     = U("spinnerVerbs")
	ScreenReader       = TUI("screenReader")
	Autostart          = TUI("autostart")
	ApprovalNotify     = TUI("approvalNotify")
	ApprovalTitleBadge = TUI("approvalTitleBadge")
	FocusView          = TUI("focusView")
	HighContrast       = TUI("highContrast")
	Hyperlinks         = TUI("hyperlinks")
	SynchronizedOutput = TUI("synchronizedOutput")
)

// ModelEffort is modelSettings.<model id>.effortLevel.
func ModelEffort(modelID string) Pref { return U("modelSettings", modelID, "effortLevel") }

// SavedEffort is the effort the settings give sessions of a model
// (modelID "" = unknown): modelSettings.<model>.effortLevel, else
// effortLevel, but not the user settings' for a model that leaves it out
// (claudemodel.IgnoresSavedEffort); "" = none, or auto.
func (v *Values) SavedEffort(modelID string) string {
	level := ""
	if modelID != "" {
		level = v.String(ModelEffort(modelID))
	}
	if all := U("effortLevel"); level == "" && !(v.Source(all) == "user" && claudemodel.IgnoresSavedEffort(modelID)) {
		level = v.String(all)
	}
	if level == "auto" || level == "unset" {
		return ""
	}
	return level
}

// Diagnostic is one problem of a settings file, as settings.get reports
// it.
type Diagnostic struct {
	Scope    string `json:"scope"`
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Key      string `json:"key,omitempty"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// ScopeFile is one settings file of the merge.
type ScopeFile struct {
	Scope    string `json:"scope"`
	Path     string `json:"path"`
	Exists   bool   `json:"exists"`
	Loaded   bool   `json:"loaded"`
	Writable bool   `json:"writable"`
	Errors   int    `json:"errors"`
}

// view is the part of the settings.get result the client reads.
type view struct {
	Precedence []string    `json:"precedence"`
	Scopes     []ScopeFile `json:"scopes"`
	Settings   []struct {
		Key     string                     `json:"key"`
		Set     bool                       `json:"set"`
		Value   json.RawMessage            `json:"value"`
		Scope   string                     `json:"scope"`
		ByScope map[string]json.RawMessage `json:"by_scope"`
	} `json:"settings"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	// ValidationErrors are the problems of the settings files, as the
	// daemon lists them (the TUI's settings dialog decodes them).
	ValidationErrors json.RawMessage `json:"validation_errors"`
}

type entry struct {
	set     bool
	value   json.RawMessage
	scope   string
	byScope map[string]json.RawMessage
}

// Values is a snapshot of the preferences. The zero value and nil are
// empty snapshots: every getter returns its default.
type Values struct {
	entries    map[string]entry
	precedence []string
	global     map[string]json.RawMessage
	over       map[string]override
	// Scopes and Diagnostics are those of settings.get.
	Scopes      []ScopeFile
	Diagnostics []Diagnostic
	// ValidationErrors is settings.get's validation_errors, undecoded.
	ValidationErrors json.RawMessage
	// Loaded says the settings came from the daemon (false: the daemon
	// has no settings module, or it was not asked yet).
	Loaded bool
}

type override struct {
	p   Pref
	raw json.RawMessage // nil = removed
}

var defaultPrecedence = []string{"managed", "flag", "profile", "local", "project", "user", "system"}

func fromView(v *view, global map[string]json.RawMessage) *Values {
	out := &Values{entries: map[string]entry{}, precedence: v.Precedence, global: global,
		Scopes: v.Scopes, Diagnostics: v.Diagnostics, ValidationErrors: v.ValidationErrors, Loaded: true}
	if len(out.precedence) == 0 {
		out.precedence = defaultPrecedence
	}
	for _, s := range v.Settings {
		out.entries[s.Key] = entry{set: s.Set, value: s.Value, scope: s.Scope, byScope: s.ByScope}
	}
	return out
}

// FromGlobal is a snapshot with only the global state file (no daemon).
func FromGlobal(global map[string]json.RawMessage) *Values {
	return &Values{global: global}
}

// With returns a copy in which p has value (nil = removed) until the
// next snapshot: what the screen shows while a write is under way.
func (v *Values) With(p Pref, value any) *Values {
	out := &Values{}
	if v != nil {
		*out = *v
	}
	out.over = map[string]override{}
	if v != nil {
		for k, o := range v.over {
			out.over[k] = o
		}
	}
	o := override{p: p}
	if value != nil {
		o.raw, _ = json.Marshal(value)
	}
	out.over[p.id()] = o
	return out
}

// Carry returns v with the overrides of prev that are listed in pending
// (writes that have not finished).
func (v *Values) Carry(prev *Values, pending []Pref) *Values {
	if prev == nil || len(pending) == 0 {
		return v
	}
	out := v
	for _, p := range pending {
		if o, ok := prev.over[p.id()]; ok {
			var val any
			if o.raw != nil {
				val = o.raw
			}
			out = out.With(p, val)
		}
	}
	return out
}

// Known reports whether the daemon has a key for p (a preference of the
// global state file always is).
func (v *Values) Known(p Pref) bool {
	if p.Place == Global {
		return true
	}
	if v == nil {
		return false
	}
	_, _, ok := v.resolve(p.Path)
	return ok
}

// resolve finds the registered key that holds path: the longest dotted
// prefix the daemon knows; rest is the member path inside its value.
func (v *Values) resolve(path []string) (key string, rest []string, ok bool) {
	for n := len(path); n > 0; n-- {
		k := strings.Join(path[:n], ".")
		if _, ok := v.entries[k]; ok {
			return k, path[n:], true
		}
	}
	return "", nil, false
}

// member walks an object along path.
func member(raw json.RawMessage, path []string) (json.RawMessage, bool) {
	for _, name := range path {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil {
			return nil, false
		}
		next, ok := m[name]
		if !ok {
			return nil, false
		}
		raw = next
	}
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil, false
	}
	return raw, true
}

// Raw is the effective JSON value of p (false when unset).
func (v *Values) Raw(p Pref) (json.RawMessage, bool) {
	raw, _, ok := v.lookup(p)
	return raw, ok
}

// Source is the scope the effective value of p comes from: "user",
// "project", "local", "flag", "profile", "managed", "system", "global",
// or "" when unset.
func (v *Values) Source(p Pref) string {
	_, src, _ := v.lookup(p)
	return src
}

func (v *Values) lookup(p Pref) (json.RawMessage, string, bool) {
	if v == nil || len(p.Path) == 0 {
		return nil, "", false
	}
	if o, ok := v.over[p.id()]; ok {
		return o.raw, p.Place.scope(), o.raw != nil
	}
	if p.Place == Global {
		raw, ok := member(v.global[p.Path[0]], p.Path[1:])
		if _, has := v.global[p.Path[0]]; !has {
			ok = false
		}
		return raw, "global", ok
	}
	key, rest, ok := v.resolve(p.Path)
	if !ok {
		return nil, "", false
	}
	e := v.entries[key]
	if len(rest) == 0 {
		if !e.set {
			return nil, "", false
		}
		raw, ok := member(e.value, nil)
		return raw, e.scope, ok
	}
	// A member of an object: the highest scope that sets it.
	for _, scope := range v.precedence {
		if raw, ok := member(e.byScope[scope], rest); ok && len(e.byScope[scope]) > 0 {
			return raw, scope, true
		}
	}
	return nil, "", false
}

// In is the value p has in one scope ("user", "local", ...), before
// merging.
func (v *Values) In(p Pref, scope string) (json.RawMessage, bool) {
	if v == nil || p.Place == Global {
		return nil, false
	}
	if o, ok := v.over[p.id()]; ok && scope == p.Place.scope() {
		return o.raw, o.raw != nil
	}
	key, rest, ok := v.resolve(p.Path)
	if !ok {
		return nil, false
	}
	raw, has := v.entries[key].byScope[scope]
	if !has {
		return nil, false
	}
	return member(raw, rest)
}

// Bool is the value of a boolean preference, def when unset or not a
// boolean.
func (v *Values) Bool(p Pref, def bool) bool {
	raw, ok := v.Raw(p)
	var b bool
	if !ok || json.Unmarshal(raw, &b) != nil {
		return def
	}
	return b
}

// String is the value of a string preference ("" when unset).
func (v *Values) String(p Pref) string {
	raw, ok := v.Raw(p)
	var s string
	if ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

// Int is the value of a numeric preference (0, false when unset).
func (v *Values) Int(p Pref) (int64, bool) {
	raw, ok := v.Raw(p)
	var n int64
	if !ok || json.Unmarshal(raw, &n) != nil {
		return 0, false
	}
	return n, true
}

// IsSet reports whether p has a value.
func (v *Values) IsSet(p Pref) bool {
	_, ok := v.Raw(p)
	return ok
}

// Caller is the daemon connection (daemonlink.Link has it).
type Caller interface {
	Call(ctx context.Context, method string, params any, result any) error
}

// Store reads and writes the preferences.
type Store struct {
	// Link reaches the daemon (nil: only the global state file).
	Link Caller
	// SessionID selects the session whose settings are read and whose
	// attachment authorizes settings.update; Workspace is used for
	// reading while there is no session.
	SessionID string
	Workspace string
	// Home is the layout whose global state file holds the Global
	// preferences (the zero value: none, they are not kept).
	Home sxhhome.Layout

	mu sync.Mutex
}

// SetSession names the session the next reads and writes go through.
func (s *Store) SetSession(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.SessionID = id
	s.mu.Unlock()
}

// ErrUnknownKey: the daemon has no key for a preference.
var ErrUnknownKey = errors.New("sxh-daemon does not know this setting")

// ErrNoStore: there is no file to write the preference to.
var ErrNoStore = errors.New("no place to save the setting")

func (s *Store) getParams() map[string]any {
	switch {
	case s.SessionID != "":
		return map[string]any{"session_id": s.SessionID}
	case s.Workspace != "":
		return map[string]any{"workspace_path": s.Workspace}
	}
	return map[string]any{}
}

func (s *Store) readGlobal() (map[string]json.RawMessage, error) {
	if !s.Home.Valid() {
		return nil, nil
	}
	g, err := s.Home.ReadGlobal()
	if err != nil {
		return nil, err
	}
	return g.Extra, nil
}

// Load reads the preferences. A daemon without the settings module (or
// no daemon) gives the global ones only; err then says why.
func (s *Store) Load(ctx context.Context) (*Values, error) {
	if s == nil {
		return &Values{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(ctx)
}

func (s *Store) load(ctx context.Context) (*Values, error) {
	global, gerr := s.readGlobal()
	if s.Link == nil {
		return FromGlobal(global), gerr
	}
	var v view
	if err := s.Link.Call(ctx, "settings.get", s.getParams(), &v); err != nil {
		return FromGlobal(global), err
	}
	return fromView(&v, global), gerr
}

// Change is one write: Value nil removes the key.
type Change struct {
	Pref  Pref
	Value any
}

// Set writes one preference and returns the snapshot after the write.
func (s *Store) Set(ctx context.Context, p Pref, value any) (*Values, error) {
	return s.Apply(ctx, Change{Pref: p, Value: value})
}

// Apply writes the changes in order and returns the snapshot after the
// last one. It stops at the first failure.
func (s *Store) Apply(ctx context.Context, changes ...Change) (*Values, error) {
	if s == nil {
		return &Values{}, ErrNoStore
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range changes {
		var err error
		if c.Pref.Place == Global {
			err = s.setGlobal(c.Pref, c.Value)
		} else {
			err = s.setSetting(ctx, c.Pref, c.Value)
		}
		if err != nil {
			cur, _ := s.load(ctx)
			return cur, err
		}
	}
	return s.load(ctx)
}

func (s *Store) setGlobal(p Pref, value any) error {
	if !s.Home.Valid() || len(p.Path) == 0 {
		return ErrNoStore
	}
	var raw json.RawMessage
	if value != nil {
		var err error
		if raw, err = json.Marshal(value); err != nil {
			return err
		}
	}
	return s.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		cur := g.Extra[p.Path[0]]
		next, err := setMember(cur, p.Path[1:], raw)
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name(), err)
		}
		if next == nil {
			delete(g.Extra, p.Path[0])
			return nil
		}
		if g.Extra == nil {
			g.Extra = map[string]json.RawMessage{}
		}
		g.Extra[p.Path[0]] = next
		return nil
	})
}

func (s *Store) setSetting(ctx context.Context, p Pref, value any) error {
	if s.Link == nil || s.SessionID == "" {
		return ErrNoStore
	}
	var v view
	if err := s.Link.Call(ctx, "settings.get", s.getParams(), &v); err != nil {
		return err
	}
	cur := fromView(&v, nil)
	key, rest, ok := cur.resolve(p.Path)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownKey, p.Name())
	}
	scope := p.Place.scope()
	var raw json.RawMessage
	if value != nil {
		var err error
		if raw, err = json.Marshal(value); err != nil {
			return err
		}
	}
	if len(rest) > 0 {
		// A member of an object key: the whole object of that scope is
		// rewritten.
		next, err := setMember(cur.entries[key].byScope[scope], rest, raw)
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name(), err)
		}
		raw = next
	}
	params := map[string]any{"session_id": s.SessionID, "scope": scope, "key": key, "op": "set", "value": raw}
	if raw == nil {
		params["op"] = "unset"
		delete(params, "value")
	}
	return s.Link.Call(ctx, "settings.update", params, nil)
}

// setMember sets (value != nil) or removes the member at path inside the
// JSON object obj, keeping the order of the other members. With an empty
// path it returns value. An object left without members is nil.
func setMember(obj json.RawMessage, path []string, value json.RawMessage) (json.RawMessage, error) {
	if len(path) == 0 {
		return value, nil
	}
	var keys []string
	vals := map[string]json.RawMessage{}
	if t := bytes.TrimSpace(obj); len(t) > 0 && string(t) != "null" {
		dec := json.NewDecoder(bytes.NewReader(t))
		tok, err := dec.Token()
		if d, ok := tok.(json.Delim); err != nil || !ok || d != '{' {
			return nil, errors.New("the value in the file is not an object")
		}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name, _ := kt.(string)
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return nil, err
			}
			if _, dup := vals[name]; !dup {
				keys = append(keys, name)
			}
			vals[name] = raw
		}
	}
	name := path[0]
	next, err := setMember(vals[name], path[1:], value)
	if err != nil {
		return nil, err
	}
	_, had := vals[name]
	switch {
	case next == nil && had:
		delete(vals, name)
		for i, k := range keys {
			if k == name {
				keys = append(keys[:i], keys[i+1:]...)
				break
			}
		}
	case next != nil:
		if !had {
			keys = append(keys, name)
		}
		vals[name] = next
	}
	if len(keys) == 0 {
		return nil, nil
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kn, _ := json.Marshal(k)
		b.Write(kn)
		b.WriteByte(':')
		b.Write(bytes.TrimSpace(vals[k]))
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}
