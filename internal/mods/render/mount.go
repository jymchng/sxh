package render

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// $.ui.mount for claude-code/testing: a test draws a component through
// the plugins on the surface it names and acts on the drawing by key.

// mount is one drawing a test mounted.
type mount struct {
	params  RenderParams
	plugin  string
	drawing *Drawing
	result  *dto.ModsRenderResult
	keeps   bool
}

func init() {
	host.RegisterTestHelper("ui.mount", mountHelper)
	host.RegisterTestHelper("ui.mount.drawn", func(ctx context.Context, h *host.Host, a host.Value) (host.Value, error) {
		m, err := For(h).mountOf(a)
		if err != nil {
			return nil, err
		}
		return m.tree(), nil
	})
	host.RegisterTestHelper("ui.mount.keepsBeneath", func(ctx context.Context, h *host.Host, a host.Value) (host.Value, error) {
		m, err := For(h).mountOf(a)
		if err != nil {
			return nil, err
		}
		return m.keeps, nil
	})
	host.RegisterTestHelper("ui.mount.unmount", func(ctx context.Context, h *host.Host, a host.Value) (host.Value, error) {
		s := For(h)
		id, _ := str(field(a, "id"))
		s.mu.Lock()
		if m := s.mounts[id]; m != nil {
			m.drawing.Release()
			delete(s.mounts, id)
		}
		s.mu.Unlock()
		return jsrt.Undefined{}, nil
	})
	for _, kind := range []string{"press", "input", "select"} {
		kind := kind
		host.RegisterTestHelper("ui.mount."+kind, func(ctx context.Context, h *host.Host, a host.Value) (host.Value, error) {
			s := For(h)
			m, err := s.mountOf(a)
			if err != nil {
				return nil, err
			}
			return s.mountAct(ctx, h, []*mount{m}, kind, a)
		})
		host.RegisterTestHelper("ui."+kind, func(ctx context.Context, h *host.Host, a host.Value) (host.Value, error) {
			s := For(h)
			s.mu.Lock()
			var ms []*mount
			for _, m := range s.mounts {
				ms = append(ms, m)
			}
			s.mu.Unlock()
			return s.mountAct(ctx, h, ms, kind, a)
		})
	}
}

func mountHelper(ctx context.Context, h *host.Host, a host.Value) (host.Value, error) {
	surface, _ := str(field(a, "surface"))
	known := false
	for _, x := range Surfaces {
		known = known || x == surface
	}
	if !known {
		return nil, errors.New("$.ui.mount: name the surface that draws (terminal, desktop, vscode or mobile)")
	}
	comp, _ := str(field(a, "component"))
	if comp == "" {
		return nil, errors.New("$.ui.mount: name the component (Pane, AbovePrompt, ...)")
	}
	plugin, _ := str(field(a, "plugin"))
	p := RenderParams{Surface: surface, Component: comp, Plugin: plugin, Props: field(a, "props")}
	if r, ok := str(field(a, "requestId")); ok {
		p.RequestID = r
	}
	if v := field(a, "viewport"); v != nil {
		if _, u := v.(jsrt.Undefined); !u {
			p.Viewport = v
		}
	}
	if _, u := p.Props.(jsrt.Undefined); u || p.Props == nil {
		p.Props = jsrt.NewObject()
	}
	s := For(h)
	m := &mount{params: p, plugin: plugin}
	if err := s.redraw(ctx, h, m); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.mountSeq++
	id := "mount" + strconv.FormatInt(s.mountSeq, 10)
	s.mounts[id] = m
	s.mu.Unlock()
	return id, nil
}

func (s *Session) redraw(ctx context.Context, h *host.Host, m *mount) error {
	d, res, keeps, _, err := s.draw(ctx, h, m.params)
	if err != nil {
		return fmt.Errorf("$.ui.mount: %v", err)
	}
	m.drawing.Release()
	m.drawing, m.result, m.keeps = d, res, keeps
	return nil
}

func (m *mount) tree() host.Value {
	if m.result == nil || m.result.Engine || m.result.Tree == nil {
		return jsrt.NewObject("type", "engine", "ref", float64(1))
	}
	b, _ := jsonMarshal(m.result.Tree)
	v, _ := jsrt.FromJSON(b)
	return v
}

func (s *Session) mountOf(a host.Value) (*mount, error) {
	id, _ := str(field(a, "id"))
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mounts[id]
	if m == nil {
		return nil, errors.New("$.ui.mount: the drawing was unmounted")
	}
	return m, nil
}

// mountAct presses, types into or picks from an element of a mounted
// drawing, then draws the mounts again.
func (s *Session) mountAct(ctx context.Context, h *host.Host, ms []*mount, kind string, a host.Value) (host.Value, error) {
	key, _ := str(field(a, "key"))
	plugin, _ := str(field(a, "plugin"))
	surface, _ := str(field(a, "surface"))
	reqID, _ := str(field(a, "requestId"))
	want := map[string]string{"press": "Button", "input": "Input", "select": "Select"}[kind]
	type hit struct {
		m  *mount
		hd *Handler
	}
	var hits []hit
	for _, m := range ms {
		if m.drawing == nil || (surface != "" && m.params.Surface != surface) || (reqID != "" && m.params.RequestID != reqID) {
			continue
		}
		pl := plugin
		if pl == "" {
			pl = m.plugin
		}
		for _, hd := range m.drawing.Handlers {
			if hd.Key != key || (pl != "" && hd.Plugin != pl) {
				continue
			}
			if hd.Type == want || (kind == "press" && hd.Type == "Markdown") {
				hits = append(hits, hit{m, hd})
			}
		}
	}
	if len(hits) == 0 {
		return nil, fmt.Errorf("$.ui.%s: no %s keyed %q is drawn", kind, want, key)
	}
	if len(hits) > 1 && len(ms) > 1 {
		return nil, fmt.Errorf("$.ui.%s: %q is drawn in several instances; name the requestId or surface", kind, key)
	}
	m, hd := hits[0].m, hits[0].hd
	p := UIEventParams{Kind: kind, Surface: m.params.Surface, Plugin: hd.Plugin, Component: m.params.Component,
		RequestID: m.params.RequestID, Element: key}
	if l := field(a, "link"); l != nil {
		if _, u := l.(jsrt.Undefined); !u {
			p.Link = l
		}
	}
	switch kind {
	case "input":
		t, _ := str(field(a, "text"))
		p.Value = &t
		p.InputKind, _ = str(field(a, "kind"))
	case "select":
		v, _ := str(field(a, "value"))
		p.Value = &v
	}
	reqIDe := p.RequestID
	if reqIDe == "" {
		reqIDe = p.Component
	}
	r, err := s.act(ctx, h, hd, p, reqIDe)
	if err != nil {
		return nil, err
	}
	for _, x := range ms {
		_ = s.redraw(ctx, h, x)
	}
	s.mu.Lock()
	for _, x := range s.mounts {
		inList := false
		for _, y := range ms {
			inList = inList || x == y
		}
		if !inList {
			s.mu.Unlock()
			_ = s.redraw(ctx, h, x)
			s.mu.Lock()
		}
	}
	s.mu.Unlock()
	return r.Result, nil
}
