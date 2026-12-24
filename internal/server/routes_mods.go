package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	_ "github.com/sxh-io/sxh/internal/mods/nouns" // $.ui, $.theme, $.audio
	"github.com/sxh-io/sxh/internal/mods/render"
	"github.com/sxh-io/sxh/internal/mods/testkit"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Mods: the protocol of hooks modules (docs/protocol/mods.md).
func init() {
	RegisterRoutes("mods", modsRoutes)
	RegisterFeatures("mods", "mods_render", "mods_client", "mods_guard", "mods_builtins")
}

// modsSession finds a session's UI record: its own mod host, or the
// root's when the session is a subagent's (one host per root session).
func modsSession(ctx context.Context, s *Server, id string) (*render.Session, *jsonrpc.Error) {
	if id == "" {
		return nil, jsonrpc.InvalidParams("session_id is required")
	}
	if ms := render.Get(id); ms != nil {
		return ms, nil
	}
	if app := s.App(); app != nil {
		sess, err := app.SessionGet(ctx, id)
		if err != nil {
			return nil, appErr(err)
		}
		if sess.ParentSessionID != "" {
			if ms := render.Get(sess.ParentSessionID); ms != nil {
				return ms, nil
			}
		}
	}
	return nil, nil
}

// modsBuiltins is mods.list's builtins: the built-in plugins with the
// switches of the session's settings.
func modsBuiltins(ctx context.Context, s *Server, sessionID string) []dto.ModBuiltin {
	app := s.App()
	if app == nil {
		return nil
	}
	var out []dto.ModBuiltin
	for _, b := range app.ModsBuiltins(ctx, sessionID) {
		mb := dto.ModBuiltin{ID: b.ID, Title: b.Title, Description: b.Description, Group: b.Group, Enabled: b.Enabled}
		for _, part := range b.Parts {
			mb.Parts = append(mb.Parts, dto.ModBuiltinPart{Name: part.Name, Kind: part.Kind})
		}
		out = append(out, mb)
	}
	return out
}

func decodeValue(raw json.RawMessage) host.Value {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	v, err := jsrt.FromJSON(raw)
	if err != nil {
		return nil
	}
	return v
}

func modsRoutes(s *Server) []RouteSpec {
	ctl := attachment.Controller
	emptyList := func(id string) *dto.ModsList {
		return &dto.ModsList{SessionID: id, Mods: []dto.ModInfo{}, Sites: []dto.ModSite{}, Keys: []dto.ModKey{},
			PromptEvents: []string{}, Statuses: []dto.ModStatus{}, Panes: []dto.ModPane{}, Placed: []dto.ModPlaced{}, Bar: []dto.ModToast{}}
	}
	type sessionParams struct {
		SessionID string `json:"session_id"`
	}
	return []RouteSpec{
		{Method: methods.ModsList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p sessionParams
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			ms, rerr := modsSession(ctx, s, p.SessionID)
			if rerr != nil {
				return nil, rerr
			}
			l := emptyList(p.SessionID)
			if ms != nil {
				l = ms.List()
				l.SessionID = p.SessionID
			}
			l.Builtins = modsBuiltins(ctx, s, p.SessionID)
			return l, nil
		}},
		{Method: methods.ModsReload, Role: ctl, Session: SessionParam, Concurrent: true, Timeout: 2 * time.Minute, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Name      string `json:"name"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			ms, rerr := modsSession(ctx, s, p.SessionID)
			if rerr != nil {
				return nil, rerr
			}
			if ms == nil || ms.Host() == nil {
				return emptyList(p.SessionID), nil
			}
			if err := ms.Reload(ctx, p.Name); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			return ms.List(), nil
		}},
		{Method: methods.ModsRender, Role: ctl, Session: SessionParam, Concurrent: true, Timeout: 2 * time.Minute, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string          `json:"session_id"`
				Component string          `json:"component"`
				Surface   string          `json:"surface"`
				RequestID string          `json:"request_id"`
				Plugin    string          `json:"plugin"`
				Props     json.RawMessage `json:"props"`
				Viewport  json.RawMessage `json:"viewport"`
				Fresh     bool            `json:"fresh"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Component == "" {
				return nil, jsonrpc.InvalidParams("component is required")
			}
			ms, rerr := modsSession(ctx, s, p.SessionID)
			if rerr != nil {
				return nil, rerr
			}
			if ms == nil {
				return &dto.ModsRenderResult{Engine: true}, nil
			}
			r, err := ms.Render(ctx, render.RenderParams{Surface: p.Surface, Component: p.Component, RequestID: p.RequestID,
				Plugin: p.Plugin, Props: decodeValue(p.Props), Viewport: decodeValue(p.Viewport), Fresh: p.Fresh})
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			return r, nil
		}},
		{Method: methods.ModsUIEvent, Role: ctl, Session: SessionParam, Concurrent: true, Timeout: 2 * time.Minute, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID   string          `json:"session_id"`
				Kind        string          `json:"kind"`
				Surface     string          `json:"surface"`
				Plugin      string          `json:"plugin"`
				Component   string          `json:"component"`
				RequestID   string          `json:"request_id"`
				Element     string          `json:"element"`
				InputKind   string          `json:"input_kind"`
				Value       *string         `json:"value"`
				Link        json.RawMessage `json:"link"`
				Origin      string          `json:"origin"`
				Offset      *int            `json:"offset"`
				By          *int            `json:"by"`
				BodyRows    *int            `json:"body_rows"`
				ContentRows *int            `json:"content_rows"`
				Pointer     *bool           `json:"pointer"`
				Key         string          `json:"key"`
				Action      string          `json:"action"`
				Event       json.RawMessage `json:"event"`
				// pane state (kind "pane"): what the client seated.
				IsPlaced  *bool `json:"is_placed"`
				IsShown   *bool `json:"is_shown"`
				IsFocused *bool `json:"is_focused"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			ms, rerr := modsSession(ctx, s, p.SessionID)
			if rerr != nil {
				return nil, rerr
			}
			if ms == nil {
				return nil, jsonrpc.InvalidParams("the session has no mods")
			}
			switch p.Kind {
			case "close":
				// The person closed a pane (its ✕, ctrl+x x, Esc with
				// closeOnEscape): ui.close with origin person.
				if err := ms.PersonClose(ctx, p.RequestID); err != nil {
					return nil, jsonrpc.InvalidParams(err.Error())
				}
				return map[string]any{"result": map[string]any{}}, nil
			case "pane":
				ms.SetPaneState(p.RequestID, p.IsPlaced, p.IsShown, p.IsFocused)
				return map[string]any{"result": map[string]any{}}, nil
			}
			r, err := ms.UIEvent(ctx, render.UIEventParams{Kind: p.Kind, Surface: p.Surface, Plugin: p.Plugin, Component: p.Component,
				RequestID: p.RequestID, Element: p.Element, InputKind: p.InputKind, Value: p.Value, Link: decodeValue(p.Link),
				Origin: p.Origin, Offset: p.Offset, By: p.By, BodyRows: p.BodyRows, Content: p.ContentRows, Pointer: p.Pointer,
				Key: p.Key, Action: p.Action, Event: decodeValue(p.Event)})
			if err != nil {
				if errors.Is(err, render.ErrNotDrawn) {
					return nil, jsonrpc.InvalidParams(err.Error())
				}
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			return wireResult(r), nil
		}},
		{Method: methods.ModsPromptEvent, Role: ctl, Session: SessionParam, Concurrent: true, Timeout: time.Minute, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string          `json:"session_id"`
				Kind      string          `json:"kind"`
				Event     json.RawMessage `json:"event"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			ms, rerr := modsSession(ctx, s, p.SessionID)
			if rerr != nil {
				return nil, rerr
			}
			if ms == nil {
				ms = render.NewSession(p.SessionID, nil, nil, nil)
			}
			v, err := ms.PromptEvent(ctx, p.Kind, decodeValue(p.Event))
			if err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			return map[string]any{"result": plainJSON(v)}, nil
		}},
		{Method: methods.ModsReply, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string          `json:"session_id"`
				CallID    string          `json:"call_id"`
				Value     json.RawMessage `json:"value"`
				Error     string          `json:"error"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			ms, rerr := modsSession(ctx, s, p.SessionID)
			if rerr != nil {
				return nil, rerr
			}
			if ms == nil || !ms.Reply(p.CallID, decodeValue(p.Value), p.Error) {
				return nil, jsonrpc.InvalidParams("no client call waits under call_id " + p.CallID)
			}
			return map[string]any{}, nil
		}},
		{Method: methods.ModsHotReloadAnswer, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID  string `json:"session_id"`
				QuestionID string `json:"question_id"`
				Answer     string `json:"answer"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Answer != render.HotReloadOn && p.Answer != render.HotReloadNotNow {
				return nil, jsonrpc.InvalidParams("answer is on or not_now")
			}
			ms, rerr := modsSession(ctx, s, p.SessionID)
			if rerr != nil {
				return nil, rerr
			}
			if ms == nil || !ms.AnswerHotReload(p.QuestionID, p.Answer) {
				return nil, jsonrpc.InvalidParams("no hot-reload question is open under question_id " + p.QuestionID)
			}
			return map[string]any{}, nil
		}},
		{Method: methods.ModsTest, Transport: ctl, Concurrent: true, Timeout: 10 * time.Minute, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Path string `json:"path"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Path == "" || !filepath.IsAbs(p.Path) {
				return nil, jsonrpc.InvalidParams("path is an absolute plugin folder")
			}
			var out bytes.Buffer
			code := testkit.Run(ctx, p.Path, &out, &out)
			return map[string]any{"exit_code": code, "output": out.String()}, nil
		}},
	}
}

func plainJSON(v host.Value) any {
	b, err := jsrt.ToJSON(v)
	if err != nil {
		return nil
	}
	return json.RawMessage(b)
}

func wireResult(r *render.UIEventResult) map[string]any {
	out := map[string]any{}
	if r.Result != nil {
		out["result"] = plainJSON(r.Result)
	}
	if r.Deny != "" {
		out["deny"] = r.Deny
	}
	if r.Taken {
		out["taken"] = true
	}
	if r.Action != "" {
		out["action"] = r.Action
	}
	return out
}
