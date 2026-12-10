package render

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Text bounds: a remote surface draws 10000 characters of a toast,
// status or log line (the terminal its first 2000; the client cuts).
const (
	MaxLineChars   = 10000
	MaxPlacedRows  = 500
	DefaultToastMS = 4000
	// PaneUnasked and PaneAsked are the widths from which a pane opened
	// unasked is seated: 144 columns, 110 for an id the person opened
	// from the plugin before (this session or an earlier one, PaneMemory)
	// and has not closed by hand since.
	PaneUnasked = 144
	PaneAsked   = 110
	// ClientCallTimeout bounds a client's answer to mods.client_call.
	ClientCallTimeout = 10 * time.Second
)

// Reasons Claude Code gives.
const (
	ThemeNotDrawn    = "no attached desktop or mobile client draws themes yet; the theme stands and draws when one attaches"
	ThemeCleared     = "the theme is cleared"
	ThemeNoneCleared = "no theme stood, so nothing was cleared"
	PlacedNoSurface  = "no attached surface draws placed rows yet"
	PlacedTooMany    = "a plugin holds at most 500 placed rows"
	// PaneNoSurface is Claude Code's no-surface reason (shared with
	// $.ui.copy and the other client calls).
	PaneNoSurface = "no-surface: no surface is attached ($.session.surfaces() is empty)"
)

// Status pins a plugin's status row; text nil removes it.
func (s *Session) Status(plugin string, text *string) {
	s.mu.Lock()
	if text == nil {
		_, had := s.statuses[plugin]
		delete(s.statuses, plugin)
		s.mu.Unlock()
		if had {
			s.ephemeral(event.ModsStatus, map[string]any{"plugin": plugin, "remove": true})
		}
		return
	}
	t := trimTo(*text, MaxLineChars)
	s.statuses[plugin] = t
	s.mu.Unlock()
	s.ephemeral(event.ModsStatus, map[string]any{"plugin": plugin, "text": t})
}

// Log appends a $.ui.log row (or, to "debug", a debug-log line).
func (s *Session) Log(plugin, text, to string) {
	s.debug(fmt.Sprintf("[%s] ui.log: %s", plugin, trimTo(text, MaxLineChars)))
	if to == "debug" {
		return
	}
	s.durable(event.ModsLog, map[string]any{"plugin": plugin, "text": trimTo(text, MaxLineChars)})
}

// Toast shows (or with Remove takes down) a toast line.
func (s *Session) Toast(t dto.ModToast) {
	if t.TimeoutMS <= 0 {
		t.TimeoutMS = DefaultToastMS
	}
	t.Text = trimTo(t.Text, MaxLineChars)
	if t.Place == "bar" {
		s.mu.Lock()
		kept := s.bar[:0]
		for _, b := range s.bar {
			if !(b.Plugin == t.Plugin && b.Key == t.Key) {
				kept = append(kept, b)
			}
		}
		s.bar = kept
		if !t.Remove && t.Text != "" && t.Key != "" {
			s.bar = append(s.bar, t)
		}
		s.mu.Unlock()
	}
	p := map[string]any{"plugin": t.Plugin, "timeout_ms": t.TimeoutMS}
	if t.Remove {
		p["remove"] = true
	} else {
		p["text"] = t.Text
	}
	if t.Place != "" {
		p["place"] = t.Place
	}
	if t.Key != "" {
		p["key"] = t.Key
	}
	if t.Priority != "" {
		p["priority"] = t.Priority
	}
	s.ephemeral(event.ModsToast, p)
}

// pane is an open pane.
type pane struct {
	dto.ModPane
	waiters []chan closeResult
}

type closeResult struct {
	origin string
	value  host.Value
}

func (p *pane) dto() dto.ModPane { return p.ModPane }

func (p *pane) closed(origin string, value host.Value) {
	for _, w := range p.waiters {
		w <- closeResult{origin: origin, value: value}
	}
	p.waiters = nil
}

// PaneArgs is a $.ui.open argument, read.
type PaneArgs struct {
	dto.ModPane
	Wait bool
}

// ReadPaneArgs checks $.ui.open's argument.
func ReadPaneArgs(v host.Value) (PaneArgs, error) {
	var a PaneArgs
	id, ok := str(field(v, "id"))
	if !ok || !ValidKey(id) {
		return a, &host.Refusal{Reason: "ui.open: id is 1-64 of letters, digits, _ or -"}
	}
	a.ID = id
	if t := field(v, "title"); t != nil {
		if _, u := t.(jsrt.Undefined); !u {
			ts, ok := t.(string)
			if !ok {
				return a, &host.Refusal{Reason: "ui.open: title is a string, when given"}
			}
			a.Title = ts
		}
	}
	for _, k := range []string{"focus", "closeOnEscape", "holdToasts"} {
		x, has := jsrt.Field(v, k)
		if !has {
			continue
		}
		if _, u := x.(jsrt.Undefined); u {
			continue
		}
		if x != true {
			return a, &host.Refusal{Reason: "ui.open: " + k + " is true or left out"}
		}
		switch k {
		case "focus":
			a.Focus = true
		case "closeOnEscape":
			a.CloseOnEscape = true
		case "holdToasts":
			a.HoldToasts = true
		}
	}
	if bg, ok := str(field(v, "backgroundColor")); ok {
		a.BackgroundColor = bg
	}
	for _, k := range []string{"rows", "columns"} {
		x, has := jsrt.Field(v, k)
		if !has {
			continue
		}
		if _, u := x.(jsrt.Undefined); u {
			continue
		}
		if !whole(x, 1, 1000) {
			return a, &host.Refusal{Reason: "ui.open: " + k + " is a whole number of cells from 1"}
		}
		if k == "rows" {
			a.Rows = int(x.(float64))
		} else {
			a.Columns = int(x.(float64))
		}
	}
	if pl, ok := str(field(v, "placement")); ok {
		if pl != "full" && pl != "widget" {
			return a, &host.Refusal{Reason: `ui.open: placement is "full", "widget" or left out`}
		}
		a.Placement = pl
	}
	if field(v, "wait") == true {
		a.Wait = true
	}
	return a, nil
}

// heldTool reports whether the call is made from a hook holding a tool
// call (no one could answer a focus pane there without a surface).
func heldTool(ev string) bool {
	switch ev {
	case "tool.call", "tool.judge", "tool.run", "classic.PreToolUse":
		return true
	}
	return false
}

// Open opens (or retitles) a pane for plugin. asked: the person's
// command, prompt or press is behind it.
func (s *Session) Open(ctx context.Context, plugin string, a PaneArgs, asked bool, dispatchEvent string) (host.Value, error) {
	attached := s.attached(ctx)
	if a.Focus && !attached && heldTool(dispatchEvent) {
		return nil, &host.Refusal{Reason: "ui.open: a focus pane opened from a hook holding a tool call, with no surface attached, has no one to answer it: ask with $.ui.ask there"}
	}
	s.mu.Lock()
	var p *pane
	for _, x := range s.panes {
		if x.ID == a.ID {
			p = x
			break
		}
	}
	if p != nil && p.Plugin != plugin {
		s.mu.Unlock()
		return nil, paneHeld(a.ID, p.Plugin)
	}
	mem := s.Memory
	key := plugin + "\x00" + a.ID
	once := s.asked[key]
	s.mu.Unlock()
	// The record across sessions is read and written outside the lock
	// (a file under its own lock).
	if asked && mem != nil {
		mem.SetAsked(plugin, a.ID, true)
	} else if !asked && !once && mem != nil {
		once = mem.Asked(plugin, a.ID)
	}
	s.mu.Lock()
	if asked {
		once = true
	}
	if once {
		s.asked[key] = true
	}
	placed, reason := true, ""
	switch {
	case !attached:
		placed, reason = false, PaneNoSurface
	case asked || a.Placement == "full":
	case s.columns >= PaneUnasked, once && s.columns >= PaneAsked:
	default:
		placed, reason = false, paneTooNarrow(s.columns, once)
	}
	if p == nil {
		p = &pane{}
		s.panes = append(s.panes, p)
	}
	wasPlaced := p.IsPlaced
	p.ModPane = a.ModPane
	p.Plugin = plugin
	p.Asked = once
	p.IsPlaced = placed || wasPlaced
	p.IsShown = p.IsPlaced
	p.IsFocused = p.IsPlaced && a.Focus
	var wait chan closeResult
	if a.Wait {
		wait = make(chan closeResult, 1)
		p.waiters = append(p.waiters, wait)
	}
	d := p.dto()
	s.mu.Unlock()
	s.ephemeral(event.ModsPane, map[string]any{"op": "open", "pane": paneMap(d)})
	if p.IsPlaced {
		placed, reason = true, ""
	}
	if wait != nil {
		select {
		case r := <-wait:
			out := jsrt.NewObject("isPlaced", placed)
			if r.origin != "" {
				out.Set("origin", r.origin)
			}
			if r.value != nil {
				out.Set("value", r.value)
			}
			return out, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if placed {
		return jsrt.NewObject("isPlaced", true), nil
	}
	return jsrt.NewObject("isPlaced", false, "reason", reason), nil
}

func paneMap(d dto.ModPane) map[string]any {
	b, _ := jsonMarshal(d)
	var m map[string]any
	_ = jsonUnmarshal(b, &m)
	return m
}

// ClosePane closes a pane: by its plugin (origin "plugin"), the person
// ("person") or an unload ("unload"). A pane another plugin holds is
// refused when by is set; an id not open is left alone.
func (s *Session) ClosePane(id, by, origin string, value host.Value) error {
	s.mu.Lock()
	var p *pane
	idx := -1
	for i, x := range s.panes {
		if x.ID == id {
			p, idx = x, i
			break
		}
	}
	if p == nil {
		s.mu.Unlock()
		return nil
	}
	if by != "" && p.Plugin != by {
		s.mu.Unlock()
		return paneHeld(id, p.Plugin)
	}
	s.panes = append(s.panes[:idx:idx], s.panes[idx+1:]...)
	p.closed(origin, value)
	d := p.dto()
	mem := s.Memory
	if origin == "person" {
		// Closed by hand: the next unasked open waits for 144 columns.
		delete(s.asked, p.Plugin+"\x00"+id)
	}
	s.mu.Unlock()
	if origin == "person" && mem != nil {
		mem.SetAsked(p.Plugin, id, false)
	}
	s.ephemeral(event.ModsPane, map[string]any{"op": "close", "pane": paneMap(d)})
	return nil
}

// PaneOwner is the plugin holding a pane ("" when none is open).
func (s *Session) PaneOwner(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.panes {
		if p.ID == id {
			return p.Plugin
		}
	}
	return ""
}

// Panes lists a plugin's open panes ($.ui.panes): placed ones first.
func (s *Session) Panes(plugin string) []any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var placed, waiting []any
	for _, p := range s.panes {
		if p.Plugin != plugin {
			continue
		}
		o := jsrt.NewObject("id", p.ID, "title", p.Title, "isShown", p.IsShown, "isFocused", p.IsFocused, "isPlaced", p.IsPlaced)
		if p.IsPlaced {
			placed = append(placed, o)
		} else {
			waiting = append(waiting, o)
		}
	}
	return append(append([]any{}, placed...), waiting...)
}

// SetPaneState records what the drawing client reports of a pane
// (placed, shown, focused), as mods.ui_event "pane" does.
func (s *Session) SetPaneState(id string, placed, shown, focused *bool) {
	s.mu.Lock()
	var d dto.ModPane
	found := false
	for _, p := range s.panes {
		if p.ID == id {
			if placed != nil {
				p.IsPlaced = *placed
			}
			if shown != nil {
				p.IsShown = *shown
			}
			if focused != nil {
				p.IsFocused = *focused
			}
			d, found = p.dto(), true
		}
	}
	s.mu.Unlock()
	if found {
		s.ephemeral(event.ModsPane, map[string]any{"op": "state", "pane": paneMap(d)})
	}
}

// Place puts a row at the transcript's end ($.ui.place).
func (s *Session) Place(ctx context.Context, plugin, id string) host.Value {
	if !s.attached(ctx) {
		return jsrt.NewObject("isPlaced", false, "reason", PlacedNoSurface)
	}
	s.mu.Lock()
	n := 0
	for _, p := range s.placed {
		if p.Plugin == plugin {
			if p.ID == id {
				s.mu.Unlock()
				return jsrt.NewObject("isPlaced", true, "requestId", p.RequestID)
			}
			n++
		}
	}
	if n >= MaxPlacedRows {
		s.mu.Unlock()
		return jsrt.NewObject("isPlaced", false, "reason", PlacedTooMany)
	}
	rid := "placed:" + plugin + ":" + id
	s.placed = append(s.placed, dto.ModPlaced{Plugin: plugin, ID: id, RequestID: rid})
	s.mu.Unlock()
	s.durable(event.ModsPlaced, map[string]any{"plugin": plugin, "id": id, "request_id": rid})
	return jsrt.NewObject("isPlaced", true, "requestId", rid)
}

// ResetPlaced forgets the placed rows (the conversation ended, a rewind,
// a compaction outside fullscreen): the session's turn owner calls it.
func (s *Session) ResetPlaced() {
	s.mu.Lock()
	s.placed = nil
	s.mu.Unlock()
}

// theme

var themeAttrs = map[string]bool{"backdrop": true, "overrideColorScheme": true, "colors": true, "sound": true, "style": true}

// SetTheme stands a theme ($.theme.set); the terminal draws none.
func (s *Session) SetTheme(plugin string, attrs host.Value) (host.Value, error) {
	o, ok := attrs.(*jsrt.Object)
	if !ok {
		return nil, &host.Refusal{Reason: "theme.set takes { backdrop?, overrideColorScheme?, colors?, sound?, style? }"}
	}
	for _, k := range o.Keys {
		if !themeAttrs[k] {
			return nil, &host.Refusal{Reason: fmt.Sprintf("theme.set does not know the attribute %q", k)}
		}
	}
	if cs, has := o.Get("overrideColorScheme"); has {
		if cs != "light" && cs != "dark" {
			if _, u := cs.(jsrt.Undefined); !u {
				return nil, &host.Refusal{Reason: `theme.set: overrideColorScheme is "light", "dark" or left out`}
			}
		}
	}
	if bd, has := o.Get("backdrop"); has {
		if _, img := jsrt.Field(bd, "image"); img {
			return nil, &host.Refusal{Reason: "backdrop takes no image: a ground is a color, a gradient, a vector or an SVG scene, so redraw the picture as SVG"}
		}
	}
	s.mu.Lock()
	s.theme = map[string]any{"plugin": plugin, "attributes": plain(o)}
	s.mu.Unlock()
	return jsrt.NewObject("isDrawn", false, "reason", ThemeNotDrawn), nil
}

// ClearTheme clears whatever theme stands ($.theme.clear).
func (s *Session) ClearTheme() host.Value {
	s.mu.Lock()
	had := s.theme != nil
	s.theme = nil
	s.mu.Unlock()
	if had {
		return jsrt.NewObject("isDrawn", false, "reason", ThemeCleared)
	}
	return jsrt.NewObject("isDrawn", false, "reason", ThemeNoneCleared)
}

// client calls

type reply struct {
	value host.Value
	err   string
}

// ErrNoSurface: no controller is attached to answer a client call.
var ErrNoSurface = errors.New("no surface draws this session")

var callIDs atomic.Int64

// ClientCall asks the first attached controller to act (mods.client_call)
// and waits for its mods.reply; with wait false it does not wait.
func (s *Session) ClientCall(ctx context.Context, plugin, kind string, args host.Value, wait bool) (host.Value, error) {
	if !s.attached(ctx) {
		return nil, ErrNoSurface
	}
	id := "mc_" + strconv.FormatInt(callIDs.Add(1), 36)
	var ch chan reply
	if wait {
		ch = make(chan reply, 1)
		s.mu.Lock()
		s.calls[id] = ch
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.calls, id)
			s.mu.Unlock()
		}()
	}
	s.ephemeral(event.ModsClientCall, map[string]any{"call_id": id, "plugin": plugin, "kind": kind, "args": plain(args)})
	if !wait {
		return jsrt.Undefined{}, nil
	}
	t := time.NewTimer(ClientCallTimeout)
	defer t.Stop()
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, ErrNoSurface
		}
		if r.err != "" {
			return nil, errors.New(r.err)
		}
		return r.value, nil
	case <-t.C:
		return nil, ErrNoSurface
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Reply answers a client call (mods.reply); false when no call waits
// under that id.
func (s *Session) Reply(callID string, value host.Value, errText string) bool {
	s.mu.Lock()
	ch, ok := s.calls[callID]
	if ok {
		delete(s.calls, callID)
	}
	s.mu.Unlock()
	if !ok {
		return false
	}
	if value == nil {
		value = jsrt.Undefined{}
	}
	ch <- reply{value: value, err: errText}
	return true
}

// hot reload question

// Hot-reload answers.
const (
	HotReloadOn     = "on"
	HotReloadNotNow = "not_now"
)

// HotReloadQuestion is the dialog's question line.
const HotReloadQuestion = "Turn on the mods Claude writes in this session?"

var questionIDs atomic.Int64

// AskHotReload asks whether to turn on the mods Claude writes
// (mods.hot_reload_question) and waits for the first answer. ctx ending
// answers not_now.
func (s *Session) AskHotReload(ctx context.Context, dir string, inTurn bool) (string, error) {
	id := "mq_" + strconv.FormatInt(questionIDs.Add(1), 36)
	ch := make(chan string, 1)
	s.mu.Lock()
	s.questions[id] = ch
	s.mu.Unlock()
	p := map[string]any{"question_id": id}
	if dir != "" {
		p["dir"] = dir
	}
	if inTurn {
		p["in_turn"] = true
	}
	s.durable(event.ModsHotReloadQuestion, p)
	var answer string
	select {
	case answer = <-ch:
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.questions, id)
		s.mu.Unlock()
		answer = HotReloadNotNow
		s.answered(id, answer)
		return answer, ctx.Err()
	}
	return answer, nil
}

// AnswerHotReload is mods.hot_reload_answer: false when the question is
// not open (answered, or unknown).
func (s *Session) AnswerHotReload(id, answer string) bool {
	s.mu.Lock()
	ch, ok := s.questions[id]
	if ok {
		delete(s.questions, id)
	}
	s.mu.Unlock()
	if !ok {
		return false
	}
	s.answered(id, answer)
	ch <- answer
	return true
}

func (s *Session) answered(id, answer string) {
	s.durable(event.ModsHotReloadAnswered, map[string]any{"question_id": id, "answer": answer})
	label := "Turn them on"
	if answer != HotReloadOn {
		label = "Not now"
	}
	s.Notice("Mods", HotReloadQuestion+" → "+label)
}

// invalidators of the cached-answer events other areas own.
var (
	invMu        sync.RWMutex
	invalidators = map[string]func(h *host.Host, plugin string, loop host.Value){}
)

// OnInvalidate installs what $.ui.invalidate(event) does for a
// cached-answer event an area owns (prompt.section, tool.describe,
// tool.offer, ...). ui.render is this package's.
func OnInvalidate(event string, fn func(h *host.Host, plugin string, loop host.Value)) {
	invMu.Lock()
	defer invMu.Unlock()
	invalidators[event] = fn
}

// InvalidatableEvents are the events $.ui.invalidate takes.
var InvalidatableEvents = []string{"ui.render", "prompt.section", "prompt.context", "prompt.attachment", "tool.describe",
	"command.describe", "config.describe", "tool.list", "tool.offer", "ui.offer"}

// Invalidate is $.ui.invalidate.
func (s *Session) Invalidate(plugin, ev string, loop host.Value) error {
	known := false
	for _, e := range InvalidatableEvents {
		known = known || e == ev
	}
	if !known {
		return fmt.Errorf("takes one of %v", InvalidatableEvents)
	}
	if ev == "ui.render" {
		s.InvalidateAll()
		return nil
	}
	invMu.RLock()
	fn := invalidators[ev]
	invMu.RUnlock()
	if fn != nil {
		fn(s.Host(), plugin, loop)
	}
	return nil
}

// PersonClose is the person closing a pane (its ✕, ctrl+x x, Esc with
// closeOnEscape): ui.close with origin "person" through the hooks; a
// hook answering without next keeps it open.
func (s *Session) PersonClose(ctx context.Context, id string) error {
	owner := s.PaneOwner(id)
	if owner == "" {
		return nil
	}
	e := jsrt.NewObject("id", id, "origin", "person")
	core := func(context.Context, host.Value) (host.Value, error) {
		return jsrt.NewObject("value", jsrt.Undefined{}), s.ClosePane(id, "", "person", nil)
	}
	h := s.Host()
	if h == nil || !h.Hooked("ui.close") {
		_, err := core(ctx, e)
		return err
	}
	_, err := h.Dispatch(ctx, host.Event{Name: "ui.close", Input: e, Core: core,
		Origin: host.Origin{Plugin: "engine", Tier: host.TierCore, IsByPerson: true}})
	return err
}

// Reload loads one mod (name) or every mod again from its files
// (mods.reload, /reload-plugins).
func (s *Session) Reload(ctx context.Context, name string) error {
	h := s.Host()
	if h == nil {
		return nil
	}
	if name != "" {
		m := h.Mod(name)
		if m == nil {
			return fmt.Errorf("no mod named %q is loaded", name)
		}
		h.Reload(ctx, m.Spec())
		return nil
	}
	for _, m := range h.Mods() {
		h.Reload(ctx, m.Spec())
	}
	return nil
}

// paneTooNarrow is the reason an unasked open waits: the width now and
// the floor it fell under (Claude Code's pieces "waits unplaced (",
// " columns (unasked below ", ", an id the person opened before",
// "): placed when the person opens it, or when the terminal is widened
// to "; the joins are sxh's).
func paneTooNarrow(columns int, once bool) string {
	floor, why := PaneUnasked, ""
	if once {
		floor, why = PaneAsked, ", an id the person opened before"
	}
	return fmt.Sprintf("waits unplaced (%d columns (unasked below %d%s)): placed when the person opens it, or when the terminal is widened to %d columns", columns, floor, why, floor)
}

// PaneHeld refuses an open or close of a pane another plugin holds
// (Claude Code's pieces `pane "<id>" is held by` and "pick another id,
// or wait until"; the joins are sxh's).
func PaneHeld(id, plugin string) string {
	return fmt.Sprintf("pane %q is held by %s: pick another id, or wait until %s closes it", id, plugin, plugin)
}

func paneHeld(id, plugin string) error { return &host.Refusal{Reason: PaneHeld(id, plugin)} }
