package host

import (
	"context"
	"sync"
)

// Additions for area 4 (the protocol and the daemon side of the UI):
// what a client must know to ask only for hooked sites, whose closure a
// drawn handler is, and the drawing helpers of claude-code/testing.

// HookInfo is one loaded hook of an event, in chain order.
type HookInfo struct {
	// Plugin is the mod the hook belongs to.
	Plugin string
	// Event is the name or glob `on` was given.
	Event string
	// Matcher is the hook's matcher; nil when it has none.
	Matcher *Matcher
}

// Hooks lists the hooks that select an event, in chain order.
func (h *Host) Hooks(event string) []HookInfo {
	var out []HookInfo
	for _, hk := range h.chain(event) {
		out = append(out, HookInfo{Plugin: hk.mod.info.Name, Event: hk.pattern.Raw, Matcher: hk.matcher})
	}
	return out
}

// Plugin is the name of the mod that holds the function.
func (f *FuncRef) Plugin() string {
	if f == nil || f.mod == nil {
		return ""
	}
	return f.mod.info.Name
}

// TestHelper serves one call of the claude-code/testing kit that the
// host does not answer itself ($.ui.mount and its handle, $.ui.press,
// $.ui.input, $.ui.select). h is the test's host.
type TestHelper func(ctx context.Context, h *Host, args Value) (Value, error)

var (
	helperMu sync.RWMutex
	helpers  = map[string]TestHelper{}
)

// RegisterTestHelper installs a kit helper under a name ("ui.mount").
func RegisterTestHelper(name string, fn TestHelper) {
	helperMu.Lock()
	defer helperMu.Unlock()
	helpers[name] = fn
}

func testHelper(name string) TestHelper {
	helperMu.RLock()
	defer helperMu.RUnlock()
	return helpers[name]
}

// Spec is the spec the mod was loaded from (mods.reload loads it again).
func (m *Mod) Spec() ModSpec { return m.spec }
