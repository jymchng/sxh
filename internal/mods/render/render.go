package render

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

var (
	jsonMarshal   = json.Marshal
	jsonUnmarshal = json.Unmarshal
)

// MaxInstances bounds the drawings a session keeps (one per site
// instance); the least recently drawn go first.
const MaxInstances = 4096

// plugin sites: a plugin's own instances (e.plugin set); with no hook
// drawing they draw nothing.
var pluginSites = map[string]bool{"Pane": true, "AbovePrompt": true, "Placed": true, "BesidePrompt": true, "Underlay": true, "Backdrop": true}

func init() {
	s, _ := host.Spec("ui.render")
	s.ValidateWith = validateHookTree
	host.RegisterEvent(s)
}

// validateHookTree is ui.render's result check: a hook's tree must fit
// its site's table ("returned the wrong shape (a tree Pane refuses:
// Text prop "bogusProp" is not allowed)").
func validateHookTree(e, result host.Value) error {
	surface, _ := str(field(e, "surface"))
	if surface == "" {
		surface = "terminal"
	}
	site, _ := str(field(e, "component"))
	plugin, _ := str(field(e, "plugin"))
	_, err := Validate(surface, site, plugin, result)
	return err
}

// instance is one drawn site instance and its latest drawing.
type instance struct {
	surface, component, plugin, requestID string
	entry                                 *entry
	drawing                               *Drawing
	used                                  time.Time
}

func (in *instance) release() {
	if in.drawing != nil {
		in.drawing.Release()
		in.drawing = nil
	}
}

type entry struct {
	digest   string
	result   *dto.ModsRenderResult
	reads    map[string]bool
	families map[string]bool
	keeps    bool
}

func instanceKey(surface, component, plugin, requestID string) string {
	return surface + "\x00" + component + "\x00" + plugin + "\x00" + requestID
}

// RenderParams asks for one site's drawing (mods.render).
type RenderParams struct {
	Surface   string
	Component string
	RequestID string
	Plugin    string
	Props     host.Value
	Viewport  host.Value
	Fresh     bool
}

var versions struct {
	sync.Mutex
	n int64
}

func nextVersion() int64 {
	versions.Lock()
	defer versions.Unlock()
	versions.n++
	return versions.n
}

// Render runs the ui.render chain for one site (mods.render).
func (s *Session) Render(ctx context.Context, p RenderParams) (*dto.ModsRenderResult, error) {
	if p.Surface == "" {
		p.Surface = "terminal"
	}
	if p.Component == "" {
		return nil, errors.New("component is required")
	}
	h := s.Host()
	if h == nil || !h.Hooked("ui.render") {
		return &dto.ModsRenderResult{Engine: true}, nil
	}
	s.waitResolved(ctx)
	if p.Viewport != nil {
		if c, ok := field(p.Viewport, "columns").(float64); ok && p.Surface == "terminal" {
			s.mu.Lock()
			s.columns = int(c)
			s.mu.Unlock()
		}
	}
	if p.Fresh {
		// A client that asks afresh may have missed the modules shipped.
		s.mu.Lock()
		s.shipped = nil
		s.mu.Unlock()
	}
	key := instanceKey(p.Surface, p.Component, p.Plugin, p.RequestID)
	digest := digestOf(p.Props, p.Viewport)
	s.mu.Lock()
	in := s.instances[key]
	if in != nil && !p.Fresh && in.entry != nil && in.entry.digest == digest {
		in.used = time.Now()
		r := *in.entry.result
		s.mu.Unlock()
		r.Cached = true
		return &r, nil
	}
	gen0, all0 := s.gen, s.allGen
	s.mu.Unlock()
	d, res, keeps, reads, err := s.draw(ctx, h, p)
	if err != nil {
		return nil, err
	}
	res.Version = nextVersion()
	s.mu.Lock()
	in = s.instances[key]
	if in == nil {
		in = &instance{surface: p.Surface, component: p.Component, plugin: p.Plugin, requestID: p.RequestID}
		s.instances[key] = in
		s.evict()
	}
	in.release()
	in.drawing = d
	in.used = time.Now()
	fam := map[string]bool{}
	rd := map[string]bool{}
	for _, r := range reads {
		rd[refKey(r)] = true
		fam[r.Plugin+"."+r.Key] = true
	}
	// A write the drawing may have read landed while it was drawn: the
	// answer goes out (its handlers held) but is not kept, and clients
	// are told to ask again.
	stale := s.staleSince(gen0, all0, key, rd, fam)
	if !stale {
		in.entry = &entry{digest: digest, result: res, reads: rd, families: fam, keeps: keeps}
	} else {
		in.entry = nil
	}
	s.mu.Unlock()
	if stale {
		s.invalidated(p.Plugin, p.Component, p.RequestID)
	}
	return res, nil
}

// evict drops the least recently drawn instances past MaxInstances
// (s.mu held).
func (s *Session) evict() {
	if len(s.instances) <= MaxInstances {
		return
	}
	type kv struct {
		k string
		t time.Time
	}
	var all []kv
	for k, in := range s.instances {
		all = append(all, kv{k, in.used})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
	for _, x := range all[:len(all)-MaxInstances] {
		s.instances[x.k].release()
		delete(s.instances, x.k)
	}
}

func digestOf(vs ...host.Value) string {
	sum := sha256.New()
	for _, v := range vs {
		b, _ := jsrt.ToJSON(plain(v))
		sum.Write(b)
		sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil)[:12])
}

// renderInput builds ui.render's e.
func renderInput(p RenderParams) *jsrt.Object {
	e := jsrt.NewObject("surface", p.Surface, "component", p.Component)
	if p.RequestID != "" {
		e.Set("requestId", p.RequestID)
	} else {
		e.Set("requestId", p.Component)
	}
	if p.Plugin != "" {
		e.Set("plugin", p.Plugin)
	}
	props := p.Props
	if props == nil {
		props = jsrt.NewObject()
	}
	e.Set("props", props)
	if p.Viewport != nil {
		e.Set("viewport", p.Viewport)
	}
	return e
}

// draw runs the chain and builds the answer. keeps reports whether the
// tree holds what next(e) answered (an engine node).
func (s *Session) draw(ctx context.Context, h *host.Host, p RenderParams) (*Drawing, *dto.ModsRenderResult, bool, []host.StateRef, error) {
	e := renderInput(p)
	orig := jsrt.Clone(field(e, "props"))
	var mu sync.Mutex
	refs := map[int]host.Value{}
	seq := 0
	var reads []host.StateRef
	v, err := h.Dispatch(ctx, host.Event{Name: "ui.render", Input: e,
		Core: func(_ context.Context, e host.Value) (host.Value, error) {
			mu.Lock()
			defer mu.Unlock()
			seq++
			refs[seq] = field(e, "props")
			return jsrt.NewObject("type", "engine", "ref", float64(seq)), nil
		},
		OnStateRead: func(r host.StateRef) {
			mu.Lock()
			reads = append(reads, r)
			mu.Unlock()
		}})
	if err != nil {
		return nil, nil, false, nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	if isEngine(v) {
		ref := int(field(v, "ref").(float64))
		if reflect.DeepEqual(plain(refs[ref]), plain(orig)) {
			return nil, &dto.ModsRenderResult{Engine: true}, true, reads, nil
		}
	}
	if v == nil {
		return nil, &dto.ModsRenderResult{Engine: true}, false, reads, nil
	}
	d, err := Validate(p.Surface, p.Component, p.Plugin, v)
	if err != nil {
		// Every hook's tree was checked as it answered; a tree that
		// still does not fit draws the engine's own.
		if pluginSites[p.Component] {
			return nil, &dto.ModsRenderResult{Engine: true}, false, reads, nil
		}
		return nil, &dto.ModsRenderResult{Engine: true}, true, reads, nil
	}
	s.shipClients(h, d.Tree)
	res := &dto.ModsRenderResult{Tree: d.Tree}
	for _, r := range d.Engine {
		pr, ok := refs[r]
		if !ok || reflect.DeepEqual(plain(pr), plain(orig)) {
			continue
		}
		if res.Refs == nil {
			res.Refs = map[string]any{}
		}
		res.Refs[strconv.Itoa(r)] = plain(pr)
	}
	return d, res, len(d.Engine) > 0, reads, nil
}

func isEngine(v host.Value) bool {
	t, _ := str(field(v, "type"))
	_, isNum := field(v, "ref").(float64)
	return t == "engine" && isNum
}

// UIEventParams is a person's act or key (mods.ui_event).
type UIEventParams struct {
	Kind      string
	Surface   string
	Plugin    string
	Component string
	RequestID string
	Element   string
	InputKind string
	Value     *string
	Link      host.Value
	Origin    string
	Offset    *int
	By        *int
	BodyRows  *int
	Content   *int
	Pointer   *bool
	Key       string
	Action    string
	Event     host.Value
}

// UIEventResult is mods.ui_event's answer.
type UIEventResult struct {
	Result host.Value `json:"result,omitempty"`
	Deny   string     `json:"deny,omitempty"`
	Taken  bool       `json:"taken,omitempty"`
	Action string     `json:"action,omitempty"`
}

// ErrNotDrawn is an act on an element no drawing holds.
var ErrNotDrawn = errors.New("not drawn")

// KeyBound is how long the hooks of one key press may take together.
const KeyBound = 50 * time.Millisecond

// UIEvent raises a ui.* event from a client.
func (s *Session) UIEvent(ctx context.Context, p UIEventParams) (*UIEventResult, error) {
	h := s.Host()
	if p.Surface == "" {
		p.Surface = "terminal"
	}
	reqID := p.RequestID
	if reqID == "" {
		reqID = p.Component
	}
	switch p.Kind {
	case "press", "input", "select":
		if h == nil {
			return nil, fmt.Errorf("%w: the session has no mods", ErrNotDrawn)
		}
		hd, err := s.handler(p.Surface, p.Component, p.Plugin, p.RequestID, p.Element, p.Kind)
		if err != nil {
			return nil, err
		}
		return s.act(ctx, h, hd, p, reqID)
	case "focus", "scroll":
		if h == nil {
			return &UIEventResult{Result: jsrt.NewObject()}, nil
		}
		e := jsrt.NewObject("component", p.Component, "requestId", reqID)
		name := "ui." + p.Kind
		if p.Kind == "focus" {
			if p.Plugin != "" {
				e.Set("plugin", p.Plugin)
			}
			if p.Element != "" {
				e.Set("element", p.Element)
			}
		} else {
			e.Set("offset", intOr(p.Offset))
			e.Set("by", intOr(p.By))
			e.Set("bodyRows", intOr(p.BodyRows))
			e.Set("contentRows", intOr(p.Content))
			if p.Pointer != nil {
				e.Set("pointer", *p.Pointer)
			}
		}
		origin := p.Origin
		if origin == "" {
			origin = "person"
		}
		e.Set("origin", origin)
		if !h.Hooked(name) {
			return &UIEventResult{Result: jsrt.NewObject()}, nil
		}
		v, err := h.Dispatch(ctx, host.Event{Name: name, Input: e, Core: func(context.Context, host.Value) (host.Value, error) {
			return jsrt.NewObject(), nil
		}})
		if err != nil {
			return nil, err
		}
		out := &UIEventResult{Result: v}
		if d, ok := str(field(v, "deny")); ok {
			out.Deny = d
		}
		return out, nil
	case "key":
		e := jsrt.NewObject()
		if p.Event != nil {
			if o, ok := jsrt.Clone(p.Event).(*jsrt.Object); ok {
				e = o
			}
		}
		if p.Key != "" {
			e.Set("key", p.Key)
		}
		e.Set("component", p.Component)
		e.Set("requestId", reqID)
		if p.Plugin != "" {
			e.Set("plugin", p.Plugin)
		}
		if p.Action != "" {
			e.Set("action", p.Action)
		}
		if h == nil || !h.Hooked("ui.key") {
			return &UIEventResult{Result: jsrt.NewObject()}, nil
		}
		bound := s.KeyBound
		if bound <= 0 {
			bound = KeyBound
		}
		kctx, cancel := context.WithTimeout(ctx, bound)
		defer cancel()
		var mu sync.Mutex
		called := false
		action := p.Action
		v, err := h.Dispatch(kctx, host.Event{Name: "ui.key", Input: e, Core: func(_ context.Context, e host.Value) (host.Value, error) {
			mu.Lock()
			called = true
			if a, ok := str(field(e, "action")); ok {
				action = a
			}
			mu.Unlock()
			return jsrt.NewObject(), nil
		}})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			// Past the bound the key goes on.
			return &UIEventResult{Result: jsrt.NewObject()}, nil
		}
		out := &UIEventResult{Result: v, Taken: !called}
		if called && action != p.Action {
			out.Action = action
		}
		return out, nil
	case "message", "fault":
		if h == nil {
			return &UIEventResult{Result: jsrt.NewObject()}, nil
		}
		e := jsrt.NewObject("surface", p.Surface, "component", p.Component, "requestId", reqID, "element", p.Element)
		if ev, ok := p.Event.(*jsrt.Object); ok {
			for _, k := range ev.Keys {
				switch k {
				case "module", "data", "phase", "reason":
					e.Set(k, ev.Values[k])
				}
			}
		}
		name := "ui." + p.Kind
		v, err := h.Dispatch(ctx, host.Event{Name: name, Input: e, Core: func(context.Context, host.Value) (host.Value, error) {
			return jsrt.NewObject(), nil
		}})
		if err != nil {
			return nil, err
		}
		if p.Kind == "fault" {
			// Redrawn once the fault hooks returned.
			s.dropInstance(p.Surface, p.Component, p.Plugin, p.RequestID)
		}
		return &UIEventResult{Result: v}, nil
	case "tip":
		// ui.tip: the spinner's next tip is due; the engine's own pick is
		// the first candidate.
		cands, _ := field(p.Event, "candidates").([]any)
		e := jsrt.NewObject("candidates", cands)
		if cands == nil {
			e.Set("candidates", []any{})
		}
		core := func(_ context.Context, e host.Value) (host.Value, error) {
			l, _ := field(e, "candidates").([]any)
			if len(l) == 0 {
				return nil, nil
			}
			return jsrt.NewObject("id", field(l[0], "id")), nil
		}
		if h == nil || !h.Hooked("ui.tip") {
			v, _ := core(ctx, e)
			return &UIEventResult{Result: v}, nil
		}
		v, err := h.Dispatch(ctx, host.Event{Name: "ui.tip", Input: e, Core: core})
		if err != nil {
			return nil, err
		}
		return &UIEventResult{Result: v}, nil
	case "offer":
		// ui.offer: before one of the engine's own offers shows (an upsell
		// or hint toast) or, since Claude Code 2.1.348, before a prompt
		// suggestion is generated; a hook answering {isShown: false}
		// declines it (D348-65).
		e := jsrt.NewObject("kind", field(p.Event, "kind"), "place", field(p.Event, "place"), "id", field(p.Event, "id"))
		core := func(_ context.Context, _ host.Value) (host.Value, error) {
			return jsrt.NewObject("isShown", true), nil
		}
		if h == nil || !h.Hooked("ui.offer") {
			v, _ := core(ctx, e)
			return &UIEventResult{Result: v}, nil
		}
		v, err := h.Dispatch(ctx, host.Event{Name: "ui.offer", Input: e, Core: core})
		if err != nil {
			// A hook that fails passes the offer through.
			v, _ = core(ctx, e)
		}
		return &UIEventResult{Result: v}, nil
	}
	return nil, fmt.Errorf("kind %q is not one of press, input, select, focus, scroll, key, message, fault, tip, offer, close, pane", p.Kind)
}

func intOr(p *int) float64 {
	if p == nil {
		return 0
	}
	return float64(*p)
}

func (s *Session) dropInstance(surface, component, plugin, requestID string) {
	s.mu.Lock()
	k := instanceKey(surface, component, plugin, requestID)
	s.logSet(setRec{instance: k})
	if in := s.instances[k]; in != nil {
		in.entry = nil
	}
	s.mu.Unlock()
	s.invalidated(plugin, component, requestID)
}

// handler finds the closure of a drawn element.
func (s *Session) handler(surface, component, plugin, requestID, element, kind string) (*Handler, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := map[string]string{"press": "Button", "input": "Input", "select": "Select"}[kind]
	var found []*Handler
	for _, in := range s.instances {
		if in.surface != surface || in.component != component || in.drawing == nil {
			continue
		}
		if requestID != "" && in.requestID != requestID {
			continue
		}
		for _, hd := range in.drawing.Handlers {
			if hd.Key != element || (plugin != "" && hd.Plugin != plugin) {
				continue
			}
			if hd.Type == want || (kind == "press" && hd.Type == "Markdown") {
				found = append(found, hd)
			}
		}
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("%w: no %s keyed %q is drawn at %s", ErrNotDrawn, want, element, component)
	}
	return found[0], nil
}

// act runs ui.press, ui.input or ui.select, the element's own handler
// beneath the hooks.
func (s *Session) act(ctx context.Context, h *host.Host, hd *Handler, p UIEventParams, reqID string) (*UIEventResult, error) {
	e := jsrt.NewObject("plugin", hd.Plugin, "element", hd.Key, "component", p.Component, "requestId", reqID, "surface", p.Surface)
	name := "ui." + p.Kind
	var fn *host.FuncRef
	switch p.Kind {
	case "press":
		if p.Link != nil {
			e.Set("link", p.Link)
			fn = hd.Funcs["onLinkPress"]
		} else {
			fn = hd.Funcs["onPress"]
		}
	case "input":
		kind := p.InputKind
		if kind == "" {
			kind = "submit"
		}
		if kind != "change" && kind != "submit" {
			return nil, fmt.Errorf("input_kind %q is not change or submit", kind)
		}
		e.Set("kind", kind)
		v := ""
		if p.Value != nil {
			v = *p.Value
		}
		e.Set("value", v)
		if kind == "change" {
			fn = hd.Funcs["onInput"]
		} else {
			fn = hd.Funcs["onSubmit"]
		}
	case "select":
		v := ""
		if p.Value != nil {
			v = *p.Value
		}
		if len(hd.Options) > 0 {
			ok := false
			for _, o := range hd.Options {
				ok = ok || o == v
			}
			if !ok {
				return nil, fmt.Errorf("%w: Select %q has no option %q", ErrNotDrawn, hd.Key, v)
			}
		}
		e.Set("value", v)
		fn = hd.Funcs["onSelect"]
	}
	v, err := h.Dispatch(ctx, host.Event{Name: name, Input: e, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		out := jsrt.NewObject("element", hd.Key)
		var arg host.Value = e
		switch p.Kind {
		case "input", "select":
			val, _ := str(field(e, "value"))
			out.Set("value", val)
			arg = val
		}
		if fn != nil {
			if _, err := fn.Invoke(ctx, arg); err != nil {
				s.debug(fmt.Sprintf("%s: %s handler of %q failed: %v", hd.Plugin, name, hd.Key, err))
			}
		}
		return out, nil
	}})
	if err != nil {
		return nil, err
	}
	out := &UIEventResult{Result: v}
	if d, ok := str(field(v, "deny")); ok {
		out.Deny = d
	}
	return out, nil
}

// PromptEvent raises prompt.edit, prompt.change or prompt.autocomplete
// (mods.prompt_event).
func (s *Session) PromptEvent(ctx context.Context, kind string, e host.Value) (host.Value, error) {
	name := "prompt." + kind
	var core func(context.Context, host.Value) (host.Value, error)
	switch kind {
	case "edit":
		core = func(context.Context, host.Value) (host.Value, error) {
			return jsrt.NewObject("decorations", []any{}), nil
		}
	case "change":
		core = func(_ context.Context, e host.Value) (host.Value, error) {
			t, _ := str(field(e, "text"))
			return jsrt.NewObject("text", t), nil
		}
	case "autocomplete":
		core = func(context.Context, host.Value) (host.Value, error) {
			return jsrt.NewObject("suggestions", []any{}), nil
		}
	default:
		return nil, fmt.Errorf("kind %q is not one of edit, change, autocomplete", kind)
	}
	h := s.Host()
	if e == nil {
		e = jsrt.NewObject()
	}
	if h == nil || !h.Hooked(name) {
		return core(ctx, e)
	}
	return h.Dispatch(ctx, host.Event{Name: name, Input: e, Core: core})
}
