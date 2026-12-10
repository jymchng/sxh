package mods

import (
	"unicode/utf8"
)

// Intent is what a key did in a focused band or pane.
type Intent struct {
	// Kind: "" (nothing), "moved" (the ring moved; redraw), "press",
	// "input" (the Input's text changed), "submit", "select", "leave"
	// (focus back to the prompt), "close" (closeOnEscape), "scroll".
	Kind   string
	Key    string // the element's key
	Value  string
	Scroll int // rows (negative: up); ScrollTop/ScrollBottom for Home/End
	// Taken: the key was used (it must not reach the prompt).
	Taken bool
}

// Scroll extremes.
const (
	ScrollTop    = -1 << 30
	ScrollBottom = 1 << 30
)

// control returns the focused control of d.
func focused(d *Drawing, key string) (int, *Control) {
	if d == nil {
		return -1, nil
	}
	for i := range d.Controls {
		if d.Controls[i].Key == key {
			return i, &d.Controls[i]
		}
	}
	return -1, nil
}

// EnterArea gives the focus to a band or pane drawing: its autoFocus
// control, else its first one.
func (f *Focus) EnterArea(area, pane string, d *Drawing) {
	*f = Focus{Area: area, Pane: pane}
	if d == nil || len(d.Controls) == 0 {
		return
	}
	pick := d.Controls[0]
	for _, c := range d.Controls {
		if c.AutoFocus {
			pick = c
			break
		}
	}
	f.take(pick)
}

func (f *Focus) take(c Control) {
	f.Key = c.Key
	f.Value, f.Cursor, f.Highlight, f.SelectOpen, f.Editing = "", 0, 0, false, false
	if c.Kind == "Input" {
		f.Value = c.Node.Str("value")
		f.Cursor = utf8.RuneCountInString(f.Value)
	}
	if c.Kind == "Select" {
		cur := c.Node.Str("value")
		for i, o := range options(c.Node) {
			if o.value == cur {
				f.Highlight = i
			}
		}
	}
}

// Ctx fills a drawing context with the focus's field state.
func (f *Focus) Ctx(c Ctx) Ctx {
	c.Focus = f.Key
	if f.Editing {
		c.Values = map[string]string{f.Key: f.Value}
	}
	c.Cursor = f.Cursor
	c.Highlight = f.Highlight
	c.SelectOpen = f.SelectOpen
	return c
}

// HandleKey routes a key (bubbletea spelling) to the focused drawing d.
// text is the typed text of a printable key. pane reports a pane (Up and
// Down scroll it; Space presses only in the band).
func (f *Focus) HandleKey(d *Drawing, key, text string, pane bool) Intent {
	i, c := focused(d, f.Key)
	if c == nil && d != nil && len(d.Controls) > 0 && key != "esc" {
		f.take(d.Controls[0])
		i, c = 0, &d.Controls[0]
	}
	move := func(step int) Intent {
		if d == nil || len(d.Controls) == 0 {
			return Intent{Taken: true}
		}
		n := len(d.Controls)
		j := ((i+step)%n + n) % n
		f.take(d.Controls[j])
		return Intent{Kind: "moved", Taken: true}
	}
	// A focused Input takes printables and editing keys first.
	if c != nil && c.Kind == "Input" {
		if in, ok := f.editInput(c, key, text); ok {
			return in
		}
	}
	if c != nil && c.Kind == "Select" && f.SelectOpen {
		opts := options(c.Node)
		switch key {
		case "up":
			f.Highlight = max(f.Highlight-1, 0)
			return Intent{Kind: "moved", Taken: true}
		case "down":
			f.Highlight = min(f.Highlight+1, max(len(opts)-1, 0))
			return Intent{Kind: "moved", Taken: true}
		case "enter", "space":
			f.SelectOpen = false
			if f.Highlight < len(opts) {
				return Intent{Kind: "select", Key: c.Key, Value: opts[f.Highlight].value, Taken: true}
			}
			return Intent{Kind: "moved", Taken: true}
		case "esc":
			f.SelectOpen = false
			return Intent{Kind: "moved", Taken: true}
		}
	}
	switch key {
	case "tab", "right":
		return move(1)
	case "shift+tab", "left":
		return move(-1)
	case "esc":
		return Intent{Kind: "leave", Taken: true}
	case "enter", "space":
		if key == "space" && pane && (c == nil || c.Kind != "Button") {
			break
		}
		if c == nil {
			return Intent{Taken: true}
		}
		switch c.Kind {
		case "Button":
			return Intent{Kind: "press", Key: c.Key, Taken: true}
		case "Select":
			f.SelectOpen = true
			return Intent{Kind: "moved", Taken: true}
		case "Markdown":
			return Intent{Kind: "press", Key: c.Key, Taken: true}
		}
		return Intent{Taken: true}
	case "up", "down":
		if pane {
			if key == "up" {
				return Intent{Kind: "scroll", Scroll: -1, Taken: true}
			}
			return Intent{Kind: "scroll", Scroll: 1, Taken: true}
		}
		if key == "up" {
			return move(-1)
		}
		return move(1)
	case "pgup":
		return Intent{Kind: "scroll", Scroll: -10, Taken: true}
	case "pgdown":
		return Intent{Kind: "scroll", Scroll: 10, Taken: true}
	case "home":
		return Intent{Kind: "scroll", Scroll: ScrollTop, Taken: true}
	case "end":
		return Intent{Kind: "scroll", Scroll: ScrollBottom, Taken: true}
	}
	// A hotkey presses its Button.
	if text != "" && d != nil {
		for j, k := range d.Controls {
			if k.Kind == "Button" && k.Hotkey != "" && k.Hotkey == text {
				f.take(d.Controls[j])
				return Intent{Kind: "press", Key: k.Key, Taken: true}
			}
		}
	}
	// Other keys stay with the focused area (they do not reach the prompt).
	return Intent{Taken: true}
}

// editInput edits the focused Input's text.
func (f *Focus) editInput(c *Control, key, text string) (Intent, bool) {
	r := []rune(f.Value)
	cur := min(max(f.Cursor, 0), len(r))
	changed := func() (Intent, bool) {
		f.Editing = true
		return Intent{Kind: "input", Key: c.Key, Value: f.Value, Taken: true}, true
	}
	multi := c.Node != nil && func() bool { n, _ := c.Node.Num("rows"); return n >= 2 }()
	switch key {
	case "enter":
		if multi && cur > 0 && r[cur-1] == '\\' {
			// `\` then Enter: a newline in a multi-line Input.
			r = append(r[:cur-1], append([]rune{'\n'}, r[cur:]...)...)
			f.Value = string(r)
			return changed()
		}
		f.Editing = false
		return Intent{Kind: "submit", Key: c.Key, Value: f.Value, Taken: true}, true
	case "shift+enter":
		if multi {
			r = append(r[:cur], append([]rune{'\n'}, r[cur:]...)...)
			f.Value, f.Cursor = string(r), cur+1
			return changed()
		}
	case "backspace":
		if cur > 0 {
			r = append(r[:cur-1], r[cur:]...)
			f.Value, f.Cursor = string(r), cur-1
			return changed()
		}
		return Intent{Taken: true}, true
	case "delete":
		if cur < len(r) {
			r = append(r[:cur], r[cur+1:]...)
			f.Value = string(r)
			return changed()
		}
		return Intent{Taken: true}, true
	case "left":
		if cur > 0 {
			f.Cursor = cur - 1
			return Intent{Kind: "moved", Taken: true}, true
		}
	case "right":
		if cur < len(r) {
			f.Cursor = cur + 1
			return Intent{Kind: "moved", Taken: true}, true
		}
	case "home", "ctrl+a":
		f.Cursor = 0
		return Intent{Kind: "moved", Taken: true}, true
	case "end", "ctrl+e":
		f.Cursor = len(r)
		return Intent{Kind: "moved", Taken: true}, true
	case "space":
		text = " "
	}
	if text != "" {
		ins := []rune(text)
		r = append(r[:cur], append(ins, r[cur:]...)...)
		f.Value, f.Cursor = string(r), cur+len(ins)
		return changed()
	}
	return Intent{}, false
}
