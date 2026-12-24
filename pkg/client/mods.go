package client

import (
	"context"
	"encoding/json"
	"errors"
)

// Mods: hooks modules (plugins of function hooks, Claude Code's Mod API)
// run in the daemon; a client draws what they render and sends the
// person's input back. See docs/protocol/mods.md. Feature strings: mods
// (hooks modules load), mods_render (mods.render and the ui events),
// mods_client (Client surface modules are shipped as mods.client_module).

// Mods events.
const (
	// EventModsChanged (ephemeral): the loaded set or what it hooks
	// changed. Payload: ModsList.
	EventModsChanged = "mods.changed"
	// EventModsInvalidate (ephemeral): a cached drawing is stale.
	// Payload: ModsInvalidate.
	EventModsInvalidate = "mods.invalidate"
	// EventModsNotice (durable): a dim `∷ <plugin>: <text>` transcript
	// row. Payload: ModsNotice.
	EventModsNotice = "mods.notice"
	// EventModsLog (durable): a $.ui.log line. Payload: ModsNotice.
	EventModsLog = "mods.log"
	// EventModsToast (ephemeral): $.ui.toast. Payload: ModToast.
	EventModsToast = "mods.toast"
	// EventModsStatus (ephemeral): $.ui.status. Payload: ModsStatusEvent.
	EventModsStatus = "mods.status"
	// EventModsPane (ephemeral): $.ui.open / $.ui.close. Payload:
	// ModsPaneEvent.
	EventModsPane = "mods.pane"
	// EventModsPlaced (durable): $.ui.place. Payload: ModPlaced.
	EventModsPlaced = "mods.placed"
	// EventModsClientCall (ephemeral): the daemon asks a controller to
	// act; answer with ModsReply. Payload: ModsClientCall.
	EventModsClientCall = "mods.client_call"
	// EventModsClientModule (ephemeral): a Client surface module's
	// bundled JavaScript. Payload: ModsClientModule.
	EventModsClientModule = "mods.client_module"
	// EventModsHotReloadQuestion (durable): "Turn on the mods Claude
	// writes in this session?". Payload: ModsHotReloadQuestion.
	EventModsHotReloadQuestion = "mods.hot_reload_question"
	// EventModsHotReloadAnswered (durable): the question was answered.
	// Payload: ModsHotReloadAnswered.
	EventModsHotReloadAnswered = "mods.hot_reload_answered"
)

// Feature strings of the mods area.
const (
	FeatureMods       = "mods"
	FeatureModsRender = "mods_render"
	FeatureModsClient = "mods_client"
	// FeatureModsGuard: the organization's guard is seated with managed
	// settings and listed first in mods.list; extensions.reload re-reads
	// the session's installed mods.
	FeatureModsGuard = "mods_guard"
	// FeatureModsBuiltins: mods.list carries builtins, the built-in
	// plugins with their switches.
	FeatureModsBuiltins = "mods_builtins"
)

// ModInfo is one loaded mod.
type ModInfo struct {
	Name       string `json:"name"`
	Tier       string `json:"tier"`
	Provenance string `json:"provenance"`
	Version    string `json:"version,omitempty"`
	Root       string `json:"root,omitempty"`
	// State is "loaded", or "failed" for a plugin whose hooks module is
	// not running: Errors then holds the reason.
	State  string   `json:"state"`
	Errors []string `json:"errors,omitempty"`
	Events []string `json:"events"`
	// Note names the events of a loaded mod's hooks that do not run
	// under the organization's guard.
	Note string `json:"note,omitempty"`
}

// ModSite is one hooked render site. Component "*" is any site;
// Plugin "*" is every plugin's instances.
type ModSite struct {
	Component string `json:"component"`
	Plugin    string `json:"plugin"`
	Hook      string `json:"hook"`
	Matcher   string `json:"matcher,omitempty"`
}

// ModKey is one ui.key hook and the keys it names ("*": any key).
type ModKey struct {
	Hook    string   `json:"hook"`
	Plugin  string   `json:"plugin,omitempty"`
	Keys    []string `json:"keys"`
	Matcher string   `json:"matcher,omitempty"`
}

// ModStatus is a plugin's pinned status row.
type ModStatus struct {
	Plugin string `json:"plugin"`
	Text   string `json:"text"`
}

// ModPane is an open pane.
type ModPane struct {
	Plugin          string `json:"plugin"`
	ID              string `json:"id"`
	Title           string `json:"title,omitempty"`
	Focus           bool   `json:"focus,omitempty"`
	CloseOnEscape   bool   `json:"close_on_escape,omitempty"`
	HoldToasts      bool   `json:"hold_toasts,omitempty"`
	BackgroundColor string `json:"background_color,omitempty"`
	Rows            int    `json:"rows,omitempty"`
	Columns         int    `json:"columns,omitempty"`
	Placement       string `json:"placement,omitempty"`
	Asked           bool   `json:"asked,omitempty"`
	IsPlaced        bool   `json:"is_placed"`
	IsShown         bool   `json:"is_shown"`
	IsFocused       bool   `json:"is_focused"`
}

// ModPlaced is a row placed at the transcript's end.
type ModPlaced struct {
	SessionID string `json:"session_id,omitempty"`
	Plugin    string `json:"plugin"`
	ID        string `json:"id"`
	RequestID string `json:"request_id"`
}

// ModToast is a $.ui.toast line. Remove: take Key's line down.
type ModToast struct {
	SessionID string `json:"session_id,omitempty"`
	Plugin    string `json:"plugin"`
	Text      string `json:"text,omitempty"`
	Remove    bool   `json:"remove,omitempty"`
	Place     string `json:"place,omitempty"`
	Key       string `json:"key,omitempty"`
	Priority  string `json:"priority,omitempty"`
	TimeoutMS int    `json:"timeout_ms"`
}

// ModsList is the result of mods.list and the payload of mods.changed.
type ModsList struct {
	SessionID    string          `json:"session_id"`
	Loaded       bool            `json:"loaded"`
	Mods         []ModInfo       `json:"mods"`
	Sites        []ModSite       `json:"sites"`
	Keys         []ModKey        `json:"keys"`
	PromptEvents []string        `json:"prompt_events"`
	Statuses     []ModStatus     `json:"statuses"`
	Panes        []ModPane       `json:"panes"`
	Placed       []ModPlaced     `json:"placed"`
	Bar          []ModToast      `json:"bar"`
	Theme        json.RawMessage `json:"theme,omitempty"`
	// Builtins: the built-in plugins with their switches, in the order
	// of /plugin's Built-in tab (FeatureModsBuiltins; mods.list only).
	Builtins []ModBuiltin `json:"builtins,omitempty"`
}

// ModBuiltin is a built-in plugin (cc-plugin-<x>@builtin). Switch it
// with plugin.enable / plugin.disable and its id.
type ModBuiltin struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Group       string           `json:"group"`
	Parts       []ModBuiltinPart `json:"parts,omitempty"`
	Enabled     bool             `json:"enabled"`
}

// ModBuiltinPart is a row under a built-in plugin (kind MCP, skill or
// command).
type ModBuiltinPart struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// ModsInvalidate says a drawing is stale: every field given narrows it
// (none: every drawing of the session).
type ModsInvalidate struct {
	SessionID string `json:"session_id"`
	Plugin    string `json:"plugin,omitempty"`
	Component string `json:"component,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// ModsNotice is a mods.notice or mods.log row: `∷ <plugin>: <text>`.
type ModsNotice struct {
	SessionID string `json:"session_id"`
	Plugin    string `json:"plugin"`
	Text      string `json:"text"`
}

// ModsStatusEvent is mods.status: Text empty and Remove true clears the
// plugin's row.
type ModsStatusEvent struct {
	SessionID string `json:"session_id"`
	Plugin    string `json:"plugin"`
	Text      string `json:"text,omitempty"`
	Remove    bool   `json:"remove,omitempty"`
}

// ModsPaneEvent is mods.pane: Op "open" (or a retitle of an open id),
// "close", or "state" (a client reported what it seated).
type ModsPaneEvent struct {
	SessionID string  `json:"session_id"`
	Op        string  `json:"op"`
	Pane      ModPane `json:"pane"`
}

// ModsClientCall asks a controller to act. Kinds: prompt.fill,
// prompt.read, prompt.paint, prompt.suggest, ui.copy, ui.selection,
// ui.scroll, ui.focus, ui.view, ui.notify, ui.blit. Args is the call's
// e as the hooks left it.
type ModsClientCall struct {
	SessionID string          `json:"session_id"`
	CallID    string          `json:"call_id"`
	Plugin    string          `json:"plugin"`
	Kind      string          `json:"kind"`
	Args      json.RawMessage `json:"args"`
}

// ModsClientModule carries a Client surface module's bundled code.
type ModsClientModule struct {
	SessionID  string `json:"session_id"`
	Plugin     string `json:"plugin"`
	Module     string `json:"module"`
	CodeDigest string `json:"code_digest"`
	Code       string `json:"code"`
}

// ModsHotReloadQuestion asks whether to turn on the mods Claude writes.
// InTurn: the write was made inside a turn ("They'll load when this
// turn ends." rather than "They'll load now").
type ModsHotReloadQuestion struct {
	SessionID  string `json:"session_id"`
	QuestionID string `json:"question_id"`
	Dir        string `json:"dir,omitempty"`
	InTurn     bool   `json:"in_turn,omitempty"`
}

// Answers to the hot-reload question.
const (
	ModsHotReloadOn     = "on"
	ModsHotReloadNotNow = "not_now"
)

// ModsHotReloadAnswered closes the question on every client.
type ModsHotReloadAnswered struct {
	SessionID  string `json:"session_id"`
	QuestionID string `json:"question_id"`
	Answer     string `json:"answer"`
}

// ModViewport is the drawing's size: e.viewport.
type ModViewport struct {
	Columns      int  `json:"columns"`
	Rows         int  `json:"rows"`
	IsFullscreen bool `json:"isFullscreen"`
}

// ModsRenderParams asks for one site's drawing.
type ModsRenderParams struct {
	SessionID string `json:"session_id"`
	// Component is the render site ("AbovePrompt", "Pane", "ToolUse", ...).
	Component string `json:"component"`
	// Surface defaults to "terminal".
	Surface   string `json:"surface,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	// Plugin: the plugin whose instance it is (a pane's, a band row's,
	// a placed row's); empty for the engine's own sites.
	Plugin   string       `json:"plugin,omitempty"`
	Props    any          `json:"props,omitempty"`
	Viewport *ModViewport `json:"viewport,omitempty"`
	// Fresh skips the cache.
	Fresh bool `json:"fresh,omitempty"`
}

// ModsRenderResult is a site's drawing. Engine: draw your own.
type ModsRenderResult struct {
	Engine  bool                       `json:"engine,omitempty"`
	Tree    *ModElement                `json:"tree,omitempty"`
	Refs    map[string]json.RawMessage `json:"refs,omitempty"`
	Version int64                      `json:"version"`
	Cached  bool                       `json:"cached,omitempty"`
}

// ModElement is one node of a drawing: an element {type, props,
// children}, a string child (Type "#text", Text), or an engine node
// (Type "engine", Ref: the engine draws its own there, with Refs[ref]
// props when given).
type ModElement struct {
	Type     string         `json:"type"`
	Props    map[string]any `json:"props,omitempty"`
	Children []ModElement   `json:"children,omitempty"`
	// Plugin is whose hook drew an element a person acts on.
	Plugin string `json:"plugin,omitempty"`
	Ref    *int   `json:"ref,omitempty"`
	Text   string `json:"-"`
}

// TextNode is the Type of a string child.
const TextNode = "#text"

// UnmarshalJSON reads an element or a string child.
func (e *ModElement) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		*e = ModElement{Type: TextNode}
		return json.Unmarshal(b, &e.Text)
	}
	type plain ModElement
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*e = ModElement(p)
	return nil
}

// MarshalJSON writes a string child as a string.
func (e ModElement) MarshalJSON() ([]byte, error) {
	if e.Type == TextNode {
		return json.Marshal(e.Text)
	}
	type plain ModElement
	return json.Marshal(plain(e))
}

// Key is the element's props.key, when a string.
func (e *ModElement) Key() string {
	if s, ok := e.Props["key"].(string); ok {
		return s
	}
	return ""
}

// Kinds of mods.ui_event.
const (
	ModsUIPress   = "press"
	ModsUIInput   = "input"
	ModsUISelect  = "select"
	ModsUIFocus   = "focus"
	ModsUIScroll  = "scroll"
	ModsUIKey     = "key"
	ModsUIMessage = "message"
	ModsUIFault   = "fault"
	// ModsUITip raises ui.tip (Event: {candidates: [{id, text, label?}]});
	// Result is {id, text?, label?} or null for no tip.
	ModsUITip = "tip"
	// ModsUIClose: the person closed the pane RequestID.
	ModsUIClose = "close"
	// ModsUIPane reports what the client seated for pane RequestID
	// (IsPlaced, IsShown, IsFocused).
	ModsUIPane = "pane"
)

// ModsUIEventParams is a person's act on a drawing, or a key, raised as
// ui.<kind>. Fields per kind are in docs/protocol/mods.md.
type ModsUIEventParams struct {
	SessionID string `json:"session_id"`
	Kind      string `json:"kind"`
	Surface   string `json:"surface,omitempty"`
	Plugin    string `json:"plugin,omitempty"`
	Component string `json:"component"`
	RequestID string `json:"request_id,omitempty"`
	Element   string `json:"element,omitempty"`
	// InputKind is "change" or "submit" (input).
	InputKind string `json:"input_kind,omitempty"`
	// Value is the typed text (input) or the option (select).
	Value *string `json:"value,omitempty"`
	// Link is the pressed Markdown link {href, text?}.
	Link any `json:"link,omitempty"`
	// Origin is "person" or "plugin" (focus, scroll).
	Origin string `json:"origin,omitempty"`
	// Scroll: the window's offset, the move, and the rows.
	Offset      *int   `json:"offset,omitempty"`
	By          *int   `json:"by,omitempty"`
	BodyRows    *int   `json:"body_rows,omitempty"`
	ContentRows *int   `json:"content_rows,omitempty"`
	Pointer     *bool  `json:"pointer,omitempty"`
	Key         string `json:"key,omitempty"`
	Action      string `json:"action,omitempty"`
	// Event carries the ClientKeyEvent fields (key) and the message or
	// fault fields (module, data, phase, reason) as given.
	Event json.RawMessage `json:"event,omitempty"`
	// Pane state (kind "pane").
	IsPlaced  *bool `json:"is_placed,omitempty"`
	IsShown   *bool `json:"is_shown,omitempty"`
	IsFocused *bool `json:"is_focused,omitempty"`
}

// ModsUIEventResult is what the chain settled on.
type ModsUIEventResult struct {
	Result json.RawMessage `json:"result,omitempty"`
	// Deny: a hook refused (focus and scroll do not move; an input's
	// handler did not run).
	Deny string `json:"deny,omitempty"`
	// Taken (key): a hook took the key; do not handle it. Action: the
	// action the hooks rewrote the key to.
	Taken  bool   `json:"taken,omitempty"`
	Action string `json:"action,omitempty"`
}

// ModsTestResult is the result of mods.test.
type ModsTestResult struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
}

// ModsList lists a session's mods, the hooked sites, keys and prompt
// events, and the standing rows.
func (c *Client) ModsList(ctx context.Context, sessionID string) (*ModsList, error) {
	var out ModsList
	if err := c.Do(ctx, "mods.list", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ModsReload reloads one mod (name) or every mod (name "").
func (c *Client) ModsReload(ctx context.Context, sessionID, name string) (*ModsList, error) {
	p := map[string]any{"session_id": sessionID}
	if name != "" {
		p["name"] = name
	}
	var out ModsList
	if err := c.Do(ctx, "mods.reload", p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ModsRender asks for a site's drawing.
func (c *Client) ModsRender(ctx context.Context, p ModsRenderParams) (*ModsRenderResult, error) {
	var out ModsRenderResult
	if err := c.Do(ctx, "mods.render", p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ModsUIEvent raises a person's act on a drawing.
func (c *Client) ModsUIEvent(ctx context.Context, p ModsUIEventParams) (*ModsUIEventResult, error) {
	var out ModsUIEventResult
	if err := c.Do(ctx, "mods.ui_event", p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ModsPromptEvent raises prompt.edit, prompt.change or
// prompt.autocomplete (kind "edit", "change", "autocomplete") with e,
// and answers the event's result.
func (c *Client) ModsPromptEvent(ctx context.Context, sessionID, kind string, e any) (json.RawMessage, error) {
	var out struct {
		Result json.RawMessage `json:"result"`
	}
	if err := c.Do(ctx, "mods.prompt_event", map[string]any{"session_id": sessionID, "kind": kind, "event": e}, &out); err != nil {
		return nil, err
	}
	return out.Result, nil
}

// ModsReply answers a mods.client_call with a value, or an error text
// when errText is not empty.
func (c *Client) ModsReply(ctx context.Context, sessionID, callID string, value any, errText string) error {
	p := map[string]any{"session_id": sessionID, "call_id": callID}
	if errText != "" {
		p["error"] = errText
	} else {
		p["value"] = value
	}
	return c.Do(ctx, "mods.reply", p, nil)
}

// ModsHotReloadAnswer answers the hot-reload question: ModsHotReloadOn
// or ModsHotReloadNotNow.
func (c *Client) ModsHotReloadAnswer(ctx context.Context, sessionID, questionID, answer string) error {
	if answer != ModsHotReloadOn && answer != ModsHotReloadNotNow {
		return errors.New("mods.hot_reload_answer: answer is on or not_now")
	}
	return c.Do(ctx, "mods.hot_reload_answer", map[string]any{"session_id": sessionID, "question_id": questionID, "answer": answer}, nil)
}

// ModsTest runs a plugin folder's tests (sxh plugin test).
func (c *Client) ModsTest(ctx context.Context, path string) (*ModsTestResult, error) {
	var out ModsTestResult
	if err := c.Do(ctx, "mods.test", map[string]any{"path": path}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
