package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Spell checking of the prompt (spellcheck {enabled, checker, language,
// color}), as Claude Code 2.1.337: an installed aspell, hunspell or
// ispell runs in pipe mode (-a); the words of the draft (not code spans,
// paths, URLs, identifiers or words being typed) are asked 250 ms after
// the last change, and the misspelled ones are underlined in the colour
// given (default: the theme's error colour). The block is read from the
// managed, flag, user and daemon settings only, the highest of those as
// a whole; "enabled" must be true. A checker that fails twice turns the
// feature off for the session.

var spellCheckers = []string{"aspell", "hunspell", "ispell"}

const (
	spellDebounce    = 250 * time.Millisecond
	spellAnswerLimit = 3 * time.Second
	spellCacheMax    = 4096
)

var spellLangRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.,-]{0,63}$`)

type spellConfig struct {
	Enabled  *bool  `json:"enabled"`
	Checker  string `json:"checker"`
	Language string `json:"language"`
	Color    string `json:"color"`
}

type spellState struct {
	key      string // the configuration the checker runs with
	proc     *spellProc
	verdicts map[string]bool // word → misspelled
	asked    map[string]bool
	busy     bool
	off      bool // the checker failed: off for the session
	failures int
	changeAt time.Time
	spec     *theme.Spec
	marker   bool
}

func spellUI(m *Model) *spellState { return feature[spellState](m, "spellcheck") }

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		st := spellUI(m)
		if !st.marker {
			st.marker = true
			m.comp.AddMarker(func(buf []rune) []composer.Mark { return m.spellMarks(buf) })
		}
		return nil
	})
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		switch msg.(type) {
		case tea.KeyPressMsg, tea.PasteMsg:
			if st := spellUI(m); !st.off && m.spellSetting() != nil {
				st.changeAt = m.now
			}
		}
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		st := spellUI(m)
		if st.changeAt.IsZero() || st.busy || st.off {
			return time.Time{}
		}
		return st.changeAt.Add(spellDebounce)
	})
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.spellFire() })
}

// spellSetting is the spellcheck block that applies (nil = off).
func (m *Model) spellSetting() *spellConfig {
	for _, scope := range []string{"managed", "flag", "user", "system"} {
		raw, ok := m.prefs.In(prefs.Spellcheck, scope)
		if !ok {
			continue
		}
		var c spellConfig
		if json.Unmarshal(raw, &c) != nil || c.Enabled == nil || !*c.Enabled {
			return nil
		}
		return &c
	}
	return nil
}

// spellArgs is the checker's command line, or nil when none is found.
func spellArgs(c *spellConfig, look func(string) (string, error)) []string {
	lang := strings.TrimSpace(c.Language)
	if lang != "" && !spellLangRe.MatchString(lang) {
		lang = ""
	}
	names := spellCheckers
	if ch := strings.TrimSpace(c.Checker); ch != "" && ch != "auto" {
		for _, n := range spellCheckers {
			if n == ch {
				names = []string{ch}
			}
		}
	}
	for _, n := range names {
		path, err := look(n)
		if err != nil {
			continue
		}
		switch n {
		case "aspell":
			a := []string{path, "-a", "--encoding=utf-8", "--sug-mode=ultra"}
			if lang != "" {
				a = append(a, "--lang="+lang)
			}
			return a
		case "hunspell":
			a := []string{path, "-a", "-i", "utf-8"}
			if lang != "" {
				a = append(a, "-d", lang)
			}
			return a
		default:
			a := []string{path, "-a"}
			if lang != "" {
				a = append(a, "-d", lang)
			}
			return a
		}
	}
	return nil
}

// spellColor is the style of a misspelled word.
func (m *Model) spellColor(c *spellConfig) *theme.Spec {
	sp := m.th.Spec(theme.Error)
	if s := strings.TrimSpace(c.Color); s != "" {
		s = regexp.MustCompile(`\s+`).ReplaceAllString(s, "")
		if col, err := theme.ParseColor("ansi:" + s); err == nil {
			sp.FG = col
		} else if col, err := theme.ParseColor(s); err == nil {
			sp.FG = col
		}
	}
	sp.Underline = true
	return &sp
}

// spellMarks underlines the misspelled words of the draft.
func (m *Model) spellMarks(buf []rune) []composer.Mark {
	st := spellUI(m)
	if st.off || len(st.verdicts) == 0 || st.spec == nil {
		return nil
	}
	cur := m.comp.Cursor()
	var out []composer.Mark
	for _, w := range spellWords(buf) {
		if typingAt(buf, w, cur) {
			continue
		}
		if st.verdicts[w.word] {
			out = append(out, composer.Mark{Start: w.start, End: w.end, Spec: st.spec})
		}
	}
	return out
}

// typingAt: the cursor sits at the end of the word (only apostrophes
// after it), so it is still being typed.
func typingAt(buf []rune, w spellWord, cur int) bool {
	if cur < w.end || cur > len(buf) {
		return false
	}
	for _, r := range buf[w.end:cur] {
		if r != '\'' && r != '’' {
			return false
		}
	}
	return true
}

// spellFire asks the checker about the words without a verdict.
func (m *Model) spellFire() tea.Cmd {
	st := spellUI(m)
	cfg := m.spellSetting()
	if cfg == nil {
		if st.proc != nil {
			st.proc.close()
		}
		st.proc, st.key, st.verdicts, st.spec = nil, "", nil, nil
		return nil
	}
	if st.off || st.busy || st.changeAt.IsZero() || m.now.Before(st.changeAt.Add(spellDebounce)) {
		return nil
	}
	st.changeAt = time.Time{}
	key := strings.Join([]string{cfg.Checker, cfg.Language}, "\x00")
	if st.key != key {
		if st.proc != nil {
			st.proc.close()
		}
		st.proc, st.key, st.verdicts, st.asked = nil, key, map[string]bool{}, map[string]bool{}
	}
	st.spec = m.spellColor(cfg)
	buf := []rune(m.comp.Value())
	cur := m.comp.Cursor()
	var ask []string
	seen := map[string]bool{}
	for _, w := range spellWords(buf) {
		if typingAt(buf, w, cur) || seen[w.word] || st.asked[w.word] {
			continue
		}
		seen[w.word] = true
		ask = append(ask, w.word)
	}
	if len(ask) == 0 {
		return nil
	}
	if st.proc == nil {
		args := spellArgs(cfg, exec.LookPath)
		if args == nil {
			st.off = true // none installed: nothing to do
			return nil
		}
		st.proc = &spellProc{args: args}
	}
	for _, w := range ask {
		st.asked[w] = true
	}
	st.busy = true
	proc := st.proc
	return func() tea.Msg {
		bad, err := proc.check(ask)
		return later(func(m *Model) tea.Cmd {
			st := spellUI(m)
			st.busy = false
			if st.proc != proc {
				return nil
			}
			if err != nil {
				for _, w := range ask {
					delete(st.asked, w)
				}
				proc.close()
				st.proc = nil
				if st.failures++; st.failures >= 2 {
					st.off = true
				}
				return nil
			}
			if len(st.verdicts) > spellCacheMax {
				st.verdicts, st.asked = map[string]bool{}, map[string]bool{}
			}
			for _, w := range ask {
				st.verdicts[w] = bad[w]
			}
			return nil
		})
	}
}

// ---- the checker process ----

type spellProc struct {
	args []string
	mu   sync.Mutex
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
}

func (p *spellProc) start() error {
	cmd := exec.Command(p.args[0], p.args[1:]...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	p.cmd, p.in, p.out = cmd, in, bufio.NewReader(out)
	banner, err := p.readLine(spellAnswerLimit)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(banner, "@(#) International Ispell") {
		return errors.New("unexpected banner")
	}
	_, err = io.WriteString(in, "!\n") // terse mode: correct words print nothing
	return err
}

func (p *spellProc) readLine(limit time.Duration) (string, error) {
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		s, err := p.out.ReadString('\n')
		ch <- res{strings.TrimRight(s, "\r\n"), err}
	}()
	select {
	case r := <-ch:
		return r.s, r.err
	case <-time.After(limit):
		return "", errors.New("no answer")
	}
}

// check returns the misspelled words among words.
func (p *spellProc) check(words []string) (map[string]bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd == nil {
		if err := p.start(); err != nil {
			p.closeLocked()
			return nil, err
		}
	}
	// "^" makes the checker read the line as text, whatever its first
	// character.
	if _, err := io.WriteString(p.in, "^"+strings.Join(words, " ")+"\n"); err != nil {
		return nil, err
	}
	bad := map[string]bool{}
	for {
		l, err := p.readLine(spellAnswerLimit)
		if err != nil {
			return nil, err
		}
		if l == "" {
			return bad, nil
		}
		switch l[0] {
		case '&', '?', '#':
			if f := strings.Fields(l); len(f) >= 2 {
				bad[f[1]] = true
			}
		}
	}
}

func (p *spellProc) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeLocked()
}

func (p *spellProc) closeLocked() {
	if p.in != nil {
		_ = p.in.Close()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
	}
	p.cmd, p.in, p.out = nil, nil, nil
}

// ---- the words of a draft ----

type spellWord struct {
	word       string
	start, end int // rune offsets
}

var (
	spellWordRe  = regexp.MustCompile(`\p{L}[\p{L}\p{M}]*(?:['\x{2019}][\p{L}\p{M}]+)*`)
	spellPunct   = `[\s.,;:!?"'\x{2018}\x{2019}\x{201c}\x{201d}\x{00ab}\x{00bb}()\[\]{}<>\x{2014}\x{2013}\x{2026}*_~-]`
	spellTrimRe  = regexp.MustCompile(`^` + spellPunct + `+|` + spellPunct + `+$`)
	spellLeadRe  = regexp.MustCompile(`^["'\x{2018}\x{2019}\x{201c}\x{201d}\x{00ab}\x{00bb}(\[{*_~]+`)
	spellCodeRe  = regexp.MustCompile("[0-9_/\\\\@#=<>{}\\[\\]()|~^$%*+:;`]|\\.\\p{L}")
	spellStartRe = regexp.MustCompile(`^(?:-|\.\p{L}|</?\p{L}[^<>]*>)`)
	spellCJK     = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul,
		unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar}
)

// codeSpans are the rune ranges of `code` and ```fenced``` spans.
func codeSpans(rs []rune) [][2]int {
	var out [][2]int
	for i := 0; i < len(rs); {
		if rs[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(rs) && rs[j] == '`' {
			j++
		}
		run := j - i
		end := len(rs)
		if run >= 2 {
			for k := j; k+run <= len(rs); k++ {
				if string(rs[k:k+run]) == strings.Repeat("`", run) {
					end = k + run
					break
				}
			}
		} else {
			for k := j; k < len(rs); k++ {
				if rs[k] == '`' || rs[k] == '\n' {
					end = k + 1
					break
				}
			}
		}
		out = append(out, [2]int{i, end})
		i = end
	}
	return out
}

// spellWords lists the words worth checking, as Claude Code picks them.
func spellWords(rs []rune) []spellWord {
	s := string(rs)
	spans := codeSpans(rs)
	// byte offset → rune offset
	runeAt := make([]int, len(s)+1)
	ri := 0
	for bi := range s {
		runeAt[bi] = ri
		ri++
	}
	runeAt[len(s)] = ri
	var out []spellWord
	tokEnd, ok := -1, false
	si := 0
	for _, loc := range spellWordRe.FindAllStringIndex(s, -1) {
		w := s[loc[0]:loc[1]]
		st, en := runeAt[loc[0]], runeAt[loc[1]]
		for si < len(spans) && spans[si][1] <= st {
			si++
		}
		if si < len(spans) && spans[si][0] < en {
			continue
		}
		n := utf8.RuneCountInString(w)
		if n < 2 || n > 64 {
			continue
		}
		_, size := utf8.DecodeRuneInString(w)
		if rest := w[size:]; rest != strings.ToLower(rest) {
			continue
		}
		if hasScript(w, spellCJK) {
			continue
		}
		if st >= tokEnd {
			a := st
			for a > 0 && !unicode.IsSpace(rs[a-1]) {
				a--
			}
			tokEnd = en
			for tokEnd < len(rs) && !unicode.IsSpace(rs[tokEnd]) {
				tokEnd++
			}
			tok := string(rs[a:tokEnd])
			ok = !spellStartRe.MatchString(spellLeadRe.ReplaceAllString(tok, "")) &&
				!spellCodeRe.MatchString(spellTrimRe.ReplaceAllString(tok, ""))
		}
		if !ok {
			continue
		}
		out = append(out, spellWord{word: w, start: st, end: en})
	}
	return out
}

func hasScript(s string, tabs []*unicode.RangeTable) bool {
	for _, r := range s {
		if unicode.In(r, tabs...) {
			return true
		}
	}
	return false
}
