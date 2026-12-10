package mods

import (
	"strings"
	"testing"
	"time"
)

// MOD-113: a Client module runs in the TUI: it draws from its props and
// state, its timer redraws it, a key reaches its listener, a post waits
// for the hooks module, and a module that throws is a fault.
func TestClientHost(t *testing.T) {
	h := NewClientHost()
	now := time.Unix(0, 0)
	h.now = func() time.Time { return now }
	h.Load("p", "./counter.tsx", `
module.exports = function Counter(props, surface) {
  var n = surface.state === undefined ? 0 : surface.state;
  if (!surface.started) {
    surface.started = true;
    surface.every(100, function () { surface.setState(n + 1); });
    surface.onKey(function (e) { if (e.key === "r") { surface.setState(0); surface.post({reset: true}); } });
  }
  var E = surface.elements;
  return E.Text({children: props.label + " " + n + " at " + surface.columns});
};`)
	site := Site{Plugin: "p", Component: "Pane", RequestID: "x"}
	node := &Node{Type: "Client", Props: map[string]any{"module": "./counter.tsx", "key": "c", "props": map[string]any{"label": "count"}}}
	draw := func() string {
		n, err := h.Draw(site, node, 30)
		if err != nil {
			t.Fatal(err)
		}
		return Draw(n, 30, 0, Ctx{}).Plain[0]
	}
	if got := draw(); !strings.HasPrefix(got, "count 0 at 30") {
		t.Fatalf("first draw = %q", got)
	}
	now = now.Add(150 * time.Millisecond)
	if !h.Tick(now) {
		t.Fatal("the timer asked for no redraw")
	}
	if got := draw(); !strings.HasPrefix(got, "count 1 at 30") {
		t.Fatalf("after the timer = %q", got)
	}
	if !h.Key(site, "c", KeyEvent{Key: "r"}) {
		t.Fatal("the listener did not take the key")
	}
	if got := draw(); !strings.HasPrefix(got, "count 0") {
		t.Fatalf("after r = %q", got)
	}
	evs := h.Events()
	if len(evs) != 1 || evs[0].Kind != "message" || string(evs[0].Data) != `{"reset":true}` {
		t.Fatalf("events = %+v", evs)
	}
	h.Load("p", "./bad.tsx", `throw new Error("boom")`)
	bad := &Node{Type: "Client", Props: map[string]any{"module": "./bad.tsx", "key": "b"}}
	if _, err := h.Draw(site, bad, 30); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("bad module err = %v", err)
	}
	if evs := h.Events(); len(evs) != 1 || evs[0].Kind != "fault" || evs[0].Phase != "load" {
		t.Fatalf("fault = %+v", evs)
	}
}

// MOD-117: in a focused pane ↑/↓ scroll by a row, PgUp/PgDn by ten,
// Home/End to the ends; Esc leaves.
func TestFocusScroll(t *testing.T) {
	var f Focus
	f.EnterArea("pane", "x", nil)
	for key, want := range map[string]int{"up": -1, "down": 1, "pgup": -10, "pgdown": 10, "home": ScrollTop, "end": ScrollBottom} {
		if in := f.HandleKey(nil, key, "", true); in.Kind != "scroll" || in.Scroll != want {
			t.Errorf("%s = %+v", key, in)
		}
	}
	if in := f.HandleKey(nil, "esc", "", true); in.Kind != "leave" {
		t.Errorf("esc = %+v", in)
	}
}
