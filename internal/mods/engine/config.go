package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/nouns"
	"github.com/sxh-io/sxh/internal/mods/render"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/server"
)

// The /config rows are the terminal's (internal/tui/app cmd_config.go):
// it sends them with config.rows when a session starts and when the
// menu opens; config.describe shapes them there; config.check is
// config.set for a change made in the menu. A plugin's $.config.list
// reads the rows last sent; its $.config.set writes a row whose key
// lives in a settings file the daemon writes (user or local).

// Protocol methods and the feature that advertises them
// (docs/protocol/mods.md, area 2).
const (
	MethodConfigRows  = "config.rows"
	MethodConfigCheck = "config.check"
	FeatureModsConfig = "mods_config"
	// FeatureModsCommandRun: commands.list command_run_hooked and
	// commands.render {builtin}.
	FeatureModsCommandRun = "mods_command_run"
)

func init() {
	s, _ := host.Spec("config.set")
	s.Pinned = []string{"key", "previous", "provider", "origin"}
	host.RegisterEvent(s)
	server.RegisterRoutes("mods-config", configRoutes)
	server.RegisterFeatures(FeatureModsConfig, FeatureModsCommandRun)
}

// ConfigRowWire is a row as the terminal sends it.
type ConfigRowWire struct {
	Key         string          `json:"key"`
	Label       string          `json:"label"`
	Description string          `json:"description,omitempty"`
	Kind        string          `json:"kind"` // boolean, choice, text, number
	Options     []string        `json:"options,omitempty"`
	Value       json.RawMessage `json:"value"`
	IsLocked    bool            `json:"is_locked,omitempty"`
	// Scope and Setting: the settings file ("user", "local") and key a
	// value is written to; "" when the terminal writes the row itself.
	Scope   string `json:"scope,omitempty"`
	Setting string `json:"setting,omitempty"`
}

var (
	rowsMu sync.Mutex
	rows   = map[string][]ConfigRowWire{} // session -> rows
)

func rowValue(r ConfigRowWire) host.Value {
	o := jsrt.NewObject("key", r.Key, "label", r.Label)
	if r.Description != "" {
		o.Set("description", r.Description)
	}
	o.Set("kind", r.Kind)
	var v host.Value
	if len(r.Value) > 0 {
		v, _ = jsrt.FromJSON(r.Value)
	}
	o.Set("value", v)
	if len(r.Options) > 0 {
		opts := make([]any, len(r.Options))
		for i, x := range r.Options {
			opts[i] = x
		}
		o.Set("options", opts)
	}
	o.Set("provider", host.EngineOrigin.Value())
	o.Set("isLocked", r.IsLocked)
	return o
}

func sessionRows(sessionID string) []ConfigRowWire {
	rowsMu.Lock()
	defer rowsMu.Unlock()
	return rows[rootOf(sessionID)]
}

// rootOf is a subagent's root session (the terminal sends the root's rows).
func rootOf(sessionID string) string {
	if r, ok := roots.Load(sessionID); ok {
		return r.(string)
	}
	return sessionID
}

func (g *engine) ConfigRows(_ context.Context, sessionID string) ([]host.Value, error) {
	list := sessionRows(sessionID)
	out := make([]host.Value, 0, len(list))
	for _, r := range list {
		out = append(out, rowValue(r))
	}
	return out, nil
}

// SetConfig writes a row's value for a plugin's $.config.set: a plain
// settings key here, a row the terminal writes by the attached client
// (mods.client_call "config.set"), as if the person changed it there.
func (g *engine) SetConfig(ctx context.Context, sessionID, plugin, key string, value host.Value) error {
	var row *ConfigRowWire
	for _, r := range sessionRows(sessionID) {
		if r.Key == key {
			r := r
			row = &r
		}
	}
	if row == nil {
		return fmt.Errorf("no /config row has the key %q", key)
	}
	b, err := jsrt.ToJSON(value)
	if err != nil {
		return err
	}
	if row.Setting == "" || row.Scope == "" {
		h, _ := hostFor(ctx, sessionID)
		if h == nil {
			return &host.Refusal{Reason: "no client draws this session's /config"}
		}
		r, err := render.For(h).ClientCall(ctx, plugin, "config.set", jsrt.NewObject("key", key, "value", value), true)
		if errors.Is(err, render.ErrNoSurface) {
			return &host.Refusal{Reason: "no client draws this session's /config"}
		}
		if err != nil {
			return err
		}
		if d := jsrt.StringField(r, "deny"); d != "" {
			return &host.Refusal{Reason: d}
		}
	} else if s, err := g.services(ctx, sessionID); err != nil {
		return err
	} else if _, _, err := s.SettingsUpdate(ctx, application.SettingsUpdateRequest{SessionID: sessionID, Scope: row.Scope, Key: row.Setting, Op: "set", Value: b, By: "plugin"}); err != nil {
		return err
	}
	rowsMu.Lock()
	for i, r := range rows[rootOf(sessionID)] {
		if r.Key == key {
			rows[rootOf(sessionID)][i].Value = b
		}
	}
	rowsMu.Unlock()
	return nil
}

// DescribedRow is config.rows' answer for one row.
type DescribedRow struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Hidden      bool   `json:"hidden,omitempty"`
}

// ConfigRowsResult answers config.rows.
type ConfigRowsResult struct {
	Rows []DescribedRow `json:"rows"`
	// SetHooked: a mod hooks config.set, so a change in the menu asks
	// config.check first.
	SetHooked bool `json:"set_hooked,omitempty"`
}

// DescribeConfigRows stores a session's rows and runs config.describe.
func DescribeConfigRows(ctx context.Context, sessionID string, list []ConfigRowWire) ConfigRowsResult {
	rowsMu.Lock()
	rows[sessionID] = list
	rowsMu.Unlock()
	out := ConfigRowsResult{Rows: make([]DescribedRow, 0, len(list))}
	h, _ := hostFor(ctx, sessionID)
	for _, r := range list {
		out.Rows = append(out.Rows, DescribedRow{Key: r.Key, Label: r.Label, Description: r.Description})
	}
	if h == nil {
		return out
	}
	out.SetHooked = h.Hooked("config.set")
	if !h.Hooked("config.describe") {
		return out
	}
	vals := make([]host.Value, len(list))
	for i, r := range list {
		vals[i] = rowValue(r)
	}
	kept := map[string]host.Value{}
	for _, v := range nouns.DescribeRows(vals, func(ev host.Event) (host.Value, error) { return h.Dispatch(ctx, ev) }) {
		kept[jsrt.StringField(v, "key")] = v
	}
	for i, r := range out.Rows {
		v, ok := kept[r.Key]
		if !ok {
			out.Rows[i].Hidden = true
			continue
		}
		out.Rows[i].Label = jsrt.StringField(v, "label")
		if d, ok := field(v, "description").(string); ok {
			out.Rows[i].Description = d
		}
	}
	return out
}

// CheckConfig raises config.set for a change made in the menu; core
// lets it through (the terminal writes it). It answers the value to
// write, or the refusal.
func CheckConfig(ctx context.Context, sessionID, key string, value json.RawMessage) (json.RawMessage, string, error) {
	h, _ := hostFor(ctx, sessionID)
	var row *ConfigRowWire
	for _, r := range sessionRows(sessionID) {
		if r.Key == key {
			r := r
			row = &r
		}
	}
	if h == nil || row == nil || !h.Hooked("config.set") {
		return value, "", nil
	}
	v, _ := jsrt.FromJSON(value)
	r, err := nouns.SetRow(ctx, sessionID, rowValue(*row), v, jsrt.NewObject("kind", "composer"), func(ev host.Event) (host.Value, error) {
		ev.Core = func(_ context.Context, e host.Value) (host.Value, error) {
			x, _ := jsrt.Field(e, "value")
			return jsrt.NewObject("value", x), nil
		}
		return h.Dispatch(ctx, ev)
	})
	if err != nil {
		return nil, "", err
	}
	if d, ok := jsrt.Field(r, "deny"); ok {
		return nil, fmt.Sprint(d), nil
	}
	x, _ := jsrt.Field(r, "value")
	b, err := jsrt.ToJSON(x)
	return b, "", err
}

func configRoutes(s *server.Server) []server.RouteSpec {
	ctl := attachment.Controller
	return []server.RouteSpec{
		{Method: MethodConfigRows, Role: ctl, Session: server.SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string          `json:"session_id"`
				Rows      []ConfigRowWire `json:"rows"`
			}
			if err := server.DecodeParams(params, &p); err != nil {
				return nil, err
			}
			return DescribeConfigRows(ctx, p.SessionID, p.Rows), nil
		}},
		{Method: MethodConfigCheck, Role: ctl, Session: server.SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string          `json:"session_id"`
				Key       string          `json:"key"`
				Value     json.RawMessage `json:"value"`
			}
			if err := server.DecodeParams(params, &p); err != nil {
				return nil, err
			}
			v, deny, err := CheckConfig(ctx, p.SessionID, p.Key, p.Value)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			if deny != "" {
				return map[string]any{"deny": deny}, nil
			}
			return map[string]any{"value": v}, nil
		}},
	}
}
