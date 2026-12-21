package app

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Ctrl+click opens a URL or a path under the cursor (TERM-06). The opener
// is the system's (xdg-open, open), started detached. Allow-list: http
// and https URLs, and files or directories that exist inside the
// session's workspace; anything else (other schemes, paths outside the
// workspace, text that is neither) is not opened.

// openTarget starts the system opener on target; tests replace it.
var openTarget = func(target string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, target)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// openedMsg reports the opener's start.
type openedMsg struct {
	target string
	err    error
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(openedMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd {
				o := msg.(openedMsg)
				if o.err != nil {
					m.toasts.Show("Could not open "+o.target+": "+o.err.Error(), m.now, 4*time.Second)
				} else {
					m.toasts.Show("Opened "+o.target, m.now, 2*time.Second)
				}
				return nil
			}
		}
		return nil
	})
}

// ctrlClick opens what is under viewport cell (x, y), if allowed.
func (m *Model) ctrlClick(x, y int) tea.Cmd {
	row, ok := m.tr.RowText(y)
	if !ok {
		return nil
	}
	target := m.openable(tokenAt(row, x))
	if target == "" {
		return nil
	}
	return func() tea.Msg { return openedMsg{target: target, err: openTarget(target)} }
}

// tokenTrim is the punctuation that usually surrounds a link in prose.
const tokenTrim = "()[]<>\"'`,;."

// tokenAt is the whitespace-delimited word at cell x, without the
// punctuation that usually surrounds a link in prose. A URL that ends
// with a port and is followed directly by text that is not ASCII is
// the URL alone (portURL).
func tokenAt(row string, x int) string {
	word, at := wordAt(row, x)
	tok := strings.Trim(word, tokenTrim)
	if i := strings.Index(tok, "http"); i >= 0 {
		if cut, ok := portURL(tok[i:]); ok {
			start := strings.Index(word, cut)
			before := len([]rune(word[:max(start, 0)]))
			if start < 0 || at < before || at >= before+len([]rune(cut)) {
				return ""
			}
			return cut
		}
	}
	return tok
}

// wordAt is the whitespace-delimited word at cell x and the offset, in
// runes, of that cell's rune in it ("" when the cell is blank or past
// the row).
func wordAt(row string, x int) (string, int) {
	cells := []rune(row)
	// The rune under cell x (wide runes take two cells).
	idx, col := -1, 0
	for i, r := range cells {
		w := max(ansi.StringWidth(string(r)), 1)
		if x < col+w {
			idx = i
			break
		}
		col += w
	}
	if idx < 0 || cells[idx] == ' ' {
		return "", 0
	}
	lo, hi := idx, idx
	for lo > 0 && cells[lo-1] != ' ' {
		lo--
	}
	for hi < len(cells)-1 && cells[hi+1] != ' ' {
		hi++
	}
	return string(cells[lo : hi+1]), idx - lo
}

var lineSuffix = regexp.MustCompile(`(:\d+){1,2}$`)

// openable applies the allow-list to a token and returns what to open
// ("" to refuse).
func (m *Model) openable(tok string) string {
	if tok == "" {
		return ""
	}
	if u, err := url.Parse(tok); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return u.String()
	}
	if strings.Contains(tok, "://") {
		return "" // other schemes are not opened
	}
	root := m.o.Workspace
	if root == "" {
		return ""
	}
	p := lineSuffix.ReplaceAllString(tok, "")
	if strings.HasPrefix(p, "~/") && m.o.Term.Home != "" {
		p = filepath.Join(m.o.Term.Home, p[2:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	p = filepath.Clean(p)
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}
