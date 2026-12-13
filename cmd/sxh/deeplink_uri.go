package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Deep links (knowledge 01:105), as Claude Code 2.1.337 codes them:
//
//	sxh-cli://open?q=<prompt>&cwd=<folder>&repo=<owner/repo>
//	sxh-cli://install-plugin?plugin=<name>&marketplace=<source>
//
// The operating system starts `sxh --handle-uri <uri>` for such a link
// (the handler sxh registers at start-up, deeplink_register.go). The
// handler checks the link, finds the folder (cwd, or a local clone of
// repo, or the home folder), and opens a terminal that runs sxh there
// with the prompt in the prompt box, marked as coming from a link. The
// prompt is never sent by the link: the user reviews it and presses
// Enter.
//
// Claude Code's scheme is claude-cli; sxh registers sxh-cli (the name
// read as sxh's, OWN-019) and --handle-uri reads both.

// deepLinkScheme is the scheme sxh registers.
const deepLinkScheme = "sxh-cli"

// deepLinkSchemes are the schemes --handle-uri reads.
var deepLinkSchemes = []string{deepLinkScheme, "claude-cli"}

// Claude Code's limits and forms.
const (
	deepLinkMaxQuery       = 5000
	deepLinkMaxCwd         = 4096
	deepLinkMaxMarketplace = 256
	// deepLinkMarketplace is the marketplace of an install-plugin link
	// that names none (Claude Code's official one).
	deepLinkMarketplace = "anthropics/claude-plugins-official"
)

var (
	deepLinkRepoRe      = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
	deepLinkPluginRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	deepLinkGitHubRe    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?/[A-Za-z0-9._-]+$`)
	deepLinkSourceRe    = regexp.MustCompile(`^(?:https://\w[\w.-]*(?::\d{1,5})?(?:/[\w.~:/+-]*)?|\w[\w-]{0,63}@\w[\w.-]*:[\w.~:/+-]+)$`)
	deepLinkRefRe       = regexp.MustCompile(`^\w[\w./-]{0,127}$`)
	deepLinkDotSegment  = regexp.MustCompile(`(?:^|[/:])\.\.?(?:[/:]|$)`)
	deepLinkWinAbs      = regexp.MustCompile(`^[a-zA-Z]:[/\\]`)
	deepLinkGitInstall  = regexp.MustCompile(`(?i)/(?:plugins?|marketplace)\s+i(?:nstall)?\s+(?:[^-\s]\S*)?[/:]`)
	deepLinkShellSafe   = regexp.MustCompile(`^[A-Za-z0-9 /._=-]+$`)
	deepLinkPlainBinary = regexp.MustCompile(`^[A-Za-z0-9/._-]+$`)
)

// deepLink is a parsed link.
type deepLink struct {
	action      string // open | install-plugin
	query       string
	cwd         string
	repo        string
	plugin      string
	marketplace string
}

// parseDeepLink checks a link as Claude Code's parser does (2.1.337
// `lec`), with its messages.
func parseDeepLink(uri string) (deepLink, error) {
	norm := ""
	for _, s := range deepLinkSchemes {
		switch {
		case strings.HasPrefix(uri, s+"://"):
			norm = uri
		case strings.HasPrefix(uri, s+":"):
			norm = s + "://" + strings.TrimPrefix(uri, s+":")
		}
		if norm != "" {
			break
		}
	}
	if norm == "" {
		return deepLink{}, fmt.Errorf("Invalid deep link: expected %s:// scheme, got %q", deepLinkScheme, uri)
	}
	u, err := url.Parse(norm)
	if err != nil {
		return deepLink{}, fmt.Errorf("Invalid deep link URL: %q", uri)
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return deepLink{}, fmt.Errorf("Invalid deep link URL: %q", uri)
	}
	switch host := u.Hostname(); host {
	case "install-plugin":
		if u.Fragment != "" || strings.Contains(norm, "#") {
			return deepLink{}, errors.New(`Invalid deep link: install-plugin has a raw "#"; encode a marketplace ref as %23 (marketplace=owner/repo%23v1)`)
		}
		plugin := q.Get("plugin")
		if plugin == "" {
			return deepLink{}, errors.New("Invalid deep link: install-plugin requires a plugin parameter")
		}
		if !deepLinkPluginRe.MatchString(plugin) {
			return deepLink{}, errors.New(`Invalid plugin in deep link: expected a plugin name of ASCII letters, digits, ".", "_" and "-" (at most 100 characters)`)
		}
		market := deepLinkMarketplace
		if q.Has("marketplace") {
			market = q.Get("marketplace")
		}
		if err := checkDeepLinkMarketplace(market); err != nil {
			return deepLink{}, err
		}
		return deepLink{action: "install-plugin", plugin: plugin, marketplace: market}, nil
	case "open":
	default:
		return deepLink{}, fmt.Errorf("Unknown deep link action: %q", host)
	}
	l := deepLink{action: "open", cwd: q.Get("cwd"), repo: q.Get("repo")}
	if l.cwd != "" {
		if err := checkDeepLinkCwd(l.cwd); err != nil {
			return deepLink{}, err
		}
	}
	if l.repo != "" && !deepLinkRepoRe.MatchString(l.repo) {
		return deepLink{}, fmt.Errorf(`Invalid repo in deep link: expected "owner/repo", got %q`, l.repo)
	}
	if text := strings.TrimSpace(q.Get("q")); text != "" {
		text = strings.ReplaceAll(strings.ReplaceAll(sanitizePrompt(text), "\r\n", "\n"), "\r", "\n")
		if hasControl(text, true) {
			return deepLink{}, errors.New("Deep link query contains disallowed control characters")
		}
		if n := len(utf16.Encode([]rune(text))); n > deepLinkMaxQuery {
			return deepLink{}, fmt.Errorf("Deep link query exceeds %d characters (got %d)", deepLinkMaxQuery, n)
		}
		l.query = text
	}
	// A link never fills in a plugin install from a git address.
	if deepLinkGitInstall.MatchString(l.query) {
		return deepLink{}, errors.New("A link can't fill in /plugin install with a git address. Type it yourself.")
	}
	return l, nil
}

// checkDeepLinkCwd is Claude Code's `Fil`. Its last check (a path that
// resolves through a network mount) is left to the session's own
// start-up, which refuses a folder it cannot enter.
func checkDeepLinkCwd(cwd string) error {
	if strings.HasPrefix(cwd, `\\`) || strings.HasPrefix(cwd, "//") {
		return fmt.Errorf("Invalid cwd in deep link: UNC / network paths are not supported, got %q", cwd)
	}
	for _, seg := range strings.FieldsFunc(cwd, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return fmt.Errorf("Invalid cwd in deep link: parent-directory segments are not supported, got %q", cwd)
		}
	}
	if !strings.HasPrefix(cwd, "/") && !deepLinkWinAbs.MatchString(cwd) {
		return fmt.Errorf("Invalid cwd in deep link: must be an absolute path, got %q", cwd)
	}
	if hasControl(cwd, false) {
		return errors.New("Deep link cwd contains disallowed control characters")
	}
	for _, r := range cwd {
		if r == 0x200C || r == 0x200D {
			continue
		}
		if unicode.Is(unicode.Cf, r) || r == 0x2028 || r == 0x2029 || r == 0x2800 {
			return errors.New("Deep link cwd contains invisible or bidirectional control characters")
		}
	}
	if n := len(utf16.Encode([]rune(cwd))); n > deepLinkMaxCwd {
		return fmt.Errorf("Deep link cwd exceeds %d characters (got %d)", deepLinkMaxCwd, n)
	}
	return nil
}

// checkDeepLinkMarketplace is Claude Code's `VYt`.
func checkDeepLinkMarketplace(m string) error {
	if len(m) > deepLinkMaxMarketplace {
		return fmt.Errorf("Deep link marketplace exceeds %d characters (got %d)", deepLinkMaxMarketplace, len(m))
	}
	src, ref, hasRef := strings.Cut(m, "#")
	if !hasRef {
		if at := strings.Index(src, "@"); at != -1 && !strings.Contains(src, ":") {
			src, ref, hasRef = src[:at], src[at+1:], true
		}
	}
	if strings.Contains(src, "%") {
		return errors.New("Invalid marketplace in deep link: percent-encoded characters are not allowed in the source")
	}
	if !deepLinkGitHubRe.MatchString(src) && !deepLinkSourceRe.MatchString(src) {
		return errors.New(`Invalid marketplace in deep link: expected a GitHub "owner/repo", an https:// URL, or a git SSH URL like git@host:owner/repo.git`)
	}
	if deepLinkDotSegment.MatchString(src) || strings.Contains(strings.TrimPrefix(src, "https://"), "//") {
		return errors.New(`Invalid marketplace in deep link: ".", ".." and empty path segments are not allowed`)
	}
	if hasRef && !deepLinkRefRe.MatchString(ref) {
		return errors.New(`Invalid marketplace in deep link: the git ref after "#" or "@" may only contain letters, digits, ".", "_", "-" and "/"`)
	}
	if hasRef && strings.HasPrefix(strings.ToLower(src), "anthropics/") {
		return errors.New("Invalid marketplace in deep link: an Anthropic marketplace can't be pinned to a git ref")
	}
	return nil
}

// sanitizePrompt is Claude Code's Unicode cleaning of text that comes
// from outside (2.1.337 `ikn`): compatibility forms are folded (NFKC)
// and the characters nobody sees (format, private use, unassigned
// surrogates) are dropped, so a link cannot hide instructions in its
// prompt.
func sanitizePrompt(s string) string {
	for i := 0; i < 10; i++ {
		next := strings.Map(func(r rune) rune {
			if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r) || unicode.Is(unicode.Cs, r) || r == unicode.ReplacementChar {
				return -1
			}
			return r
		}, norm.NFKC.String(s))
		if next == s {
			break
		}
		s = next
	}
	return s
}

// hasControl reports a C0 or C1 control character (newline and tab
// allowed in a prompt).
func hasControl(s string, allowNewlineTab bool) bool {
	for _, r := range s {
		if r <= 31 || (r >= 127 && r <= 159) {
			if allowNewlineTab && (r == '\n' || r == '\t') {
				continue
			}
			return true
		}
	}
	return false
}

// deepLinkLaunch is what the terminal is opened with.
type deepLinkLaunch struct {
	query     string
	cwd       string
	repo      string // set when cwd is a local clone found for the link's repo
	lastFetch time.Time
}

// plainArgs are the session's arguments for a terminal that takes an
// argument list and a working directory of its own.
func (l deepLinkLaunch) plainArgs() []string {
	args := []string{"--deep-link-origin"}
	if l.repo != "" {
		args = append(args, "--deep-link-repo="+l.repo)
		if !l.lastFetch.IsZero() {
			args = append(args, "--deep-link-last-fetch="+strconv.FormatInt(l.lastFetch.UnixMilli(), 10))
		}
	}
	if l.query != "" {
		args = append(args, "--prefill="+l.query)
	}
	return args
}

// safeArgs are the arguments for a terminal that gets one command line:
// the folder and the prompt travel as base64url, so nothing in them is
// read by a shell.
func (l deepLinkLaunch) safeArgs() []string {
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	args := []string{"--deep-link-origin"}
	if l.repo != "" {
		args = append(args, "--deep-link-repo="+l.repo)
	}
	if !l.lastFetch.IsZero() {
		args = append(args, "--deep-link-last-fetch="+strconv.FormatInt(l.lastFetch.UnixMilli(), 10))
	}
	if l.cwd != "" {
		args = append(args, "--deep-link-cwd-b64="+b64(l.cwd))
	}
	if l.query != "" {
		args = append(args, "--prefill-b64="+b64(l.query))
	}
	return args
}

// deepLinkEnv is what the handler reads of the machine; tests replace it.
type deepLinkEnv struct {
	goos     string
	getenv   func(string) string
	home     string
	exe      string
	lookPath func(string) (string, error)
	// run runs a short helper (osascript, open, mdfind, ls) and reports
	// its output and whether it succeeded.
	run func(name string, args ...string) (string, bool)
	// spawn starts the terminal detached, in cwd when given.
	spawn func(command string, args []string, cwd string) bool
	// global reads a key of the global state file.
	global func(key string) json.RawMessage
	logf   func(format string, args ...any)
}

func hostDeepLinkEnv() deepLinkEnv {
	home, _ := os.UserHomeDir()
	exe, err := os.Executable()
	if err == nil {
		if real, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = real
		}
	}
	return deepLinkEnv{
		goos: runtime.GOOS, getenv: os.Getenv, home: home, exe: exe, lookPath: exec.LookPath,
		run: func(name string, args ...string) (string, bool) {
			out, err := exec.Command(name, args...).Output()
			return string(out), err == nil
		},
		spawn: spawnDetached,
		global: func(key string) json.RawMessage {
			l := sxhhome.Default()
			if !l.Valid() {
				return nil
			}
			g, err := l.ReadGlobal()
			if err != nil || g == nil {
				return nil
			}
			return g.Extra[key]
		},
		logf: func(string, ...any) {},
	}
}

// spawnDetached starts a program of its own session with no standard
// streams. A working directory that cannot be used is tried without.
func spawnDetached(command string, args []string, cwd string) bool {
	start := func(dir string) bool {
		cmd := exec.Command(command, args...)
		cmd.Dir = dir
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if cmd.Start() != nil {
			return false
		}
		_ = cmd.Process.Release()
		return true
	}
	if start(cwd) {
		return true
	}
	return cwd != "" && start("")
}

// handleDeepLinkURI is `sxh --handle-uri <uri>` (Claude Code's
// handleDeepLinkUri): the exit status.
func handleDeepLinkURI(uri string, env deepLinkEnv, stderr io.Writer) int {
	env.logf("Handling deep link URI (%d chars)", len(uri))
	link, err := parseDeepLink(uri)
	if err != nil {
		fmt.Fprintf(stderr, "Deep link error: %s\n", err)
		return exitError
	}
	var l deepLinkLaunch
	switch link.action {
	case "open":
		l.query = link.query
		l.cwd, l.repo = resolveDeepLinkCwd(link, env)
		if l.repo != "" {
			l.lastFetch = lastFetch(l.cwd)
		}
	case "install-plugin":
		l.cwd = env.home
		l.query = "/plugin install " + link.plugin + " --marketplace " + link.marketplace
	}
	ok, err := openDeepLinkTerminal(env, l)
	if err != nil {
		fmt.Fprintf(stderr, "Deep link error: %s\n", err)
		return exitError
	}
	if !ok {
		fmt.Fprintln(stderr, "Couldn't open a terminal. Make sure a supported terminal app is installed.")
		return exitError
	}
	return exitOK
}

// resolveDeepLinkCwd is the session's folder: the link's cwd, else the
// first local clone sxh has seen of the link's repo (the global
// githubRepoPaths), else the home folder.
func resolveDeepLinkCwd(link deepLink, env deepLinkEnv) (cwd, resolvedRepo string) {
	if link.cwd != "" {
		return link.cwd, ""
	}
	if link.repo != "" {
		var paths map[string][]string
		_ = json.Unmarshal(env.global(globalRepoPaths), &paths)
		for _, p := range paths[strings.ToLower(link.repo)] {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				env.logf("Resolved repo %s → %s", link.repo, p)
				return p, link.repo
			}
		}
		env.logf("No local clone found for repo %s, falling back to home", link.repo)
	}
	return env.home, ""
}

// lastFetch is when the clone at dir last fetched: the newer FETCH_HEAD
// of its git directory and, for a linked worktree, of the common one.
func lastFetch(dir string) time.Time {
	gitDir := findGitDir(dir)
	if gitDir == "" {
		return time.Time{}
	}
	var newest time.Time
	dirs := []string{gitDir}
	if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		common := strings.TrimSpace(string(b))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitDir, common)
		}
		dirs = append(dirs, common)
	}
	for _, d := range dirs {
		if st, err := os.Stat(filepath.Join(d, "FETCH_HEAD")); err == nil && st.ModTime().After(newest) {
			newest = st.ModTime()
		}
	}
	return newest
}

// findGitDir is the git directory of the work tree that holds dir ("" when
// there is none).
func findGitDir(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		p := filepath.Join(d, ".git")
		if st, err := os.Stat(p); err == nil {
			if st.IsDir() {
				return p
			}
			if b, err := os.ReadFile(p); err == nil {
				if rest, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:"); ok {
					g := strings.TrimSpace(rest)
					if !filepath.IsAbs(g) {
						g = filepath.Join(d, g)
					}
					return g
				}
			}
			return ""
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// deepLinkTerminal is a terminal program: its name decides the
// arguments, its command is what is run.
type deepLinkTerminal struct{ name, command string }

// linuxTerminals is Claude Code's search order on Linux, after $TERMINAL
// and x-terminal-emulator.
var linuxTerminals = []string{"ghostty", "kitty", "alacritty", "wezterm", "gnome-terminal", "konsole", "xfce4-terminal", "mate-terminal", "tilix", "xterm"}

// macTerminals is Claude Code's list on macOS.
var macTerminals = []struct {
	name, bundleID, app string
	aliases             []string
}{
	{"iTerm2", "com.googlecode.iterm2", "iTerm", nil},
	{"Ghostty", "com.mitchellh.ghostty", "Ghostty", nil},
	{"Kitty", "net.kovidgoyal.kitty", "kitty", nil},
	{"Alacritty", "org.alacritty", "Alacritty", nil},
	{"WezTerm", "com.github.wez.wezterm", "WezTerm", nil},
	{"Terminal.app", "com.apple.Terminal", "Terminal", []string{"apple_terminal"}},
}

// detectTerminal finds the terminal to open (nil: none).
func detectTerminal(env deepLinkEnv) *deepLinkTerminal {
	if env.goos == "darwin" {
		return detectMacTerminal(env)
	}
	if t := env.getenv("TERMINAL"); t != "" {
		if p, err := env.lookPath(t); err == nil {
			return &deepLinkTerminal{name: filepath.Base(t), command: p}
		}
	}
	if p, err := env.lookPath("x-terminal-emulator"); err == nil {
		return &deepLinkTerminal{name: "x-terminal-emulator", command: p}
	}
	for _, t := range linuxTerminals {
		if p, err := env.lookPath(t); err == nil {
			return &deepLinkTerminal{name: t, command: p}
		}
	}
	return nil
}

// detectMacTerminal: the global deepLinkTerminal, then TERM_PROGRAM,
// then the installed apps (Spotlight, /Applications), then Terminal.
func detectMacTerminal(env deepLinkEnv) *deepLinkTerminal {
	var pref string
	_ = json.Unmarshal(env.global("deepLinkTerminal"), &pref)
	if pref != "" {
		for _, t := range macTerminals {
			if t.app == pref {
				return &deepLinkTerminal{name: t.name, command: t.app}
			}
		}
	}
	if prog := env.getenv("TERM_PROGRAM"); prog != "" {
		p := strings.ToLower(prog)
		if strings.HasSuffix(p, ".app") {
			p = strings.TrimSuffix(p, ".app")
		}
		for _, t := range macTerminals {
			match := strings.ToLower(t.app) == p || strings.ToLower(t.name) == p
			for _, a := range t.aliases {
				match = match || a == p
			}
			if match {
				return &deepLinkTerminal{name: t.name, command: t.app}
			}
		}
	}
	for _, t := range macTerminals {
		if out, ok := env.run("mdfind", `kMDItemCFBundleIdentifier == "`+t.bundleID+`"`); ok && strings.TrimSpace(out) != "" {
			return &deepLinkTerminal{name: t.name, command: t.app}
		}
	}
	for _, t := range macTerminals {
		if _, ok := env.run("ls", "/Applications/"+t.app+".app"); ok {
			return &deepLinkTerminal{name: t.name, command: t.app}
		}
	}
	return &deepLinkTerminal{name: "Terminal.app", command: "Terminal"}
}

// openDeepLinkTerminal opens the terminal with sxh in it. false: no
// terminal, or it did not start.
func openDeepLinkTerminal(env deepLinkEnv, l deepLinkLaunch) (bool, error) {
	t := detectTerminal(env)
	if t == nil {
		env.logf("No terminal emulator detected")
		return false, nil
	}
	env.logf("Launching in terminal: %s (%s)", t.name, t.command)
	if env.goos == "darwin" {
		return openMacTerminal(env, *t, l)
	}
	command, args, cwd := linuxTerminalCommand(*t, env.exe, l)
	return env.spawn(command, args, cwd), nil
}

// linuxTerminalCommand is the command line of each Linux terminal
// (Claude Code 2.1.337 `_`). A terminal sxh does not know gets
// `-e sxh …` with the folder as base64url and as its own directory.
func linuxTerminalCommand(t deepLinkTerminal, exe string, l deepLinkLaunch) (command string, args []string, cwd string) {
	plain, safe := l.plainArgs(), l.safeArgs()
	with := func(dir, noDir []string, rest []string) []string {
		head := noDir
		if l.cwd != "" {
			head = dir
		}
		return append(append(append([]string(nil), head...), exe), rest...)
	}
	switch t.name {
	case "gnome-terminal":
		args = with([]string{"--working-directory=" + l.cwd, "--"}, []string{"--"}, plain)
	case "konsole":
		args = with([]string{"--workdir", l.cwd, "-e"}, []string{"-e"}, plain)
	case "kitty":
		args = with([]string{"--directory", l.cwd}, nil, plain)
	case "wezterm":
		args = with([]string{"start", "--cwd", l.cwd, "--"}, []string{"start", "--"}, plain)
	case "alacritty":
		args = with([]string{"--working-directory", l.cwd, "-e"}, []string{"-e"}, plain)
	case "ghostty":
		args = with([]string{"--working-directory=" + l.cwd, "-e"}, []string{"-e"}, safe)
	case "xfce4-terminal", "mate-terminal":
		args = with([]string{"--working-directory=" + l.cwd, "-x"}, []string{"-x"}, plain)
	case "tilix":
		args = with([]string{"--working-directory=" + l.cwd, "-e"}, []string{"-e"}, safe)
	default:
		args = append([]string{"-e", exe}, safe...)
		cwd = l.cwd
	}
	return t.command, args, cwd
}

// macShellLine is the command line typed into iTerm or Terminal: only
// characters no shell reads, and the binary quoted when it needs it.
func macShellLine(exe string, l deepLinkLaunch) (string, error) {
	args := strings.Join(l.safeArgs(), " ")
	if !deepLinkShellSafe.MatchString(args) {
		return "", fmt.Errorf("Internal error: shell-safe args contain metacharacters: %s", args)
	}
	if deepLinkPlainBinary.MatchString(exe) {
		return exe + " " + args, nil
	}
	if strings.ContainsAny(exe, "'\\!$\n") {
		return "", fmt.Errorf("Deep-link launch unsupported: the sxh binary path %q contains a single quote, backslash, exclamation mark, dollar sign, or newline, which cannot be portably quoted for every login shell. Reinstall sxh to a path without these characters to use deep links with iTerm2 or Terminal.app.", exe)
	}
	return "'" + exe + "' " + args, nil
}

// appleString quotes s for AppleScript.
func appleString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

// openMacTerminal opens the macOS terminal (Claude Code 2.1.337 `k`);
// one that fails falls back to Terminal.app.
func openMacTerminal(env deepLinkEnv, t deepLinkTerminal, l deepLinkLaunch) (bool, error) {
	plain, safe := l.plainArgs(), l.safeArgs()
	open := func(args ...string) bool { _, ok := env.run("open", args...); return ok }
	switch t.command {
	case "iTerm":
		line, err := macShellLine(env.exe, l)
		if err != nil {
			return false, err
		}
		script := "tell application \"iTerm\"\n  if running then\n    create window with default profile\n  else\n    activate\n  end if\n  tell current session of current window\n    write text " +
			appleString(line) + "\n  end tell\nend tell"
		if _, ok := env.run("osascript", "-e", script); ok {
			return true, nil
		}
	case "Terminal":
		line, err := macShellLine(env.exe, l)
		if err != nil {
			return false, err
		}
		script := "tell application \"Terminal\"\n  do script " + appleString(line) + "\n  activate\nend tell"
		_, ok := env.run("osascript", "-e", script)
		return ok, nil
	case "Ghostty":
		a := []string{"-na", t.command, "--args", "--window-save-state=never"}
		if l.cwd != "" {
			a = append(a, "--working-directory="+l.cwd)
		}
		if open(append(append(a, "-e", env.exe), safe...)...) {
			return true, nil
		}
	case "Alacritty":
		a := []string{"-na", t.command, "--args"}
		if l.cwd != "" {
			a = append(a, "--working-directory", l.cwd)
		}
		if open(append(append(a, "-e", env.exe), plain...)...) {
			return true, nil
		}
	case "kitty":
		a := []string{"-na", t.command, "--args"}
		if l.cwd != "" {
			a = append(a, "--directory", l.cwd)
		}
		if open(append(append(a, env.exe), plain...)...) {
			return true, nil
		}
	case "WezTerm":
		a := []string{"-na", t.command, "--args", "start"}
		if l.cwd != "" {
			a = append(a, "--cwd", l.cwd)
		}
		if open(append(append(a, "--", env.exe), plain...)...) {
			return true, nil
		}
	}
	env.logf("Failed to launch %s, falling back to Terminal.app", t.name)
	return openMacTerminal(env, deepLinkTerminal{name: "Terminal.app", command: "Terminal"}, l)
}

// handleURIArg finds `--handle-uri <uri>` in the arguments, as Claude
// Code scans argv for it before anything else.
func handleURIArg(args []string) (string, bool) {
	for i, a := range args {
		if a == "--" {
			break
		}
		if a == "--handle-uri" && i+1 < len(args) && args[i+1] != "" {
			return args[i+1], true
		}
		if v, ok := strings.CutPrefix(a, "--handle-uri="); ok && v != "" {
			return v, true
		}
	}
	return "", false
}
