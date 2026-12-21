package composer

import (
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Vim mode (COMP-27, design §5.8). Enabled with editor_mode "vim" in
// editorMode setting or /vim. INSERT, NORMAL and VISUAL (v, V) modes; the composer
// rule shows `-- INSERT --`, `-- NORMAL --` or `-- VISUAL --` (NORMAL is
// labelled too, STANCE-14).
//
//   - motions: h j k l w W b B e E 0 ^ $ gg G f F t T ; , with counts;
//   - operators d c y with motions and text objects (iw aw iW aW i" a" i'
//     a' i` a` i( a( ib ab i[ a[ i{ a{ iB aB i< a<), doubled for lines
//     (dd cc yy);
//   - x X D C Y p P r J ~ s S, u (undo), Ctrl+R (redo), . (repeat);
//   - i a I A o O enter INSERT; Esc (vim:normal) leaves INSERT and VISUAL;
//   - VISUAL: motions extend the selection, d x y c ~ J act on it, o swaps
//     its ends;
//   - Enter submits in INSERT and NORMAL; insert-mode remaps such as
//     {"jj": "esc"} come from the sxhTui.vimInsertModeRemaps setting.
//
// Keys that are not vim commands fall through to the composer's fixed
// keys in NORMAL mode, but never insert text.

type vimMode uint8

const (
	vimInsert vimMode = iota
	vimNormal
	vimVisual
	vimVisualLine
)

// ActionVimNormal leaves INSERT or VISUAL mode (Esc in the vimInsert and
// vimVisual contexts).
const ActionVimNormal = "vim:normal"

type vimChange struct {
	keys   []string // the normal-mode command, count included
	insert string   // text typed in the INSERT mode the command entered
}

type vimState struct {
	mode    vimMode
	pending []string // keys of an incomplete command
	anchor  int      // VISUAL start
	reg     string   // unnamed register
	regLine bool     // the register holds whole lines
	find    struct {
		op, ch string
	}
	last      vimChange // for "."
	rec       []string  // keys of the change being recorded
	recording bool
	insStart  int  // where the current INSERT began (for "." text)
	insert    bool // INSERT entered by a recorded change
	replaying bool // running "." (no recording)
	remaps    map[string]string
	lastIns   string // the previous key typed in INSERT (for remaps)
}

// VimEnabled reports vim mode.
func (m *Model) VimEnabled() bool { return m.vim != nil }

// SetVim turns vim mode on (starting in INSERT) or off. remaps are
// insert-mode key sequences such as {"jj": "esc"}.
func (m *Model) SetVim(on bool, remaps map[string]string) {
	if !on {
		m.vim = nil
		return
	}
	if m.vim == nil {
		m.vim = &vimState{mode: vimInsert}
	}
	m.vim.remaps = remaps
}

// VimMode returns "insert", "normal", "visual" or "" (vim off).
func (m *Model) VimMode() string {
	if m.vim == nil {
		return ""
	}
	switch m.vim.mode {
	case vimNormal:
		return "normal"
	case vimVisual, vimVisualLine:
		return "visual"
	}
	return "insert"
}

// VimModeName is Claude Code's name of the vim mode ("INSERT",
// "NORMAL", "VISUAL", "VISUAL LINE"; "" with vim off).
func (m *Model) VimModeName() string {
	if l := m.vimLabel(); l != "" {
		return strings.TrimSuffix(strings.TrimPrefix(l, "-- "), " --")
	}
	return ""
}

// vimLabel is the rule label of the current mode.
func (m *Model) vimLabel() string {
	switch m.VimMode() {
	case "insert":
		return "-- INSERT --"
	case "normal":
		return "-- NORMAL --"
	case "visual":
		if m.vim.mode == vimVisualLine {
			return "-- VISUAL LINE --"
		}
		return "-- VISUAL --"
	}
	return ""
}

// vimToNormal is Esc in INSERT or VISUAL.
func (m *Model) vimToNormal() {
	v := m.vim
	if v == nil {
		return
	}
	switch v.mode {
	case vimInsert:
		if v.recording {
			if m.cur >= v.insStart && v.insStart <= len(m.buf) {
				v.last = vimChange{keys: v.rec, insert: string(m.buf[v.insStart:m.cur])}
			} else {
				v.last = vimChange{keys: v.rec}
			}
			v.recording = false
		}
		v.mode = vimNormal
		if m.cur > lineStart(m.buf, m.cur) {
			m.cur = prevBound(graphemeBounds(m.buf), m.cur)
		}
	case vimVisual, vimVisualLine:
		v.mode = vimNormal
	}
	v.pending = nil
	m.breakGroup()
	m.vimClamp()
}

// vimEnterInsert switches to INSERT at the caret.
func (m *Model) vimEnterInsert() {
	v := m.vim
	v.mode = vimInsert
	v.insStart = m.cur
	v.lastIns = ""
	m.breakGroup()
}

// vimClamp keeps the NORMAL caret on a character (not past the end of a
// non-empty line).
func (m *Model) vimClamp() {
	if m.vim == nil || m.vim.mode == vimInsert {
		return
	}
	ls, le := lineStart(m.buf, m.cur), lineEnd(m.buf, m.cur)
	if m.cur >= le && le > ls {
		m.cur = prevBound(graphemeBounds(m.buf), le)
	}
}

// vimKeyName turns a key press into the token the parser reads: the
// typed character, or the keystroke for special keys.
func vimKeyName(msg tea.KeyPressMsg) string {
	if msg.Text != "" && !msg.Mod.Contains(tea.ModCtrl) && !msg.Mod.Contains(tea.ModAlt) {
		return msg.Text
	}
	return msg.Keystroke()
}

// vimHandle routes a key in vim mode. handled=false lets the composer's
// fixed keys act (INSERT mode, or NORMAL keys that are not vim commands).
func (m *Model) vimHandle(msg tea.KeyPressMsg) (Result, bool) {
	v := m.vim
	k := vimKeyName(msg)
	if v.mode == vimInsert {
		return m.vimInsertKey(msg, k)
	}
	if k == "esc" {
		m.vimToNormal()
		return Result{Handled: true}, true
	}
	switch k {
	case "up", "down", "home", "end", "ctrl+a", "ctrl+e", "pgup", "pgdown":
		if len(v.pending) == 0 && v.mode == vimNormal {
			return Result{}, false
		}
	}
	if e := m.vimEdge(msg); e != "" && m.arrowsFree() {
		return m.vimEdgeKey(e), true // k/j past the draft's edge act as Up/Down
	}
	return m.vimKey(k), true
}

// vimInsertKey handles INSERT mode: remaps, then the composer's own keys.
func (m *Model) vimInsertKey(msg tea.KeyPressMsg, k string) (Result, bool) {
	v := m.vim
	if len(k) == 1 || (msg.Text != "" && !msg.Mod.Contains(tea.ModCtrl) && !msg.Mod.Contains(tea.ModAlt)) {
		if v.lastIns != "" {
			if act, ok := v.remaps[v.lastIns+k]; ok && m.cur > 0 && string(m.buf[m.cur-1]) == v.lastIns {
				m.deleteRange(m.cur-1, m.cur)
				v.lastIns = ""
				if strings.EqualFold(strings.Trim(act, "<>"), "esc") {
					m.vimToNormal()
				}
				return Result{Handled: true}, true
			}
		}
		v.lastIns = k
		return Result{}, false
	}
	v.lastIns = ""
	return Result{}, false
}

// vimKey feeds one key to the NORMAL/VISUAL parser.
func (m *Model) vimKey(k string) Result {
	v := m.vim
	v.pending = append(v.pending, k)
	cmd, state := parseVim(v.pending, v.mode != vimNormal)
	switch state {
	case parseIncomplete:
		return Result{Handled: true}
	case parseInvalid:
		v.pending = nil
		return Result{Handled: true}
	}
	keys := v.pending
	v.pending = nil
	r := m.vimExec(cmd, keys)
	m.vimClamp()
	return r
}

// ---- parser ----

type parseState uint8

const (
	parseDone parseState = iota
	parseIncomplete
	parseInvalid
)

type vimCmd struct {
	count  int    // 0 = none
	op     string // "d", "c", "y", or "" for a plain command / motion
	motion string // "w", "gg", "f", "iw", … or the operator again for linewise ("dd")
	arg    string // the character of f/F/t/T/r
	mcount int    // count between operator and motion
	simple string // x X p P u . i a I A o O s S D C Y J ~ v V o(visual) ctrl+r
}

func isDigitKey(k string) bool { return len(k) == 1 && k[0] >= '0' && k[0] <= '9' }

var vimMotions = map[string]bool{
	"h": true, "j": true, "k": true, "l": true, "w": true, "W": true, "b": true, "B": true,
	"e": true, "E": true, "0": true, "^": true, "$": true, "G": true, ";": true, ",": true,
	"left": true, "right": true, "backspace": true, "space": true, " ": true,
}

var vimSimple = map[string]bool{
	"x": true, "X": true, "p": true, "P": true, "u": true, ".": true, "i": true, "a": true,
	"I": true, "A": true, "o": true, "O": true, "s": true, "S": true, "D": true, "C": true,
	"Y": true, "J": true, "~": true, "v": true, "V": true, "ctrl+r": true, "delete": true,
}

var vimObjects = map[string]bool{
	"w": true, "W": true, "\"": true, "'": true, "`": true, "(": true, ")": true, "b": true,
	"[": true, "]": true, "{": true, "}": true, "B": true, "<": true, ">": true,
}

// parseVim parses a NORMAL (or VISUAL) command from keys.
func parseVim(keys []string, visual bool) (vimCmd, parseState) {
	var c vimCmd
	i := 0
	readCount := func() int {
		n := 0
		for i < len(keys) && isDigitKey(keys[i]) && !(n == 0 && keys[i] == "0") {
			n = n*10 + int(keys[i][0]-'0')
			i++
		}
		return n
	}
	c.count = readCount()
	if i >= len(keys) {
		return c, parseIncomplete
	}
	k := keys[i]
	i++
	// Operators.
	if k == "d" || k == "c" || k == "y" {
		c.op = k
		if visual {
			return c, parseDone
		}
		c.mcount = readCount()
		if i >= len(keys) {
			return c, parseIncomplete
		}
		mk := keys[i]
		i++
		if mk == k {
			c.motion = mk
			return c, parseDone
		}
		return parseMotion(c, mk, keys[i:], true)
	}
	if visual {
		switch k {
		case "x", "delete":
			c.op = "d"
			return c, parseDone
		case "~", "J", "o", "p", "P", "r", "s", "S", "D", "C", "Y", "u", "U":
			if k == "r" {
				if i >= len(keys) {
					return c, parseIncomplete
				}
				c.simple, c.arg = "r", keys[i]
				return c, parseDone
			}
			c.simple = k
			return c, parseDone
		case "v", "V":
			c.simple = k
			return c, parseDone
		}
	}
	if k == "r" {
		if i >= len(keys) {
			return c, parseIncomplete
		}
		c.simple, c.arg = "r", keys[i]
		return c, parseDone
	}
	if vimSimple[k] {
		c.simple = k
		return c, parseDone
	}
	return parseMotion(c, k, keys[i:], false)
}

// parseMotion parses a motion (or, after an operator, a text object).
func parseMotion(c vimCmd, k string, rest []string, afterOp bool) (vimCmd, parseState) {
	switch {
	case vimMotions[k]:
		c.motion = k
		return c, parseDone
	case k == "g":
		if len(rest) == 0 {
			return c, parseIncomplete
		}
		if rest[0] == "g" {
			c.motion = "gg"
			return c, parseDone
		}
		return c, parseInvalid
	case k == "f" || k == "F" || k == "t" || k == "T":
		if len(rest) == 0 {
			return c, parseIncomplete
		}
		c.motion, c.arg = k, rest[0]
		return c, parseDone
	case afterOp && (k == "i" || k == "a"):
		if len(rest) == 0 {
			return c, parseIncomplete
		}
		if !vimObjects[rest[0]] {
			return c, parseInvalid
		}
		c.motion = k + rest[0]
		return c, parseDone
	}
	return c, parseInvalid
}

// ---- execution ----

func (c vimCmd) n() int {
	n := max(c.count, 1) * max(c.mcount, 1)
	return n
}

// isChange reports commands that "." repeats.
func (c vimCmd) isChange() bool {
	if c.op == "d" || c.op == "c" {
		return true
	}
	switch c.simple {
	case "x", "X", "p", "P", "r", "s", "S", "D", "C", "J", "~", "i", "a", "I", "A", "o", "O", "delete":
		return true
	}
	return false
}

func (m *Model) vimExec(c vimCmd, keys []string) Result {
	v := m.vim
	if v.mode == vimNormal && c.isChange() && !v.replaying {
		v.rec = append([]string(nil), keys...)
		v.recording = true
	}
	r := m.vimRun(c)
	if v.recording && v.mode != vimInsert {
		v.last = vimChange{keys: v.rec}
		v.recording = false
	}
	return r
}

func (m *Model) vimRun(c vimCmd) Result {
	v := m.vim
	if v.mode == vimVisual || v.mode == vimVisualLine {
		return m.vimVisualRun(c)
	}
	if c.op != "" {
		from, to, line, ok := m.vimRange(c)
		if !ok {
			return Result{Handled: true}
		}
		m.vimOperate(c.op, from, to, line)
		return Result{Handled: true}
	}
	n := max(c.count, 1)
	switch c.simple {
	case "":
		if t, ok := m.vimMotion(c, m.cur, n); ok {
			m.breakGroup()
			m.cur = t
		}
	case "x", "delete":
		le := lineEnd(m.buf, m.cur)
		to := m.cur
		b := graphemeBounds(m.buf)
		for i := 0; i < n && to < le; i++ {
			to = nextBound(b, to)
		}
		if to > m.cur {
			m.vimYank(m.cur, to, false)
			m.pushUndo(false)
			m.deleteRange(m.cur, to)
		}
	case "X":
		ls := lineStart(m.buf, m.cur)
		from := m.cur
		b := graphemeBounds(m.buf)
		for i := 0; i < n && from > ls; i++ {
			from = prevBound(b, from)
		}
		if from < m.cur {
			m.vimYank(from, m.cur, false)
			m.pushUndo(false)
			m.deleteRange(from, m.cur)
		}
	case "D":
		m.vimOperate("d", m.cur, m.vimLineEndN(n), false)
	case "C":
		m.vimOperate("c", m.cur, m.vimLineEndN(n), false)
	case "Y":
		from, to := m.vimLines(m.cur, n)
		m.vimYank(from, to, true)
	case "p", "P":
		m.vimPut(c.simple == "P", n)
	case "r":
		m.vimReplace(c.arg, n)
	case "~":
		m.vimToggleCase(n)
	case "J":
		m.vimJoin(max(n, 2) - 1)
	case "u":
		for i := 0; i < n; i++ {
			m.doUndo()
		}
	case "ctrl+r":
		for i := 0; i < n; i++ {
			m.doRedo()
		}
	case ".":
		m.vimRepeat(c.count)
	case "i":
		m.vimEnterInsert()
	case "a":
		if m.cur < lineEnd(m.buf, m.cur) {
			m.cur = nextBound(graphemeBounds(m.buf), m.cur)
		}
		m.vimEnterInsert()
	case "I":
		m.cur = firstNonBlank(m.buf, m.cur)
		m.vimEnterInsert()
	case "A":
		m.cur = lineEnd(m.buf, m.cur)
		m.vimEnterInsert()
	case "o", "O":
		m.pushUndo(false)
		if c.simple == "o" {
			m.cur = lineEnd(m.buf, m.cur)
		} else {
			m.cur = lineStart(m.buf, m.cur)
		}
		m.insertRunes([]rune{'\n'})
		if c.simple == "O" {
			m.cur--
		}
		m.vimEnterInsert()
	case "s":
		to := m.cur
		b := graphemeBounds(m.buf)
		for i := 0; i < n && to < lineEnd(m.buf, m.cur); i++ {
			to = nextBound(b, to)
		}
		m.vimOperate("c", m.cur, to, false)
	case "S":
		from, to := m.vimLines(m.cur, n)
		m.vimOperate("c", from, to, true)
	case "v":
		v.mode, v.anchor = vimVisual, m.cur
	case "V":
		v.mode, v.anchor = vimVisualLine, m.cur
	}
	return Result{Handled: true}
}

// vimVisualRun handles a command in VISUAL mode.
func (m *Model) vimVisualRun(c vimCmd) Result {
	v := m.vim
	from, to := min(v.anchor, m.cur), max(v.anchor, m.cur)
	line := v.mode == vimVisualLine
	if line {
		from = lineStart(m.buf, from)
		to = lineEnd(m.buf, to)
		if to < len(m.buf) {
			to++
		}
	} else if to < len(m.buf) {
		to = nextBound(graphemeBounds(m.buf), to)
	}
	switch {
	case c.op != "":
		v.mode = vimNormal
		m.vimOperate(c.op, from, to, line)
		return Result{Handled: true}
	case c.simple == "o":
		v.anchor, m.cur = m.cur, v.anchor
	case c.simple == "v" || c.simple == "V":
		want := vimVisual
		if c.simple == "V" {
			want = vimVisualLine
		}
		if v.mode == want {
			v.mode = vimNormal
		} else {
			v.mode = want
		}
	case c.simple == "~" || c.simple == "u" || c.simple == "U":
		m.pushUndo(false)
		for i := from; i < to; i++ {
			switch {
			case c.simple == "u":
				m.buf[i] = unicode.ToLower(m.buf[i])
			case c.simple == "U":
				m.buf[i] = unicode.ToUpper(m.buf[i])
			case unicode.IsUpper(m.buf[i]):
				m.buf[i] = unicode.ToLower(m.buf[i])
			default:
				m.buf[i] = unicode.ToUpper(m.buf[i])
			}
		}
		m.cur = from
		v.mode = vimNormal
		m.changed()
	case c.simple == "J":
		m.cur = from
		v.mode = vimNormal
		lines := strings.Count(string(m.buf[from:max(to-1, from)]), "\n")
		m.vimJoin(max(lines, 1))
	case c.simple == "r":
		m.pushUndo(false)
		r := []rune(c.arg)
		if len(r) == 1 {
			for i := from; i < to; i++ {
				if m.buf[i] != '\n' {
					m.buf[i] = r[0]
				}
			}
		}
		m.cur = from
		v.mode = vimNormal
		m.changed()
	case c.simple == "p" || c.simple == "P":
		reg, regLine := v.reg, v.regLine
		v.mode = vimNormal
		m.vimOperate("d", from, to, line)
		v.reg, v.regLine = reg, regLine
		m.vimPut(true, 1)
		v.reg, v.regLine = string(m.lastDeleted), line
	case c.simple == "s" || c.simple == "S" || c.simple == "C":
		v.mode = vimNormal
		m.vimOperate("c", from, to, line || c.simple != "s")
	case c.simple == "D" || c.simple == "Y":
		op := "d"
		if c.simple == "Y" {
			op = "y"
		}
		from, to = lineStart(m.buf, from), lineEnd(m.buf, max(to-1, from))
		if to < len(m.buf) {
			to++
		}
		v.mode = vimNormal
		m.vimOperate(op, from, to, true)
	default:
		if t, ok := m.vimMotion(c, m.cur, max(c.count, 1)); ok {
			m.cur = t
		}
	}
	return Result{Handled: true}
}

// vimRange computes the range an operator acts on.
func (m *Model) vimRange(c vimCmd) (from, to int, line, ok bool) {
	n := c.n()
	if c.motion == c.op { // dd cc yy
		from, to = m.vimLines(m.cur, n)
		return from, to, true, true
	}
	if len(c.motion) == 2 && (c.motion[0] == 'i' || c.motion[0] == 'a') {
		from, to, ok = m.vimTextObject(c.motion, n)
		return from, to, false, ok
	}
	motion := c.motion
	if c.op == "c" && (motion == "w" || motion == "W") && m.cur < len(m.buf) && !unicode.IsSpace(m.buf[m.cur]) {
		motion = strings.Replace(motion, "w", "e", 1) // cw acts like ce
		motion = strings.Replace(motion, "W", "E", 1)
		c.motion = motion
	}
	t, ok := m.vimMotion(c, m.cur, n)
	if !ok {
		return 0, 0, false, false
	}
	switch motion {
	case "j", "k", "gg", "G":
		from, to = m.vimLines(min(m.cur, t), 1)
		_, to = m.vimLines(max(m.cur, t), 1)
		return from, to, true, true
	case "e", "E", "$", "f", "t", ";", ",":
		from, to = min(m.cur, t), max(m.cur, t)
		if to < len(m.buf) && m.buf[to] != '\n' {
			to = nextBound(graphemeBounds(m.buf), to)
		}
		return from, to, false, true
	case "w", "W":
		// dw stops at the end of the line.
		if le := lineEnd(m.buf, m.cur); t > le {
			t = le
			if le == m.cur && le < len(m.buf) {
				t = le + 1
			}
		}
	}
	return min(m.cur, t), max(m.cur, t), false, true
}

// vimLines returns [start, end) of n lines from the line at i, including
// the newline after the last one (or before the first, at the end of the
// draft).
func (m *Model) vimLines(i, n int) (int, int) {
	from := lineStart(m.buf, i)
	to := lineEnd(m.buf, i)
	for k := 1; k < n && to < len(m.buf); k++ {
		to = lineEnd(m.buf, to+1)
	}
	if to < len(m.buf) {
		to++
	}
	return from, to
}

func (m *Model) vimLineEndN(n int) int {
	to := lineEnd(m.buf, m.cur)
	for k := 1; k < n && to < len(m.buf); k++ {
		to = lineEnd(m.buf, to+1)
	}
	return to
}

// vimOperate applies d, c or y to [from, to).
func (m *Model) vimOperate(op string, from, to int, line bool) {
	v := m.vim
	from, to = clamp(from, 0, len(m.buf)), clamp(to, 0, len(m.buf))
	if from > to {
		from, to = to, from
	}
	switch op {
	case "y":
		m.vimYank(from, to, line)
		m.cur = from
	case "d":
		if from == to {
			return
		}
		if line && to == len(m.buf) && from > 0 && m.buf[from-1] == '\n' && (to == from || m.buf[to-1] != '\n') {
			from-- // deleting the last line takes the newline before it
		}
		m.vimYank(from, to, line)
		m.lastDeleted = append([]rune(nil), m.buf[from:to]...)
		m.pushUndo(false)
		m.deleteRange(from, to)
		if line {
			m.cur = firstNonBlank(m.buf, min(from, len(m.buf)))
		}
	case "c":
		if line {
			// cc keeps the line: replace its text.
			if to > from && m.buf[to-1] == '\n' {
				to--
			}
		}
		m.vimYank(from, to, line)
		m.lastDeleted = append([]rune(nil), m.buf[from:to]...)
		m.pushUndo(false)
		m.deleteRange(from, to)
		m.cur = from
		m.vimEnterInsert()
		v.insStart = m.cur
	}
}

func (m *Model) vimYank(from, to int, line bool) {
	if from >= to {
		return
	}
	s := string(m.buf[from:to])
	if line && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	m.vim.reg, m.vim.regLine = s, line
	m.kill.Push(strings.TrimSuffix(s, "\n"))
}

// vimPut is p / P.
func (m *Model) vimPut(before bool, n int) {
	v := m.vim
	if v.reg == "" {
		return
	}
	text := strings.Repeat(v.reg, n)
	m.pushUndo(false)
	if v.regLine {
		if before {
			at := lineStart(m.buf, m.cur)
			m.cur = at
			m.insertRunes([]rune(text))
			m.cur = firstNonBlank(m.buf, at)
			return
		}
		le := lineEnd(m.buf, m.cur)
		if le < len(m.buf) {
			m.cur = le + 1
			m.insertRunes([]rune(text))
		} else {
			// The last line: the newline goes before the text.
			m.cur = le
			m.insertRunes([]rune("\n" + strings.TrimSuffix(text, "\n")))
		}
		m.cur = firstNonBlank(m.buf, le+1)
		return
	}
	if !before && m.cur < lineEnd(m.buf, m.cur) {
		m.cur = nextBound(graphemeBounds(m.buf), m.cur)
	}
	m.insertRunes([]rune(text))
	if m.cur > 0 {
		m.cur = prevBound(graphemeBounds(m.buf), m.cur)
	}
}

func (m *Model) vimReplace(ch string, n int) {
	r := []rune(ch)
	if len(r) != 1 || r[0] < ' ' {
		if ch != "enter" {
			return
		}
		r = []rune{'\n'}
	}
	le := lineEnd(m.buf, m.cur)
	if m.cur+n > le {
		return
	}
	m.pushUndo(false)
	if r[0] == '\n' {
		m.buf = append(m.buf[:m.cur:m.cur], append([]rune{'\n'}, m.buf[m.cur+n:]...)...)
		m.cur++
		m.changed()
		return
	}
	for i := 0; i < n; i++ {
		m.buf[m.cur+i] = r[0]
	}
	m.cur += n - 1
	m.changed()
}

func (m *Model) vimToggleCase(n int) {
	le := lineEnd(m.buf, m.cur)
	if m.cur >= le {
		return
	}
	m.pushUndo(false)
	for i := 0; i < n && m.cur < le; i++ {
		r := m.buf[m.cur]
		if unicode.IsUpper(r) {
			m.buf[m.cur] = unicode.ToLower(r)
		} else {
			m.buf[m.cur] = unicode.ToUpper(r)
		}
		m.cur++
	}
	m.changed()
}

// vimJoin joins the next n lines into the current one with one space.
func (m *Model) vimJoin(n int) {
	m.pushUndo(false)
	for i := 0; i < n; i++ {
		le := lineEnd(m.buf, m.cur)
		if le >= len(m.buf) {
			break
		}
		next := le + 1
		for next < len(m.buf) && (m.buf[next] == ' ' || m.buf[next] == '\t') {
			next++
		}
		sep := []rune{' '}
		if le > 0 && m.buf[le-1] == ' ' || next < len(m.buf) && m.buf[next] == '\n' || next >= len(m.buf) {
			sep = nil
		}
		m.buf = append(m.buf[:le:le], append(sep, m.buf[next:]...)...)
		m.cur = le
	}
	m.changed()
}

// vimRepeat is ".": the last change, with a new count when given.
func (m *Model) vimRepeat(count int) {
	v := m.vim
	ch := v.last
	if len(ch.keys) == 0 {
		return
	}
	keys := ch.keys
	if count > 0 {
		i := 0
		for i < len(keys) && isDigitKey(keys[i]) && !(i == 0 && keys[i] == "0") {
			i++
		}
		keys = append(strings.Split(strconv.Itoa(count), ""), keys[i:]...)
	}
	v.replaying = true
	defer func() { v.replaying = false }()
	for _, k := range keys {
		m.vimKey(k)
	}
	if v.mode == vimInsert {
		if ch.insert != "" {
			m.insertRunes([]rune(ch.insert))
		}
		v.recording = false
		m.vimToNormal()
	}
	v.last = ch
}

// ---- motions ----

// vimMotion returns where a motion moves the caret from i, n times.
func (m *Model) vimMotion(c vimCmd, i, n int) (int, bool) {
	b := graphemeBounds(m.buf)
	switch c.motion {
	case "h", "left", "backspace":
		ls := lineStart(m.buf, i)
		for k := 0; k < n && i > ls; k++ {
			i = prevBound(b, i)
		}
		return i, true
	case "l", "right", "space", " ":
		le := lineEnd(m.buf, i)
		for k := 0; k < n && i < le; k++ {
			i = nextBound(b, i)
		}
		if c.op == "" && i >= le && le > lineStart(m.buf, i) {
			i = prevBound(b, le)
		}
		return i, true
	case "j", "k":
		col := displayCol(m.buf, lineStart(m.buf, i), i)
		for k := 0; k < n; k++ {
			if c.motion == "j" {
				le := lineEnd(m.buf, i)
				if le >= len(m.buf) {
					break
				}
				i = le + 1
			} else {
				ls := lineStart(m.buf, i)
				if ls == 0 {
					break
				}
				i = lineStart(m.buf, ls-1)
			}
		}
		ls, le := lineStart(m.buf, i), lineEnd(m.buf, i)
		return indexAtCol(m.buf, ls, le, col), true
	case "w", "W":
		for k := 0; k < n; k++ {
			i = vimWordForward(m.buf, i, c.motion == "W")
		}
		return i, true
	case "b", "B":
		for k := 0; k < n; k++ {
			i = vimWordBack(m.buf, i, c.motion == "B")
		}
		return i, true
	case "e", "E":
		for k := 0; k < n; k++ {
			i = vimWordEnd(m.buf, i, c.motion == "E")
		}
		return i, true
	case "0":
		return lineStart(m.buf, i), true
	case "^":
		return firstNonBlank(m.buf, i), true
	case "$":
		le := lineEnd(m.buf, i)
		for k := 1; k < n && le < len(m.buf); k++ {
			le = lineEnd(m.buf, le+1)
		}
		if c.op == "" && le > lineStart(m.buf, le) {
			le = prevBound(b, le)
		}
		return le, true
	case "gg", "G":
		line := 0
		switch {
		case c.count > 0:
			line = c.count - 1
		case c.motion == "G":
			line = strings.Count(string(m.buf), "\n")
		}
		return firstNonBlank(m.buf, lineIndex(m.buf, line)), true
	case "f", "F", "t", "T":
		m.vim.find.op, m.vim.find.ch = c.motion, c.arg
		return m.vimFind(i, c.motion, c.arg, n)
	case ";", ",":
		op := m.vim.find.op
		if op == "" {
			return i, false
		}
		if c.motion == "," {
			op = map[string]string{"f": "F", "F": "f", "t": "T", "T": "t"}[op]
		}
		return m.vimFind(i, op, m.vim.find.ch, n)
	}
	return i, false
}

// vimFind finds the n-th occurrence of ch on the line.
func (m *Model) vimFind(i int, op, ch string, n int) (int, bool) {
	r := []rune(ch)
	if len(r) != 1 {
		return i, false
	}
	ls, le := lineStart(m.buf, i), lineEnd(m.buf, i)
	pos := i
	for k := 0; k < n; k++ {
		found := -1
		switch op {
		case "f", "t":
			start := pos + 1
			if op == "t" && k == 0 {
				start = pos + 2
			}
			for j := start; j < le; j++ {
				if m.buf[j] == r[0] {
					found = j
					break
				}
			}
		case "F", "T":
			start := pos - 1
			if op == "T" && k == 0 {
				start = pos - 2
			}
			for j := start; j >= ls; j-- {
				if m.buf[j] == r[0] {
					found = j
					break
				}
			}
		}
		if found < 0 {
			return i, false
		}
		pos = found
	}
	switch op {
	case "t":
		pos--
	case "T":
		pos++
	}
	return pos, true
}

// vimClass classifies a rune for word motions: 0 blank, 1 word, 2 other.
// With big (WORD motions) every non-blank is class 1.
//
// Han, Hiragana, Katakana and Hangul runes are word classes of their
// own (3 to 6), so a Latin word and the CJK text next to it, and two
// scripts written without a space, are separate words (Claude Code
// 2.1.353, D353-74, captures/cc-2.1.353/vim-cjk).
func vimClass(r rune, big bool) int {
	switch {
	case unicode.IsSpace(r):
		return 0
	case big:
		return 1
	case r >= 0x80 && unicode.Is(unicode.Han, r):
		return 3
	case r >= 0x80 && unicode.Is(unicode.Hiragana, r):
		return 4
	case r >= 0x80 && unicode.Is(unicode.Katakana, r):
		return 5
	case r >= 0x80 && unicode.Is(unicode.Hangul, r):
		return 6
	case isWordRune(r):
		return 1
	}
	return 2
}

func vimWordForward(rs []rune, i int, big bool) int {
	n := len(rs)
	if i >= n {
		return n
	}
	c := vimClass(rs[i], big)
	for i < n && c != 0 && vimClass(rs[i], big) == c {
		i++
	}
	for i < n && unicode.IsSpace(rs[i]) {
		if rs[i] == '\n' && i+1 < n && rs[i+1] == '\n' {
			return i + 1 // an empty line is a word
		}
		i++
	}
	return i
}

func vimWordBack(rs []rune, i int, big bool) int {
	for i > 0 && unicode.IsSpace(rs[i-1]) {
		i--
	}
	if i == 0 {
		return 0
	}
	c := vimClass(rs[i-1], big)
	for i > 0 && vimClass(rs[i-1], big) == c {
		i--
	}
	return i
}

func vimWordEnd(rs []rune, i int, big bool) int {
	n := len(rs)
	if i+1 >= n {
		return max(n-1, 0)
	}
	i++
	for i < n && unicode.IsSpace(rs[i]) {
		i++
	}
	if i >= n {
		return n - 1
	}
	c := vimClass(rs[i], big)
	for i+1 < n && vimClass(rs[i+1], big) == c {
		i++
	}
	return i
}

func firstNonBlank(rs []rune, i int) int {
	j := lineStart(rs, i)
	le := lineEnd(rs, i)
	for j < le && (rs[j] == ' ' || rs[j] == '\t') {
		j++
	}
	return j
}

// lineIndex returns the start of logical line n (clamped to the last).
func lineIndex(rs []rune, n int) int {
	i := 0
	for k := 0; k < n; k++ {
		le := lineEnd(rs, i)
		if le >= len(rs) {
			break
		}
		i = le + 1
	}
	return i
}

// ---- text objects ----

func (m *Model) vimTextObject(obj string, n int) (int, int, bool) {
	inner := obj[0] == 'i'
	switch k := obj[1:]; k {
	case "w", "W":
		return m.vimWordObject(inner, k == "W", n)
	case "\"", "'", "`":
		return m.vimQuoteObject(inner, []rune(k)[0])
	case "(", ")", "b":
		return m.vimPairObject(inner, '(', ')', n)
	case "[", "]":
		return m.vimPairObject(inner, '[', ']', n)
	case "{", "}", "B":
		return m.vimPairObject(inner, '{', '}', n)
	case "<", ">":
		return m.vimPairObject(inner, '<', '>', n)
	}
	return 0, 0, false
}

func (m *Model) vimWordObject(inner, big bool, n int) (int, int, bool) {
	rs := m.buf
	if len(rs) == 0 {
		return 0, 0, false
	}
	i := min(m.cur, len(rs)-1)
	ls, le := lineStart(rs, i), lineEnd(rs, i)
	if i >= le {
		return 0, 0, false
	}
	from, to := i, i
	for k := 0; k < n; k++ {
		c := vimClass(rs[to], big)
		if k == 0 {
			for from > ls && vimClass(rs[from-1], big) == c {
				from--
			}
		}
		for to < le && vimClass(rs[to], big) == c {
			to++
		}
		if !inner && to < le && c != 0 {
			// aw: the word plus the blanks after it (or before it at the
			// end of the line).
			end := to
			for end < le && (rs[end] == ' ' || rs[end] == '\t') {
				end++
			}
			if end == to {
				for from > ls && (rs[from-1] == ' ' || rs[from-1] == '\t') {
					from--
				}
			}
			to = end
		}
		if to >= le {
			break
		}
	}
	return from, to, from < to
}

func (m *Model) vimQuoteObject(inner bool, q rune) (int, int, bool) {
	rs := m.buf
	i := min(m.cur, max(len(rs)-1, 0))
	ls, le := lineStart(rs, i), lineEnd(rs, i)
	var quotes []int
	for j := ls; j < le; j++ {
		if rs[j] == q && (j == ls || rs[j-1] != '\\') {
			quotes = append(quotes, j)
		}
	}
	for k := 0; k+1 < len(quotes); k += 2 {
		open, close := quotes[k], quotes[k+1]
		if i >= open && i <= close || i < open {
			if inner {
				return open + 1, close, true
			}
			to := close + 1
			for to < le && rs[to] == ' ' {
				to++
			}
			return open, to, true
		}
	}
	return 0, 0, false
}

func (m *Model) vimPairObject(inner bool, open, close rune, n int) (int, int, bool) {
	rs := m.buf
	i := min(m.cur, max(len(rs)-1, 0))
	if len(rs) == 0 {
		return 0, 0, false
	}
	// Find the n-th enclosing open bracket.
	depth := 0
	start := -1
	j := i
	if rs[j] == close {
		j-- // on the closing bracket: it belongs to this pair
		depth = 0
	}
	if i < len(rs) && rs[i] == open {
		start = i
		n--
		j = i - 1
	}
	for ; n > 0 && j >= 0; j-- {
		switch rs[j] {
		case close:
			depth++
		case open:
			if depth == 0 {
				start = j
				n--
			} else {
				depth--
			}
		}
	}
	if start < 0 {
		return 0, 0, false
	}
	depth = 0
	end := -1
	for k := start + 1; k < len(rs); k++ {
		if rs[k] == open {
			depth++
		} else if rs[k] == close {
			if depth == 0 {
				end = k
				break
			}
			depth--
		}
	}
	if end < 0 {
		return 0, 0, false
	}
	if inner {
		return start + 1, end, true
	}
	return start, end + 1, true
}
