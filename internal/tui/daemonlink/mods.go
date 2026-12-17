package daemonlink

// Mods (mods area 5): the TUI's calls of the mods protocol (sxh-plan
// §3, docs/protocol/mods.md). The daemon runs the hooks; the TUI asks it
// to draw hooked sites, reports presses, inputs and keys, and answers
// the daemon's client calls (prompt.fill, ui.copy, ...).

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tui/mods"
)

// Mods gates: hooks modules load (mods), the TUI may ask for render
// sites (mods_render), Client modules (mods_client).
const (
	GateMods       Gate = "mods"
	GateModsRender Gate = "mods_render"
	GateModsClient Gate = "mods_client"
)

func init() {
	RegisterGate(GateMods, []string{"mods.list"})
	RegisterGate(GateModsRender, []string{"mods.render"})
	RegisterGate(GateModsClient, []string{"mods.reply"})
}

// ModsViewport is e.viewport of a render: the room the site's surface
// has, absent until measured.
type ModsViewport struct {
	Columns      int  `json:"columns"`
	Rows         int  `json:"rows"`
	IsFullscreen bool `json:"isFullscreen"`
}

// ModsRenderRequest is mods.render's parameters.
type ModsRenderRequest struct {
	SessionID string        `json:"session_id"`
	Surface   string        `json:"surface"` // "terminal"
	Component string        `json:"component"`
	RequestID string        `json:"request_id,omitempty"`
	Plugin    string        `json:"plugin,omitempty"`
	Props     any           `json:"props"`
	Viewport  *ModsViewport `json:"viewport,omitempty"`
	// Fresh skips the daemon's cache.
	Fresh bool `json:"fresh,omitempty"`
}

// ModsUIEvent is mods.ui_event's parameters (docs/protocol/mods.md):
// kind press, input, select, focus, scroll, key, message, fault, tip,
// offer, close or pane.
type ModsUIEvent struct {
	SessionID string  `json:"session_id"`
	Kind      string  `json:"kind"`
	Surface   string  `json:"surface,omitempty"`
	Plugin    string  `json:"plugin,omitempty"`
	Component string  `json:"component"`
	RequestID string  `json:"request_id,omitempty"`
	Element   string  `json:"element,omitempty"`
	InputKind string  `json:"input_kind,omitempty"` // change, submit
	Value     *string `json:"value,omitempty"`
	Origin    string  `json:"origin,omitempty"` // person, plugin, autoFocus
	// Scroll.
	Offset      *int  `json:"offset,omitempty"`
	By          *int  `json:"by,omitempty"`
	BodyRows    *int  `json:"body_rows,omitempty"`
	ContentRows *int  `json:"content_rows,omitempty"`
	Pointer     *bool `json:"pointer,omitempty"`
	// Key: the key's name, its action, and the rest of the
	// ClientKeyEvent in Event. Message and fault carry {module, data} or
	// {module, phase, reason} in Event.
	Key    string          `json:"key,omitempty"`
	Action string          `json:"action,omitempty"`
	Event  json.RawMessage `json:"event,omitempty"`
	// Pane state (kind "pane"): what the client seated.
	IsPlaced  *bool `json:"is_placed,omitempty"`
	IsShown   *bool `json:"is_shown,omitempty"`
	IsFocused *bool `json:"is_focused,omitempty"`
}

// ModsUIResult is mods.ui_event's answer. For key: Taken (a hook
// answered: the key stops), or Action (the key's action rewritten);
// Deny: a focus or scroll a hook refused.
type ModsUIResult struct {
	Result json.RawMessage `json:"result,omitempty"`
	Deny   string          `json:"deny,omitempty"`
	Taken  bool            `json:"taken,omitempty"`
	Action string          `json:"action,omitempty"`
}

// BoolPtr is a *bool for an optional field.
func BoolPtr(b bool) *bool { return &b }

// StrPtr is a *string for an optional field.
func StrPtr(s string) *string { return &s }

// IntPtr is a *int for an optional field.
func IntPtr(n int) *int { return &n }

// ModsList reads the session's mods and what they hook.
func ModsList(ctx context.Context, l Link, sessionID string) (mods.Changed, error) {
	var out mods.Changed
	err := l.Call(ctx, "mods.list", map[string]any{"session_id": sessionID}, &out)
	return out, err
}

// ModsRender runs the ui.render chain of one site.
func ModsRender(ctx context.Context, l Link, req ModsRenderRequest) (mods.RenderAnswer, error) {
	if req.Surface == "" {
		req.Surface = "terminal"
	}
	var out mods.RenderAnswer
	err := l.Call(ctx, "mods.render", req, &out)
	return out, err
}

// ModsSendUIEvent raises a ui.* event.
func ModsSendUIEvent(ctx context.Context, l Link, ev ModsUIEvent) (ModsUIResult, error) {
	var out ModsUIResult
	err := l.Call(ctx, "mods.ui_event", ev, &out)
	return out, err
}

// ModsPromptEvent raises a hooked prompt-box event (prompt.edit,
// prompt.change, prompt.autocomplete); the answer is the event's result.
func ModsPromptEvent(ctx context.Context, l Link, sessionID, kind string, e any) (json.RawMessage, error) {
	var out json.RawMessage
	err := l.Call(ctx, "mods.prompt_event", map[string]any{"session_id": sessionID, "kind": kind, "event": e}, &out)
	return out, err
}

// ModsReply answers a mods.client_call: value, or the error's text.
func ModsReply(ctx context.Context, l Link, sessionID, callID string, value any, errText string) error {
	p := map[string]any{"session_id": sessionID, "call_id": callID}
	if errText != "" {
		p["error"] = errText
	} else {
		p["value"] = value
	}
	return l.Call(ctx, "mods.reply", p, nil)
}

// ModsHotReloadAnswer answers "Turn on the mods Claude writes in this
// session?": "on" or "not_now".
func ModsHotReloadAnswer(ctx context.Context, l Link, sessionID, questionID, answer string) error {
	return l.Call(ctx, "mods.hot_reload_answer", map[string]any{"session_id": sessionID, "question_id": questionID, "answer": answer}, nil)
}

// ModsClientCall is a mods.client_call event: the daemon asks this
// client to act on its own screen.
type ModsClientCall struct {
	SessionID string          `json:"session_id"`
	CallID    string          `json:"call_id"`
	Kind      string          `json:"kind"`
	Plugin    string          `json:"plugin,omitempty"`
	Args      json.RawMessage `json:"args,omitempty"`
}

// ModsClientModule is a mods.client_module event: the bundled JS of a
// Client surface module.
type ModsClientModule struct {
	SessionID  string `json:"session_id"`
	Plugin     string `json:"plugin"`
	Module     string `json:"module"`
	CodeDigest string `json:"code_digest,omitempty"`
	Code       string `json:"code"`
}

// ModsInvalidate is a mods.invalidate event.
type ModsInvalidate struct {
	SessionID string `json:"session_id"`
	Plugin    string `json:"plugin,omitempty"`
	Component string `json:"component,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// ModsNotice is a mods.notice or mods.log event (and the content of a
// mod_notice history item): the dim `∷ <plugin>: <text>` row.
type ModsNotice struct {
	SessionID string `json:"session_id,omitempty"`
	Plugin    string `json:"plugin"`
	Text      string `json:"text"`
}

// ModsPlaced is a mods.placed event (and a mod_placed item): a row a
// plugin placed in the transcript.
type ModsPlaced struct {
	SessionID string `json:"session_id,omitempty"`
	Plugin    string `json:"plugin"`
	ID        string `json:"id"`
	RequestID string `json:"request_id"`
}

// ModsHotReloadQuestion is mods.hot_reload_question: ask whether to turn
// on the mods Claude writes. InTurn: the write came during a turn
// ("They'll load when this turn ends.").
type ModsHotReloadQuestion struct {
	SessionID  string `json:"session_id"`
	QuestionID string `json:"question_id"`
	Dir        string `json:"dir,omitempty"`
	InTurn     bool   `json:"in_turn,omitempty"`
}

// ModsHotReloadAnswered is mods.hot_reload_answered: some client
// answered (the question closes everywhere).
type ModsHotReloadAnswered struct {
	SessionID  string `json:"session_id"`
	QuestionID string `json:"question_id"`
	Answer     string `json:"answer"`
}
