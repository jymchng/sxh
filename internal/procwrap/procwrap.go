// Package procwrap is Claude Code's corporate launcher (owner decision
// OWN-040): the processWrapper setting and the
// CLAUDE_CODE_PROCESS_WRAPPER environment variable (SXH_PROCESS_WRAPPER)
// name an argv prefix under which sxh starts its own long-lived
// processes, as Claude Code starts its background supervisor, the
// sessions and workers it hosts, its relaunch and its teammates:
//
//   - sxh-daemon, started by the sxh client (internal/tui/daemonlink);
//   - sxh-daemon's successor when it restarts on a new binary
//     (cmd/sxh-daemon);
//   - the pull-request watcher of /autofix-pr (a process of sxh-daemon's
//     own binary);
//   - the `sxh attach` of a teammate's tmux or iTerm2 pane.
//
// Commands sxh runs for the user or the model are not prefixed, as in
// Claude Code: shell commands (and the shim that holds them, which is a
// child of the already wrapped sxh-daemon), hooks, MCP servers and
// helpers. Neither is the sxh the user starts.
//
// The launcher must exec into the program it is given, keeping the
// environment and the open file descriptors (sxh-daemon's successor
// inherits its sockets).
//
// The rules are Claude Code 2.1.337's (bundle-2.1.337.js, the module
// that exports sH = "CLAUDE_CODE_PROCESS_WRAPPER"; the texts are still
// in bundle-2.1.346.js):
//
//   - the value is an argv list, not a shell command: either a JSON
//     array of strings (a value that starts with "["), or words split at
//     white space, where double quotes group a word and \" and \\ are
//     the only escapes inside them. An unquoted ; | & $ ( ) ` < > is an
//     error;
//   - the launcher (the first word) must be an absolute path to an
//     executable regular file, and not sxh itself;
//   - a value that cannot be used is an error: the process is not
//     started unwrapped;
//   - a self-spawn whose command already is the launcher is not
//     prefixed again;
//   - on Windows the value is ignored (the launcher must exec into the
//     program, which Windows cannot do).
//
// "Claude Code" and "claude" in the texts read "sxh" (owner decision
// OWN-019).
package procwrap

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"github.com/sxh-io/sxh/internal/envx"
)

// Env is Claude Code's name of the variable; envx pairs it with
// SXH_PROCESS_WRAPPER.
const Env = "CLAUDE_CODE_PROCESS_WRAPPER"

// State is a parsed value.
type State struct {
	// Argv is the prefix (empty: none, or unusable).
	Argv []string
	// Err says why the value cannot be used ("" = usable), starting
	// with the variable's name.
	Err string
	// PlatformIgnored: the value is set and ignored on this platform.
	PlatformIgnored bool
	// Record is the prefix as one line, for status output.
	Record string
}

func bad(reason string) State { return State{Err: Env + ": " + reason} }

// metachars are the shell metacharacters an unquoted word may not hold.
const metachars = ";|&$()`<>"

// Split turns a value into its argv list.
func Split(value string) ([]string, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return nil, nil
	}
	if strings.HasPrefix(v, "[") {
		var raw []any
		if json.Unmarshal([]byte(v), &raw) != nil {
			return nil, errors.New("value starts with `[` but is not valid JSON")
		}
		out := make([]string, 0, len(raw))
		empty := 0
		for _, e := range raw {
			s, ok := e.(string)
			if !ok {
				return nil, errors.New("JSON form must be an array of strings")
			}
			if s == "" {
				empty++
			}
			out = append(out, s)
		}
		if empty > 0 {
			if empty == len(out) {
				return nil, nil
			}
			return nil, errors.New("the JSON array contains an empty element — remove it, or fill in the value it was a placeholder for")
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	}
	var out []string
	var cur strings.Builder
	has, quoted := false, false
	rs := []rune(v)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		if quoted {
			switch {
			case c == '\\' && i+1 < len(rs) && (rs[i+1] == '"' || rs[i+1] == '\\'):
				i++
				cur.WriteRune(rs[i])
			case c == '"':
				quoted = false
			default:
				cur.WriteRune(c)
			}
			continue
		}
		if c == '"' {
			quoted, has = true, true
			continue
		}
		if unicode.IsSpace(c) {
			if has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
			continue
		}
		if strings.ContainsRune(metachars, c) {
			return nil, errors.New("the value contains an unquoted shell metacharacter (one of ; | & $ ( ) ` < >) — it is an argv list, not a shell command")
		}
		cur.WriteRune(c)
		has = true
	}
	if quoted {
		return nil, errors.New("unterminated double quote")
	}
	if has {
		out = append(out, cur.String())
	}
	empty := 0
	for _, s := range out {
		if s == "" {
			empty++
		}
	}
	if empty > 0 {
		if empty == len(out) {
			return nil, nil
		}
		return nil, errors.New("the value contains an empty `\"\"` token — remove it, or fill in the value it was a placeholder for")
	}
	return out, nil
}

// goos is runtime.GOOS (a variable for the tests).
var goos = runtime.GOOS

// ownPaths lists sxh's own launch paths: this binary, and the sxh and
// sxh-daemon beside it.
var ownPaths = func() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	dir := filepath.Dir(exe)
	return []string{exe, filepath.Join(dir, "sxh"), filepath.Join(dir, "sxh-daemon")}
}

// Parse checks a value. "" is the empty State.
func Parse(value string) State {
	if value == "" {
		return State{}
	}
	if goos == "windows" {
		return State{PlatformIgnored: true}
	}
	argv, err := Split(value)
	if err != nil {
		return bad(err.Error())
	}
	if len(argv) == 0 {
		return bad("the value is set but contains no launcher — unset the variable to run without one, or set it to the absolute path of your launcher")
	}
	launcher := argv[0]
	for _, own := range ownPaths() {
		if launcher == own {
			return bad("launcher `" + launcher + "` is sxh's own launch path — point " + Env + " at your launcher, not at sxh")
		}
	}
	if !filepath.IsAbs(launcher) {
		return bad("the launcher must be an absolute path, not a bare name resolved via PATH")
	}
	st, err := os.Stat(launcher)
	if err != nil {
		return bad("launcher `" + launcher + "` does not exist or is not readable")
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return bad("launcher `" + launcher + "` is not an executable regular file")
	}
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = a
		if strings.ContainsFunc(a, func(r rune) bool { return unicode.IsSpace(r) || r == '"' }) {
			b, _ := json.Marshal(a)
			parts[i] = string(b)
		}
	}
	return State{Argv: argv, Record: strings.Join(parts, " ")}
}

var (
	memoMu    sync.Mutex
	memoRaw   string
	memoState State
)

// Current is the state of the process environment's value. The parse is
// kept while the value does not change, except an error, which is
// checked again (the launcher may have been restored).
func Current() State {
	raw := envx.Get(Env)
	if raw == "" {
		return State{}
	}
	memoMu.Lock()
	defer memoMu.Unlock()
	if raw == memoRaw && memoState.Err == "" {
		return memoState
	}
	memoRaw, memoState = raw, Parse(raw)
	return memoState
}

// Warning is the line to log for a value that is set and not applied
// ("" = nothing to say).
func (s State) Warning() string {
	switch {
	case s.Err != "":
		return Env + " is set but can't be used — self-spawns that require it will refuse to start rather than run unwrapped: " + s.Err
	case s.PlatformIgnored:
		return Env + " is set but ignored on Windows — the launcher must exec into sxh, which Windows can't do; sessions run unwrapped"
	}
	return ""
}

// runnable reports whether the launcher is still an executable file.
func (s State) runnable() bool {
	if len(s.Argv) == 0 {
		return true
	}
	st, err := os.Stat(s.Argv[0])
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}

// Problem says why sxh's own processes cannot be started under the
// launcher now ("" = they can): the value's error, or a launcher that
// was deleted or is no longer executable.
func (s State) Problem() string {
	if s.Err != "" {
		return s.Err
	}
	if !s.runnable() {
		return Env + ": launcher `" + s.Argv[0] + "` was deleted or is not executable — restore it (or fix the setting)"
	}
	return ""
}

// Error is a refused self-spawn.
type Error struct{ Text string }

func (e *Error) Error() string { return e.Text }

// Suffixes of a refusal, by what was being started (Claude Code's
// texts).
const (
	// ForBackground: the daemon and the processes it starts.
	ForBackground = "; background sessions are not started unwrapped"
	// ForRestart: the daemon's restart on a new binary.
	ForRestart = ", then retry; this session was left running"
	// ForTeammate: a teammate's pane.
	ForTeammate = " — the teammate is not started unwrapped; fix the launcher setting, then retry"
)

// Wrap prefixes argv (a command line of sxh's own) with the launcher of
// the process environment. Without a launcher, or when argv already
// starts with it, argv is returned as it is. A value that cannot be
// used is an error, with suffix saying what was not started.
func Wrap(argv []string, suffix string) ([]string, error) {
	return Current().Wrap(argv, suffix)
}

// Wrap is the package's Wrap for a given state.
func (s State) Wrap(argv []string, suffix string) ([]string, error) {
	if p := s.Problem(); p != "" {
		if s.Err != "" && suffix != ForTeammate {
			// Claude Code reports a misconfigured value as it is,
			// except for a teammate.
			suffix = ""
		}
		return nil, &Error{Text: p + suffix}
	}
	if len(s.Argv) == 0 || (len(argv) > 0 && argv[0] == s.Argv[0]) {
		return argv, nil
	}
	return append(append([]string{}, s.Argv...), argv...), nil
}

// Materialize puts the processWrapper setting into the process
// environment, under both names, unless the environment already names a
// launcher: the variable takes precedence when set, and the processes
// started from here inherit the launcher.
func Materialize(setting string) {
	if setting == "" || envx.Get(Env) != "" {
		return
	}
	for _, kv := range envx.Pair(Env, setting) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			_ = os.Setenv(k, v)
		}
	}
}
