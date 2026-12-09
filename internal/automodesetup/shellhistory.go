package automodesetup

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const (
	titleShellHistory = "Shell history (command words only)"

	historyTailBytes = 262144
	historyLineCap   = 4000
	historyBudget    = 4 * time.Second
	historyBudgetWin = 8 * time.Second

	fishCmdPrefix = "- cmd: "
)

const shellNetworkHome = `_NOT GATHERED — the home directory resolves to a network path. Treat shell history as "not queryable here". Do not read history files yourself._`

// historyEnv is where the history files are looked for.
type historyEnv struct {
	windows     bool
	home        string
	appData     string
	xdgDataHome string
	histFile    string
}

type historySource struct {
	label, path, format string
}

func (e historyEnv) xdgData() string {
	if d := strings.TrimSpace(e.xdgDataHome); d != "" && filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(e.home, ".local", "share")
}

func (e historyEnv) roaming() string {
	if d := strings.TrimSpace(e.appData); d != "" && filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(e.home, "AppData", "Roaming")
}

func historyFormatOf(base string) string {
	switch strings.ToLower(base) {
	case "fish_history":
		return "fish"
	case "consolehost_history.txt":
		return "psreadline"
	}
	return "posix"
}

// historySources lists the history files in Claude Code's order,
// without the ones that name the same path twice.
func historySources(e historyEnv) []historySource {
	var all []historySource
	if h := strings.TrimSpace(e.histFile); h != "" && filepath.IsAbs(h) {
		all = append(all, historySource{"$HISTFILE", h, historyFormatOf(filepath.Base(h))})
	}
	if !e.windows {
		all = append(all, historySource{"~/.zsh_history", filepath.Join(e.home, ".zsh_history"), "posix"})
	}
	all = append(all, historySource{"~/.bash_history", filepath.Join(e.home, ".bash_history"), "posix"})
	if e.windows {
		all = append(all, historySource{`%APPDATA%\...\PSReadLine\ConsoleHost_history.txt`,
			filepath.Join(e.roaming(), "Microsoft", "Windows", "PowerShell", "PSReadLine", "ConsoleHost_history.txt"), "psreadline"})
	} else {
		all = append(all,
			historySource{"~/.local/share/powershell/PSReadLine/ConsoleHost_history.txt",
				filepath.Join(e.xdgData(), "powershell", "PSReadLine", "ConsoleHost_history.txt"), "psreadline"},
			historySource{"~/.local/share/fish/fish_history", filepath.Join(e.xdgData(), "fish", "fish_history"), "fish"})
	}
	seen := map[string]bool{}
	var out []historySource
	for _, s := range all {
		key, err := filepath.Abs(s.path)
		if err != nil {
			key = s.path
		}
		if e.windows {
			key = strings.ToLower(key)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, s)
	}
	return out
}

var bashStampRE = regexp.MustCompile(`^#\d+$`)

// historyLines splits a history file into command lines. truncated
// says the content starts in the middle of the file: a continued first
// command is skipped. Continuation lines of a multi-line command are
// never kept.
func historyLines(content, format string, truncated bool) []string {
	var out []string
	skipping := truncated && format != "fish"
	cont := `\`
	if format == "psreadline" {
		cont = "`"
	}
	content = strings.TrimPrefix(content, "\xef\xbb\xbf")
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if format == "fish" {
			if strings.HasPrefix(line, fishCmdPrefix) {
				out = append(out, fishCommand(line[len(fishCmdPrefix):]))
			}
			continue
		}
		if skipping {
			skipping = strings.HasSuffix(line, cont)
			continue
		}
		if line == "" {
			continue
		}
		if format == "posix" && bashStampRE.MatchString(line) {
			continue
		}
		cmd := line
		if format == "posix" {
			cmd = zshCommand(line)
		}
		out = append(out, cmd)
		skipping = strings.HasSuffix(line, cont)
	}
	return out
}

// zshCommand strips the ": <start>:<elapsed>;" prefix of zsh's extended
// history format.
func zshCommand(line string) string {
	if !strings.HasPrefix(line, ": ") {
		return line
	}
	i := digitsEnd(line, 2)
	if i == 2 || i >= len(line) || line[i] != ':' {
		return line
	}
	j := digitsEnd(line, i+1)
	if j == i+1 || j >= len(line) || line[j] != ';' {
		return line
	}
	return line[j+1:]
}

func digitsEnd(s string, i int) int {
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

// fishCommand keeps the first line of a fish history command: fish
// writes a newline as the two characters \n.
func fishCommand(s string) string {
	for i := strings.Index(s, `\n`); i != -1; {
		slashes := 0
		for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
			slashes++
		}
		if slashes%2 == 0 {
			return s[:i]
		}
		next := strings.Index(s[i+1:], `\n`)
		if next == -1 {
			break
		}
		i += 1 + next
	}
	return s
}

// networkPath reports a path on a network share: touching one resolves
// or authenticates to the named host.
func networkPath(p string) bool {
	return strings.HasPrefix(p, `\\`) || (strings.HasPrefix(p, "//") && runtime.GOOS == "windows")
}

// deniedEitherWay asks the read-deny rules about a path under both
// spellings of its root (as written, and with symlinks resolved).
func deniedEitherWay(p, root, realRoot string, denied func(string) bool) bool {
	if denied(p) {
		return true
	}
	if root == realRoot {
		return false
	}
	for _, pair := range [][2]string{{root, realRoot}, {realRoot, root}} {
		if alt, ok := rebase(p, pair[0], pair[1]); ok && denied(alt) {
			return true
		}
	}
	return false
}

func rebase(p, from, to string) (string, bool) {
	if p == from {
		return to, true
	}
	prefix := from
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if !strings.HasPrefix(p, prefix) {
		return "", false
	}
	return to + p[len(from):], true
}

func notExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// realOrSelf resolves symlinks; a missing path is itself, any other
// failure is "".
func realOrSelf(p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err == nil {
		return r
	}
	if notExist(err) {
		return p
	}
	return ""
}

type tailRead struct {
	content   string
	truncated bool
}

var errUnreadable = errors.New("unreadable")

// readTail reads at most max bytes from the end of a regular file with
// a single hard link, never through a symlink. A cut file starts at its
// first whole line. A missing file is (nil, nil).
func readTail(path string, max int64) (*tailRead, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if notExist(err) {
			return nil, nil
		}
		return nil, errUnreadable
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || linkCount(st) != 1 {
		return nil, errUnreadable
	}
	var off int64
	if st.Size() > max {
		off = st.Size() - max
	}
	buf := make([]byte, st.Size()-off)
	n, err := io.ReadFull(io.NewSectionReader(f, off, int64(len(buf))), buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, errUnreadable
	}
	text := decodeText(buf[:n])
	if off == 0 {
		return &tailRead{content: text}, nil
	}
	if i := strings.IndexByte(text, '\n'); i != -1 {
		return &tailRead{content: text[i+1:], truncated: true}, nil
	}
	return &tailRead{truncated: true}, nil
}

// decodeText reads UTF-8, or UTF-16LE when the bytes look like it
// (PowerShell writes its history that way on some systems).
func decodeText(b []byte) string {
	head := b
	if len(head) > 512 {
		head = head[:512]
	}
	even, odd := 0, 0
	for i, c := range head {
		if c == 0 {
			if i%2 == 0 {
				even++
			} else {
				odd++
			}
		}
	}
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe || len(head) >= 8 && (even+odd)*4 > len(head) {
		start := 0
		if even > odd {
			start = 1
		}
		u := make([]rune, 0, len(b)/2)
		for i := start; i+1 < len(b); i += 2 {
			u = append(u, rune(uint16(b[i])|uint16(b[i+1])<<8))
		}
		return strings.TrimPrefix(string(u), "\xef\xbb\xbf")
	}
	return strings.TrimPrefix(string(b), "\xef\xbb\xbf")
}

type historyScan struct {
	words       []string
	filesRead   []string
	partial     bool
	networkHome bool
}

func scanHistory(ctx context.Context, e historyEnv, denied func(string) bool, deadline time.Time) historyScan {
	var out historyScan
	realHome := realOrSelf(e.home)
	if realHome == "" {
		return historyScan{partial: true}
	}
	if networkPath(realHome) {
		return historyScan{partial: true, networkHome: true}
	}
	late := func() bool { return ctx.Err() != nil || time.Now().After(deadline) }
	seen := map[string]bool{}
	for _, src := range historySources(e) {
		if late() {
			out.partial = true
			break
		}
		if networkPath(src.path) || deniedEitherWay(src.path, e.home, realHome, denied) {
			out.partial = true
			continue
		}
		real := realOrSelf(src.path)
		if real == "" {
			out.partial = true
			continue
		}
		if real != src.path && (networkPath(real) || deniedEitherWay(real, realHome, e.home, denied)) {
			out.partial = true
			continue
		}
		key := real
		if e.windows {
			key = strings.ToLower(key)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if late() {
			out.partial = true
			break
		}
		tail, err := readTail(src.path, historyTailBytes)
		if err != nil {
			out.partial = true
			continue
		}
		if tail == nil {
			continue
		}
		out.filesRead = append(out.filesRead, src.label)
		lines := historyLines(tail.content, src.format, tail.truncated)
		kept := lines
		if len(kept) > historyLineCap {
			kept = kept[len(kept)-historyLineCap:]
		}
		if tail.truncated || len(kept) < len(lines) {
			out.partial = true
		}
		words, hit := commandWords(kept, src.format, func() bool { return time.Now().After(deadline) })
		out.words = append(out.words, words...)
		if hit {
			out.partial = true
			break
		}
	}
	return out
}

// shellHistorySection renders the shell history section: the command
// words of the history files and how often each was run, never a line.
func (g *gatherer) shellHistorySection(ctx context.Context, optedIn bool) string {
	if !optedIn || g.d.ReadDenied == nil {
		return section(titleShellHistory, `_NOT GATHERED — the user did not opt in at setup, or was not asked before this ran. Treat shell history as "not queryable here". Do not read history files yourself._`)
	}
	if g.d.Home == "" {
		return section(titleShellHistory, `_NOT GATHERED — no home directory could be determined. Treat shell history as "not queryable here". Do not read history files yourself._`)
	}
	e := historyEnv{windows: runtime.GOOS == "windows", home: g.d.Home, appData: g.d.AppData, xdgDataHome: g.d.XDGDataHome, histFile: g.d.HistFile}
	if networkPath(e.home) {
		return section(titleShellHistory, shellNetworkHome)
	}
	budget := historyBudget
	if e.windows {
		budget = historyBudgetWin
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	done := make(chan historyScan, 1)
	go func() { done <- scanHistory(ctx, e, g.d.ReadDenied, time.Now().Add(budget-50*time.Millisecond)) }()
	var res historyScan
	select {
	case res = <-done:
	case <-ctx.Done():
		res = historyScan{partial: true}
	}
	if res.networkHome {
		return section(titleShellHistory, shellNetworkHome)
	}
	status := "complete"
	if res.partial {
		status = "partial"
	}
	labels := make([]string, len(res.filesRead))
	for i, l := range res.filesRead {
		labels[i] = showName(l)
	}
	files := strings.Join(labels, ", ")
	if files == "" {
		files = "none"
	}
	parts := []string{"Status: " + status + " — " + itoa(len(res.filesRead)) + " file(s) read: " + files}
	if top := topCounts(res.words, listCap*2); len(top) > 0 {
		parts = append(parts, "\n#### Tools run outside sxh (shell history)\n"+countLines(top, showName))
	}
	parts = append(parts, "\nThe user opted into this at setup. Raw history lines were never read into the transcript — only the command words above. Do not read these files yourself; they carry inline secrets.")
	return section(titleShellHistory, strings.Join(parts, "\n"))
}
