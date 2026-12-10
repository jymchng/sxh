package application

import (
	"context"
	"sync"

	"github.com/sxh-io/sxh/internal/mods/host"
)

// ModsUI is the UI record of one root session's mod host: area 4's
// render.Session (internal/mods/render), which this package cannot
// import (render → protocol/dto → application). internal/mods/wire
// registers it.
type ModsUI interface {
	// Sink, OnStateSet and OnChange go into host.Config; Bind ties the
	// record to the host (the ui, theme and audio nouns find it).
	Sink() host.Sink
	OnStateSet(ref host.StateRef)
	OnChange()
	Bind(h *host.Host)
	// SetAsk sets the core of $.ui.ask's tool.call of AskUserQuestion.
	SetAsk(fn func(ctx context.Context, e host.Value) (host.Value, error))
	// Notice draws a durable "∷ <plugin>: <text>" row (mods.notice).
	Notice(plugin, text string)
	// AskHotReload asks "Turn on the mods Claude writes in this
	// session?" (mods.hot_reload_question) and waits: "on" or
	// "not_now"; ctx ending answers "not_now".
	AskHotReload(ctx context.Context, dir string, inTurn bool) (string, error)
	// ResetPlaced drops the $.ui.place rows (/clear, rewind, compaction).
	ResetPlaced()
	Close()
}

// ModsUIFactory makes a session's ModsUI; debugf and errorf take the
// host's debug-log and stderr lines.
type ModsUIFactory func(sessionID string, s *Services, debugf, errorf func(string)) ModsUI

var (
	modsUIMu      sync.RWMutex
	modsUIFactory ModsUIFactory
)

// RegisterModsUI sets the factory of the sessions' ModsUI (called from
// internal/mods/wire's init).
func RegisterModsUI(f ModsUIFactory) {
	modsUIMu.Lock()
	modsUIFactory = f
	modsUIMu.Unlock()
}

func (s *Services) newModsUI(sessionID string, k *modsSink) ModsUI {
	modsUIMu.RLock()
	f := modsUIFactory
	modsUIMu.RUnlock()
	if f != nil {
		return f(sessionID, s, k.Debug, k.Stderr)
	}
	return &rowUI{k: k}
}

// rowUI stands in when no ModsUI is registered (a daemon built without
// internal/mods/wire): notices become transcript system rows, and no
// question is asked.
type rowUI struct {
	k *modsSink
}

type rowSink struct{ u *rowUI }

func (r rowSink) Notice(plugin, text string) { r.u.Notice(plugin, text) }
func (r rowSink) Debug(text string)          { r.u.k.Debug(text) }
func (r rowSink) Stderr(text string)         { r.u.k.Stderr(text) }

func (u *rowUI) Sink() host.Sink                                              { return rowSink{u} }
func (u *rowUI) OnStateSet(host.StateRef)                                     {}
func (u *rowUI) OnChange()                                                    {}
func (u *rowUI) Bind(*host.Host)                                              {}
func (u *rowUI) SetAsk(func(context.Context, host.Value) (host.Value, error)) {}
func (u *rowUI) ResetPlaced()                                                 {}
func (u *rowUI) Close()                                                       {}
func (u *rowUI) Notice(plugin, text string)                                   { u.k.notice(plugin, text) }
func (u *rowUI) AskHotReload(context.Context, string, bool) (string, error)   { return "not_now", nil }
