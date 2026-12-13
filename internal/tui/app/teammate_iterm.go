package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// iTerm2 teammate panes (owner decision OWN-035): Claude Code 2.1.337's
// ITermBackend, driven through the `it2` command line tool of iTerm2's
// Python API (bundle-2.1.337.js, class ITermBackend and the
// BackendRegistry; the texts are still in bundle-2.1.346.js).
//
// Detection, as Claude Code:
//
//   - the terminal is iTerm2 when TERM_PROGRAM is "iTerm.app" or
//     ITERM_SESSION_ID is set;
//   - it2 is looked up with the login shell (`$SHELL -lc 'command -v
//     it2'`, 2 s, /bin/zsh without SHELL; the last line of the output),
//     and is reachable when `it2 session list` exits 0. When the found
//     path cannot be started (exit 127, ENOENT) plain "it2" is tried.
//
// Commands, as Claude Code:
//
//   - the first teammate: `it2 session split -v -s <lead>` (a vertical
//     divider: the lead on the left, the teammate on the right), where
//     <lead> is ITERM_SESSION_ID after its first ":"; without it
//     `it2 session split -v` splits the active session;
//   - each next teammate: `it2 session split -s <last teammate>` (a
//     horizontal divider: the teammates are stacked on the right);
//   - the new session id is read from "Created new pane: <id>";
//   - a split that fails because its target session is gone (`it2
//     session list` no longer names it) drops that session and tries
//     again;
//   - the command: `it2 session send -s <id> <Ctrl+U>` clears the line,
//     then `it2 session run -s <id> <command>`; a command with a control
//     character is refused;
//   - a teammate leaving: `it2 session close -f -s <id>`.
//
// iTerm2 panes get no title or border colour (Claude Code's
// enablePaneBorderStatus does nothing for iTerm2).

// procResult is the outcome of a helper process.
type procResult struct {
	stdout, stderr string
	code           int
	err            error
}

// procRun runs a helper process of the iTerm2 panes (tests replace it).
var procRun = func(timeout time.Duration, name string, args ...string) procResult {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var out, errb strings.Builder
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	r := procResult{stdout: out.String(), stderr: errb.String(), err: err}
	if err != nil {
		r.code = 1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			r.code = ee.ExitCode()
		} else if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			r.code = 127
		}
	}
	return r
}

const (
	it2Name = "it2"
	// it2Timeout bounds one it2 call; it2LookupTimeout is Claude Code's
	// 2 s for the login-shell lookup.
	it2Timeout       = 10 * time.Second
	it2LookupTimeout = 2 * time.Second
)

// Claude Code's errors of an explicit teammateMode "iterm2" ("Claude"
// reads "sxh", owner decision OWN-019), and the hint of its fallback
// notice inside iTerm2.
const (
	itermNotInITerm2 = `teammateMode is set to "iterm2" but this session is not running inside iTerm2. Launch sxh from iTerm2, or change teammateMode in settings.`
	itermNoIt2       = "teammateMode is set to \"iterm2\" but the it2 CLI is not reachable. Install it with `pip install it2` and enable the Python API in iTerm2 (Preferences > General > Magic > Enable Python API)."
	itermForceHint   = `To force iTerm2 panes, set teammateMode: "iterm2" in settings and enable the iTerm2 Python API (Preferences > General > Magic).`
)

// inITerm2 reports whether the TUI runs inside iTerm2.
func inITerm2() bool {
	return os.Getenv("TERM_PROGRAM") == "iTerm.app" || os.Getenv("ITERM_SESSION_ID") != ""
}

// itermLeaderSession is the lead's iTerm2 session id: ITERM_SESSION_ID
// ("w0t0p0:<uuid>") after its first colon, "" when it has none.
func itermLeaderSession() string {
	_, id, ok := strings.Cut(os.Getenv("ITERM_SESSION_ID"), ":")
	if !ok {
		return ""
	}
	return id
}

var itermCreatedPane = regexp.MustCompile(`Created new pane:\s*(.+)`)

// itermPanes is the iTerm2 pane backend. One lock serialises pane
// creation, as Claude Code's paneCreationLock: each split targets the
// teammate session made before it.
type itermPanes struct {
	mu        sync.Mutex
	probed    bool
	reachable bool
	command   string   // the it2 to run
	sessions  []string // teammate session ids, oldest first
	firstUsed bool     // the split from the lead was made
}

// itermBackend is the process's iTerm2 backend.
var itermBackend = &itermPanes{}

func (b *itermPanes) it2(args ...string) procResult {
	cmd := b.command
	if cmd == "" {
		cmd = it2Name
	}
	return procRun(it2Timeout, cmd, args...)
}

// available reports whether it2 is reachable; the answer is kept for
// the process.
func (b *itermPanes) available() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.probed {
		return b.reachable
	}
	b.probed = true
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	found := ""
	if r := procRun(it2LookupTimeout, shell, "-lc", "command -v "+it2Name); r.code == 0 {
		for _, line := range strings.Split(r.stdout, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				found = line
			}
		}
	}
	cmd := found
	if cmd == "" {
		cmd = it2Name
	}
	r := procRun(it2Timeout, cmd, "session", "list")
	if found != "" && r.code != 0 && (r.code == 127 || (r.err != nil && strings.Contains(strings.ToUpper(r.err.Error()), "ENOENT"))) {
		cmd = it2Name
		r = procRun(it2Timeout, cmd, "session", "list")
	}
	if r.code != 0 {
		return false
	}
	b.command, b.reachable = cmd, true
	return true
}

// create splits a pane for a teammate and returns its session id.
func (b *itermPanes) create() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for {
		first := !b.firstUsed
		var args []string
		last := ""
		switch {
		case first:
			args = []string{"session", "split", "-v"}
			if lead := itermLeaderSession(); lead != "" {
				args = append(args, "-s", lead)
			}
		case len(b.sessions) > 0:
			last = b.sessions[len(b.sessions)-1]
			args = []string{"session", "split", "-s", last}
		default:
			args = []string{"session", "split"}
		}
		r := b.it2(args...)
		if r.code != 0 {
			if last != "" {
				if l := b.it2("session", "list"); l.code == 0 && !strings.Contains(l.stdout, last) {
					// The target teammate's pane is gone: drop it and
					// split again.
					b.forget(last)
					continue
				}
			}
			return "", fmt.Errorf("Failed to create iTerm2 split pane: %s", strings.TrimSpace(r.stderr))
		}
		m := itermCreatedPane.FindStringSubmatch(r.stdout)
		if m == nil || strings.TrimSpace(m[1]) == "" {
			return "", fmt.Errorf("Failed to parse session ID from split output: %s", strings.TrimSpace(r.stdout))
		}
		id := strings.TrimSpace(m[1])
		b.firstUsed = true
		b.sessions = append(b.sessions, id)
		return id, nil
	}
}

// forget drops a teammate session; with none left the next split starts
// from the lead again. The caller holds the lock.
func (b *itermPanes) forget(id string) {
	if i := slices.Index(b.sessions, id); i >= 0 {
		b.sessions = slices.Delete(b.sessions, i, i+1)
	}
	if len(b.sessions) == 0 {
		b.firstUsed = false
	}
}

// send runs command in the pane: Ctrl+U clears whatever the shell's
// prompt holds, then the command is typed and entered.
func (b *itermPanes) send(id, command string) error {
	for _, r := range command {
		if unicode.IsControl(r) {
			return fmt.Errorf("Refusing to send command containing control character U+%04X to terminal pane", r)
		}
	}
	var target []string
	if id != "" {
		target = []string{"-s", id}
	}
	b.it2(append(append([]string{"session", "send"}, target...), "\x15")...)
	r := b.it2(append(append([]string{"session", "run"}, target...), command)...)
	if r.code != 0 {
		return fmt.Errorf("Failed to send command to iTerm2 pane %s: %s", id, strings.TrimSpace(r.stderr))
	}
	return nil
}

// kill closes a teammate's pane.
func (b *itermPanes) kill(id string) bool {
	r := b.it2("session", "close", "-f", "-s", id)
	b.mu.Lock()
	b.forget(id)
	b.mu.Unlock()
	return r.code == 0
}

// shellQuote quotes s for a POSIX shell when it needs it.
func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("@%+=:,./-_", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// itermPanePrefix marks an iTerm2 session id among the pane ids of
// teamPanes (tmux pane ids start with "%").
const itermPanePrefix = "iterm2:"
