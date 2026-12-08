package app

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// /terminal-setup (TERM-19) as Claude Code 2.1.337's (sCc, module
// termmod): the outcome is a text kept under the command (a user
// record). Terminals with native Shift+Enter (Ghostty, Kitty, iTerm2,
// WezTerm, Warp, Windows Terminal 1.25+) need nothing, iTerm2 gets its
// clipboard access turned on for /copy; VS Code, Cursor and Devin Desktop
// get a Shift+Enter key binding, faster scrolling and GPU acceleration
// off; Alacritty and Zed a Shift+Enter key binding; Apple Terminal
// "Use Option as Meta key" and no audible bell. Each file changed is
// backed up first (<file>.<hex>.bak). Other terminals get Claude Code's
// "Terminal setup can't run from …" text. "Claude Code" reads "sxh".

// tsRun runs a helper program (defaults, PlistBuddy, killall); tests
// replace it. It returns the trimmed stdout and the exit code (-1 when
// it could not run).
var tsRun = func(name string, args ...string) (string, int) {
	out, err := exec.Command(name, args...).Output() //nolint:gosec // fixed programs
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return strings.TrimSpace(string(out)), ee.ExitCode()
	case err != nil:
		return "", -1
	}
	return strings.TrimSpace(string(out)), 0
}

// tsGOOS is runtime.GOOS (tests replace it).
var tsGOOS = runtime.GOOS

// macOSMajor is the macOS major version (0 when unknown).
var macOSMajor = func() int {
	v, code := tsRun("sw_vers", "-productVersion")
	if code != 0 {
		return 0
	}
	n, _ := strconv.Atoi(strings.SplitN(v, ".", 2)[0])
	return n
}

// nativeTerminals are the terminals with native Shift+Enter (dt).
var nativeTerminals = map[string]string{
	"ghostty": "Ghostty", "kitty": "Kitty", "iTerm.app": "iTerm2", "WezTerm": "WezTerm",
	"WarpTerminal": "Warp", "windows-terminal": "Windows Terminal",
}

// describeTerminals name the terminals of the description (i4n).
var describeTerminals = map[string]string{
	"ghostty": "Ghostty", "kitty": "Kitty", "WarpTerminal": "Warp", "WezTerm": "WezTerm",
	"windows-terminal": "Windows Terminal 1.25 or later",
}

// installTerminals get a Shift+Enter key binding (Fn).
var installTerminals = []string{"vscode", "cursor", "windsurf", "alacritty", "zed"}

func init() {
	commands.Register(&commands.Command{
		Name:        "terminal-setup",
		Description: "Set up Shift+Enter for newlines",
		Describe: func(h commands.Host) string {
			m := modelOf(h)
			if m == nil {
				return "Set up Shift+Enter for newlines"
			}
			return terminalSetupDescription(m.tsEnv())
		},
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			text, err := m.terminalSetup()
			if err != nil {
				return m.record("terminal-setup", "", err.Error(), recStderr, noticeFallback(err.Error()))
			}
			return m.record("terminal-setup", "", text, recUser, noticeFallback(text))
		},
	})
}

// tsEnvT is what /terminal-setup reads of the environment.
type tsEnvT struct {
	get      func(string) string
	terminal string // Claude Code's env.terminal ("" = null)
	goos     string
	home     string
	kitty    bool // the kitty keyboard protocol answered
}

func (m *Model) tsEnv() tsEnvT {
	get := func(k string) string { v, _ := m.getenv(k); return v }
	home := m.o.Term.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	supported, _ := m.KeyDisambiguation()
	return tsEnvT{get: get, terminal: detectTerminal(get), goos: tsGOOS, home: home, kitty: supported || m.o.Term.KittyKeys}
}

// detectTerminal is Claude Code 2.1.337's terminal detection (RE).
func detectTerminal(get func(string) string) string {
	if get("CURSOR_TRACE_ID") != "" {
		return "cursor"
	}
	ask := strings.ToLower(get("VSCODE_GIT_ASKPASS_MAIN"))
	switch {
	case strings.Contains(ask, "cursor"):
		return "cursor"
	case isDevinPath(ask):
		return "windsurf"
	case strings.Contains(ask, "antigravity"):
		return "antigravity"
	}
	if b := strings.ToLower(get("__CFBundleIdentifier")); b != "" {
		switch {
		case strings.Contains(b, "vscodium"):
			return "codium"
		case strings.Contains(b, "windsurf") || strings.Contains(b, "devin"):
			return "windsurf"
		case strings.Contains(b, "com.google.android.studio"):
			return "androidstudio"
		}
		for _, j := range []string{"pycharm", "intellij", "webstorm", "phpstorm", "rubymine", "clion", "goland", "rider", "datagrip", "appcode", "dataspell", "aqua", "gateway", "fleet", "jetbrains", "androidstudio"} {
			if strings.Contains(b, j) {
				return j
			}
		}
	}
	switch {
	case get("VisualStudioVersion") != "":
		return "visualstudio"
	case get("TERMINAL_EMULATOR") == "JetBrains-JediTerm":
		return "pycharm"
	case get("TERM") == "xterm-ghostty":
		return "ghostty"
	case strings.Contains(get("TERM"), "kitty"):
		return "kitty"
	}
	if tp := get("TERM_PROGRAM"); tp != "" {
		l := strings.ToLower(tp)
		if l == "devin" || l == "devin desktop" || l == "devin-desktop" {
			return "windsurf"
		}
		return tp
	}
	for _, c := range []struct{ env, name string }{
		{"TMUX", "tmux"}, {"STY", "screen"}, {"KONSOLE_VERSION", "konsole"}, {"GNOME_TERMINAL_SERVICE", "gnome-terminal"},
		{"XTERM_VERSION", "xterm"}, {"VTE_VERSION", "vte-based"}, {"TERMINATOR_UUID", "terminator"},
		{"KITTY_WINDOW_ID", "kitty"}, {"ALACRITTY_LOG", "alacritty"}, {"TILIX_ID", "tilix"}, {"WT_SESSION", "windows-terminal"},
	} {
		if get(c.env) != "" {
			return c.name
		}
	}
	if get("SESSIONNAME") != "" && get("TERM") == "cygwin" {
		return "cygwin"
	}
	if ms := get("MSYSTEM"); ms != "" {
		return strings.ToLower(ms)
	}
	if get("ConEmuANSI") != "" || get("ConEmuPID") != "" || get("ConEmuTask") != "" {
		return "conemu"
	}
	if d := get("WSL_DISTRO_NAME"); d != "" {
		return "wsl-" + d
	}
	if get("SSH_CONNECTION") != "" || get("SSH_CLIENT") != "" || get("SSH_TTY") != "" {
		return "ssh-session"
	}
	if t := get("TERM"); t != "" {
		switch {
		case strings.Contains(t, "alacritty"):
			return "alacritty"
		case strings.Contains(t, "rxvt"):
			return "rxvt"
		case strings.Contains(t, "termite"):
			return "termite"
		}
		return t
	}
	return ""
}

func isDevinPath(p string) bool {
	return strings.Contains(p, "windsurf") || strings.Contains(p, "devin.app") || strings.Contains(p, "devin desktop") ||
		strings.Contains(p, "devin-desktop") || strings.Contains(p, "appdata/local/devin/") || strings.Contains(p, "appdata/local/programs/devin/") ||
		strings.Contains(p, `appdata\local\devin\`) || strings.Contains(p, `appdata\local\programs\devin\`)
}

// itermHosted is Claude Code's "running in iTerm2" check.
func (e tsEnvT) itermHosted() bool {
	return e.get("__CFBundleIdentifier") == "com.googlecode.iterm2" &&
		(e.terminal == "iTerm.app" || e.terminal == "tmux" || e.terminal == "screen" || e.terminal == "")
}

// oldWindowsTerminal is Hn: Windows Terminal without the kitty keyboard
// protocol (before 1.25).
func (e tsEnvT) oldWindowsTerminal() bool { return e.terminal == "windows-terminal" && !e.kitty }

// ideTasks is E0n.
func (e tsEnvT) ideTasks() []string {
	switch e.terminal {
	case "vscode", "cursor", "windsurf":
		return []string{"shiftEnter", "scrolling", "gpuOff"}
	}
	return []string{"shiftEnter"}
}

// canInstall is msn.
func (e tsEnvT) canInstall() bool {
	if e.goos == "darwin" && e.terminal == "Apple_Terminal" {
		return true
	}
	switch e.terminal {
	case "vscode", "cursor", "windsurf", "alacritty", "zed":
		return true
	}
	return false
}

// oldMacOS is Xft: macOS before 27 (Shift+Return is not a newline).
func oldMacOS() bool { return macOSMajor() < 27 }

// terminalSetupDescription is the command's description getter.
func terminalSetupDescription(e tsEnvT) string {
	if e.terminal == "Apple_Terminal" {
		if oldMacOS() {
			return `Turn on "Use Option as Meta key" for Option+Enter newlines and turn off the audible bell (stays on in screen-reader mode)`
		}
		return "Turn off the audible bell (it stays on in screen-reader mode)"
	}
	if n, ok := describeTerminals[e.terminal]; ok {
		return "Check terminal setup (Shift+Enter already works in " + n + ")"
	}
	if e.itermHosted() {
		return "Turn on iTerm2 clipboard access for /copy"
	}
	for _, t := range e.ideTasks() {
		if t == "gpuOff" {
			return "Set up Shift+Enter for newlines and faster scrolling, and turn off GPU acceleration to prevent garbled text"
		}
	}
	return "Set up Shift+Enter for newlines"
}

// itermClipboardSteps is Claude Code's manual iTerm2 path (Dn).
const itermClipboardSteps = "iTerm2 → Settings → General → Selection → check \"Applications in terminal may access clipboard\""

// terminalSetup runs the command and returns its text; an error is a
// failure Claude Code throws.
func (m *Model) terminalSetup() (string, error) {
	e := m.tsEnv()
	var tmuxBlock string
	if e.get("TERM_PROGRAM") == "tmux" {
		tmuxBlock = "Inside tmux, Shift+Enter also needs these lines in ~/.tmux.conf:\n" +
			"  set -s extended-keys on\n" +
			"  set -as terminal-features 'xterm*:extkeys'\n" +
			"Then run tmux source-file ~/.tmux.conf, detach and reattach, and restart sxh."
	}
	h := tmuxBlock
	if h == "" {
		h = "No configuration needed. Just use Shift+Enter to add newlines."
	}
	if e.goos == "darwin" && e.itermHosted() {
		return itermClipboard() + "Shift+Enter is natively supported in iTerm2.\n\n" + h, nil
	}
	if e.oldWindowsTerminal() {
		return "Shift+Enter needs Windows Terminal 1.25 or later, and this looks like an older version.\n\n" +
			"To add a newline here, press Ctrl+J, or type a backslash and press Enter. For Shift+Enter, update Windows Terminal, or install Windows Terminal Preview if no update reaches 1.25.", nil
	}
	if n, ok := nativeTerminals[e.terminal]; ok {
		return "Shift+Enter is natively supported in " + n + ".\n\n" + h, nil
	}
	if !e.canInstall() {
		t := e.terminal
		if t == "" {
			t = "your current terminal"
		}
		mac := ""
		if e.goos == "darwin" {
			mac = "   • macOS: Apple Terminal\n"
		}
		s := "Terminal setup can't run from " + t + ".\n\n" +
			"This command sets up Shift+Enter for multi-line prompts.\n" +
			"You can already use backslash (\\\\) + return to add newlines.\n\n" +
			"To set up the shortcut (optional):\n" +
			"1. Exit tmux/screen temporarily\n" +
			"2. Run /terminal-setup directly in one of these terminals:\n" +
			mac +
			"   • IDE: VSCode, Cursor, Devin Desktop, Zed\n" +
			"   • Other: Alacritty\n" +
			"3. Return to tmux/screen - settings will persist\n\n" +
			"iTerm2, WezTerm, Ghostty, Kitty, Warp, and Windows Terminal support Shift+Enter natively."
		if tmuxBlock != "" {
			s += "\n\n" + tmuxBlock
		}
		if e.get("LC_TERMINAL") == "iTerm2" {
			s += "\n\nYou seem to be connected from iTerm2 on another computer. For /copy to reach your clipboard there, on that computer open:\n" + itermClipboardSteps
		}
		return s, nil
	}
	return installTerminalSetup(e)
}

// itermClipboard turns on iTerm2's clipboard access (wmc).
func itermClipboard() string {
	if v, code := tsRun("defaults", "read", "com.googlecode.iterm2", "AllowClipboardAccess"); code == 0 && v == "1" {
		return "iTerm2 clipboard access is already on\n\n"
	}
	if _, code := tsRun("defaults", "write", "com.googlecode.iterm2", "AllowClipboardAccess", "-bool", "true"); code != 0 {
		return "Couldn't update iTerm2 clipboard setting.\n" + itermClipboardSteps + "\n\n"
	}
	return "Turned on \"Applications in terminal may access clipboard\" in iTerm2\n" +
		"Restart iTerm2 for this to take effect. Undo: defaults write com.googlecode.iterm2 AllowClipboardAccess -bool false\n\n"
}

// installTerminalSetup is LFs: the installers of the terminal, then the
// global-state flags Claude Code keeps.
func installTerminalSetup(e tsEnvT) (string, error) {
	var out string
	installed := true
	switch e.terminal {
	case "Apple_Terminal":
		s, err := appleTerminalSetup(e)
		if err != nil {
			return "", err
		}
		out = s
	case "vscode", "cursor", "windsurf":
		ide := ideName(e.terminal)
		for _, t := range e.ideTasks() {
			var s string
			var err error
			switch t {
			case "shiftEnter":
				s, err = ideShiftEnter(e, ide)
			case "scrolling":
				s = ideSetting(e, ide, scrollKey, "3", "", scrollHint(ide))
			case "gpuOff":
				s = ideSetting(e, ide, gpuKey, `"off"`, ide+" GPU acceleration already off; leaving as-is", gpuHint(ide))
			}
			if err != nil {
				return "", err
			}
			out += s
		}
	case "alacritty":
		s, err := alacrittySetup(e)
		if err != nil {
			return "", err
		}
		out = s
	case "zed":
		s, ok, err := zedSetup(e)
		if err != nil {
			return "", err
		}
		out, installed = s, ok
	}
	recordTerminalSetup(e.terminal, installed)
	return out, nil
}

// recordTerminalSetup keeps Claude Code's global-state flags
// (shiftEnterKeyBindingInstalled, optionAsMetaKeyInstalled) in ~/.sxh.json.
func recordTerminalSetup(terminal string, installed bool) {
	key := ""
	switch {
	case installed && contains(installTerminals, terminal):
		key = "shiftEnterKeyBindingInstalled"
	case terminal == "Apple_Terminal":
		key = "optionAsMetaKeyInstalled"
	}
	if key == "" || (testing.Testing() && !sxhhome.Overridden()) {
		return
	}
	if l := sxhhome.Default(); l.Valid() {
		_ = l.UpdateGlobal(func(g *sxhhome.Global) error {
			if g.Extra == nil {
				g.Extra = map[string]json.RawMessage{}
			}
			g.Extra[key] = json.RawMessage("true")
			return nil
		})
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ideName is Kn.
func ideName(terminal string) string {
	switch terminal {
	case "vscode":
		return "VSCode"
	case "cursor":
		return "Cursor"
	case "windsurf":
		return "Devin Desktop"
	}
	return ""
}

// remoteIDE is YXn: a VS Code family remote (server) session.
func (e tsEnvT) remoteIDE() bool {
	for _, v := range []string{e.get("VSCODE_GIT_ASKPASS_MAIN"), e.get("PATH")} {
		for _, s := range []string{".vscode-server", ".cursor-server", ".windsurf-server", ".devin-server"} {
			if strings.Contains(v, s) {
				return true
			}
		}
	}
	return false
}

// ideUserDir is the editor's User folder (Un.pathFor).
func ideUserDir(e tsEnvT, ide string) string {
	dir := func(name string) string {
		switch e.goos {
		case "windows":
			return filepath.Join(e.home, "AppData", "Roaming", name, "User")
		case "darwin":
			return filepath.Join(e.home, "Library", "Application Support", name, "User")
		}
		return filepath.Join(e.home, ".config", name, "User")
	}
	switch ide {
	case "VSCode":
		return dir("Code")
	case "Devin Desktop":
		if d := dir("Devin"); dirExists(d) {
			return d
		}
		return dir("Windsurf")
	}
	return dir(ide)
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// backupPath is "<file>.<8 hex>.bak".
func backupPath(p string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return p + "." + hex.EncodeToString(b[:]) + ".bak"
}

func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o600)
}

const shiftEnterBindingJSON = "[\n  {\n    \"key\": \"shift+enter\",\n    \"command\": \"workbench.action.terminal.sendSequence\",\n    \"args\": { \"text\": \"\\\\u001b\\\\r\" },\n    \"when\": \"terminalFocus\"\n  }\n]"

// ideShiftEnter installs the VS Code family's terminal Shift+Enter
// binding (qr).
func ideShiftEnter(e tsEnvT, ide string) (string, error) {
	if e.remoteIDE() {
		return "Can't install keybindings from a remote " + ide + " session.\n\n" +
			ide + " keybindings must be installed on your local machine, not the remote server.\n\n" +
			"To install the Shift+Enter keybinding:\n" +
			"1. Open " + ide + " on your local machine (not connected to remote)\n" +
			"2. Open the Command Palette (Cmd/Ctrl+Shift+P) → \"Preferences: Open Keyboard Shortcuts (JSON)\"\n" +
			"3. Add this keybinding (the file must be a JSON array):\n\n" +
			strings.ReplaceAll(shiftEnterBindingJSON, `\\`, `\`) + "\n", nil
	}
	dir := ideUserDir(e, ide)
	p := filepath.Join(dir, "keybindings.json")
	fail := errors.New("Couldn't install the " + ide + " terminal Shift+Enter key binding")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fail
	}
	raw, err := os.ReadFile(p)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fail
	}
	var list []map[string]any
	if exists {
		_ = json.Unmarshal(keymap.StripComments(raw), &list)
		b := backupPath(p)
		if err := copyFile(p, b); err != nil {
			return "Couldn't back up your " + ide + " terminal keybindings, so they weren't changed.\nSee " + p + "\nBackup path: " + b + "\n", nil
		}
	}
	for _, kb := range list {
		if kb["key"] == "shift+enter" && kb["command"] == "workbench.action.terminal.sendSequence" && kb["when"] == "terminalFocus" {
			args, _ := kb["args"].(map[string]any)
			if args != nil && args["text"] == "\x1b\r" {
				return ide + " terminal Shift+Enter key binding already configured\nSee " + p + "\n", nil
			}
			return ide + " already has a Shift+Enter terminal binding with different args; leaving it as-is.\nSee " + p + "\n", nil
		}
	}
	entry := map[string]any{"key": "shift+enter", "command": "workbench.action.terminal.sendSequence",
		"args": map[string]any{"text": "\x1b\r"}, "when": "terminalFocus"}
	if err := os.WriteFile(p, []byte(jsoncAppend(string(raw), entry, 4)), 0o644); err != nil {
		return "", fail
	}
	return "Installed " + ide + " terminal Shift+Enter key binding\nSee " + p + "\n", nil
}

// jsonIndent marshals v with indent spaces, without HTML escaping.
func jsonIndent(v any, prefix string, indent int) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent(prefix, strings.Repeat(" ", indent))
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// jsoncAppend adds entry to the JSON(C) array text (scc): a new array
// when the text is empty or not an array, else the entry inserted
// before the closing bracket, comments kept.
func jsoncAppend(text string, entry any, indent int) string {
	var list []any
	if strings.TrimSpace(text) == "" || json.Unmarshal(keymap.StripComments([]byte(text)), &list) != nil {
		return jsonIndent([]any{entry}, "", indent)
	}
	end := strings.LastIndex(text, "]")
	pad := strings.Repeat(" ", indent)
	item := pad + jsonIndent(entry, pad, indent)
	head := strings.TrimRight(text[:end], " \t\r\n")
	sep := ",\n"
	if len(list) == 0 || strings.HasSuffix(head, "[") {
		sep = "\n"
	}
	return head + sep + item + "\n" + text[end:]
}

// jsoncSet sets key to the JSON value in a JSON(C) object text (HSl),
// comments kept. ok is false when the text is not an object.
func jsoncSet(text, key, value string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		text = "{}"
	}
	var obj map[string]any
	if json.Unmarshal(keymap.StripComments([]byte(text)), &obj) != nil || obj == nil {
		return text, false
	}
	if _, has := obj[key]; has {
		re := regexp.MustCompile(`(` + regexp.QuoteMeta(strconv.Quote(key)) + `\s*:\s*)("(?:[^"\\]|\\.)*"|[^,}\s]+)`)
		if loc := re.FindStringSubmatchIndex(text); loc != nil {
			return text[:loc[4]] + value + text[loc[5]:], true
		}
		return text, false
	}
	end := strings.LastIndex(text, "}")
	head := strings.TrimRight(text[:end], " \t\r\n")
	sep := ",\n"
	if len(obj) == 0 || strings.HasSuffix(head, "{") {
		sep = "\n"
	}
	return head + sep + "    " + strconv.Quote(key) + ": " + value + "\n" + text[end:], true
}

const (
	scrollKey = "terminal.integrated.mouseWheelScrollSensitivity"
	gpuKey    = "terminal.integrated.gpuAcceleration"
)

func scrollHint(ide string) string {
	return "For smoother scrolling, set \"" + scrollKey + "\": 3 in " + ide + " settings."
}

func gpuHint(ide string) string {
	return "To fix garbled text, set \"" + gpuKey + "\": \"off\" in " + ide + " settings (undo: set it back to \"auto\")."
}

// ideSetting sets one editor setting (Yr for the scroll sensitivity,
// kmc for GPU acceleration). already is the text when the setting is
// already right ("" = the scroll setting's: any value is kept).
func ideSetting(e tsEnvT, ide, key, value, already, hint string) string {
	if e.remoteIDE() {
		return hint + "\n"
	}
	p := filepath.Join(ideUserDir(e, ide), "settings.json")
	raw, err := os.ReadFile(p)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "Couldn't update " + ide + " settings.json.\n" + hint + "\n"
	}
	text := string(raw)
	if !exists {
		text = "{}"
	}
	var obj map[string]any
	if json.Unmarshal(keymap.StripComments([]byte(text)), &obj) != nil || obj == nil {
		return ide + " settings.json isn't a JSON object; not modifying it.\n" + hint + "\n"
	}
	if cur, ok := obj[key]; ok {
		if already == "" {
			return ide + " " + key + " already set; leaving as-is\nSee " + p + "\n"
		}
		if cur == "off" {
			return already + "\nSee " + p + "\n"
		}
	}
	next, ok := jsoncSet(text, key, value)
	if !ok || next == text {
		return "Couldn't update " + ide + " settings.json.\n" + hint + "\n"
	}
	if exists {
		if err := copyFile(p, backupPath(p)); err != nil {
			return "Couldn't back up " + ide + " settings.json; not modifying it.\n" + hint + "\n"
		}
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(next), 0o644); err != nil {
		return "Couldn't update " + ide + " settings.json.\n" + hint + "\n"
	}
	if key == gpuKey {
		return "Turned off " + ide + " GPU acceleration to fix garbled text\n" +
			"Reload the " + ide + " window to apply. Undo: set \"" + gpuKey + "\" back to \"auto\".\nSee " + p + "\n"
	}
	return "Set " + ide + " terminal scroll sensitivity to 3\nSee " + p + "\n"
}

// alacrittySetup appends the Shift+Enter binding to alacritty.toml (Jr).
func alacrittySetup(e tsEnvT) (string, error) {
	var paths []string
	if x := e.get("XDG_CONFIG_HOME"); x != "" {
		paths = append(paths, filepath.Join(x, "alacritty", "alacritty.toml"))
	} else {
		paths = append(paths, filepath.Join(e.home, ".config", "alacritty", "alacritty.toml"))
	}
	if e.goos == "windows" {
		if a := e.get("APPDATA"); a != "" {
			paths = append(paths, filepath.Join(a, "alacritty", "alacritty.toml"))
		}
	}
	p, text, exists := "", "", false
	for _, c := range paths {
		b, err := os.ReadFile(c)
		if err == nil {
			p, text, exists = c, string(b), true
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", errors.New("Couldn't install the Alacritty Shift+Enter key binding")
		}
	}
	if p == "" {
		p = paths[0]
	}
	fail := errors.New("Couldn't install the Alacritty Shift+Enter key binding")
	if exists {
		if strings.Contains(text, `mods = "Shift"`) && strings.Contains(text, `key = "Return"`) {
			return "Alacritty Shift+Enter key binding already configured\nSee " + p + "\n", nil
		}
		b := backupPath(p)
		if err := copyFile(p, b); err != nil {
			return "Couldn't back up your Alacritty config, so nothing was changed.\nSee " + p + "\nBackup path: " + b + "\n", nil
		}
	} else if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", fail
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += "\n[[keyboard.bindings]]\nkey = \"Return\"\nmods = \"Shift\"\nchars = \"\\u001B\\r\"\n"
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		return "", fail
	}
	return "Installed Alacritty Shift+Enter key binding\nRestart Alacritty if Shift+Enter doesn't work yet\nSee " + p + "\n", nil
}

// zedBlock is the Zed keymap block of Claude Code.
const zedBlock = `{ "context": "Terminal", "bindings": { "shift-enter": ["terminal::SendText", "\u001b\r"] } }`

// zedSetup adds the Shift+Enter binding to Zed's keymap.json (Xr).
func zedSetup(e tsEnvT) (string, bool, error) {
	dir := filepath.Join(e.home, ".config", "zed")
	if x := e.get("XDG_CONFIG_HOME"); x != "" && e.goos == "linux" {
		dir = filepath.Join(x, "zed")
	}
	f := filepath.Join(dir, "keymap.json")
	see := "See " + f
	manual := "To add the binding yourself, add this block to the keymap array in " + f + ":\n" + zedBlock
	installedMsg := "Installed Zed Shift+Enter key binding\n" + see + "\n"
	symlink := "Your Zed keymap is a symbolic link, so it was left unchanged."
	then := "Then run /terminal-setup."
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false, errors.New("Couldn't install the Zed Shift+Enter key binding")
	}
	fi, lerr := os.Lstat(f)
	isLink := lerr == nil && fi.Mode()&fs.ModeSymlink != 0
	raw, err := os.ReadFile(f)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "Couldn't read your Zed keymap, so it was left unchanged.\n" + manual + "\n", false, nil
	}
	if err != nil && lerr == nil && !isLink {
		return "Couldn't read your Zed keymap, so it was left unchanged.\n" + manual + "\n", false, nil
	}
	binding := []any{"terminal::SendText", "\x1b\r"}
	block := map[string]any{"context": "Terminal", "bindings": map[string]any{"shift-enter": binding}}
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		if isLink {
			return symlink + "\nTo add the binding yourself, put this in " + f + ":\n[" + zedBlock + "]\n" + then + "\n", false, nil
		}
		if werr := os.WriteFile(f, []byte(jsonIndent([]any{block}, "", 2)+"\n"), 0o644); werr != nil {
			return "", false, errors.New("Couldn't install the Zed Shift+Enter key binding")
		}
		return installedMsg, true, nil
	}
	var list []any
	if json.Unmarshal(keymap.StripComments(raw), &list) != nil {
		return "Your Zed keymap isn't a readable list of keybindings, so it was left unchanged.\n" + manual + "\n", false, nil
	}
	for _, it := range list {
		if b, ok := it.(map[string]any); ok && b["context"] == "Terminal" {
			if bs, ok := b["bindings"].(map[string]any); ok {
				if _, has := bs["shift-enter"]; has {
					return "Zed Shift+Enter key binding already configured\n" + see + "\n", true, nil
				}
			}
		}
	}
	if isLink {
		return symlink + "\n" + manual + "\n" + then + "\n", false, nil
	}
	if err := copyFile(f, backupPath(f)); err != nil {
		return "Couldn't back up your Zed keymap; not modifying it.\n" + manual + "\n", false, nil
	}
	next := jsoncAppend(string(raw), block, 2)
	var check []any
	if json.Unmarshal(keymap.StripComments([]byte(next)), &check) != nil {
		return "Couldn't update your Zed keymap, so it was left unchanged.\n" + manual + "\n", false, nil
	}
	if err := os.WriteFile(f, []byte(next), 0o644); err != nil {
		return "", false, errors.New("Couldn't install the Zed Shift+Enter key binding")
	}
	return installedMsg, true, nil
}

// appleTerminalOptionNote is Claude Code's NFs.
const appleTerminalOptionNote = "With it on, the Option key no longer types characters such as é, or on some keyboard layouts @, |, [, ], {, } and backslash. To undo it, uncheck \"Use Option as Meta key\" in Terminal → Settings → Profiles → Keyboard, for your default and startup profiles."

// appleTerminalSetup turns on Option as Meta and turns off the audible
// bell in Terminal.app's default and startup profiles (Zr).
func appleTerminalSetup(e tsEnvT) (string, error) {
	needMeta := oldMacOS()
	plist := filepath.Join(e.home, "Library", "Preferences", "com.apple.Terminal.plist")
	backup := plist + ".bak"
	backedUp := false
	failText := `Couldn't enable "Use Option as Meta key" in Terminal.app.`
	if !needMeta {
		failText = "Couldn't disable the audible bell in Terminal.app."
	}
	restore := func() error {
		if !backedUp {
			return errors.New(failText + " No backup was available to restore from.")
		}
		if _, code := tsRun("defaults", "import", "com.apple.Terminal", backup); code != 0 {
			return errors.New(failText + " Couldn't restore from backup. To restore it yourself, run: defaults import com.apple.Terminal " + backup)
		}
		tsRun("killall", "cfprefsd")
		return errors.New(failText + " Your settings have been restored from backup.")
	}
	if _, code := tsRun("defaults", "export", "com.apple.Terminal", plist); code != 0 {
		return "", restore()
	}
	if _, err := os.Stat(plist); err != nil {
		return "", restore()
	}
	tsRun("defaults", "export", "com.apple.Terminal", backup)
	backedUp = true
	def, code := tsRun("defaults", "read", "com.apple.Terminal", "Default Window Settings")
	if code != 0 || def == "" {
		return "", restore()
	}
	start, code := tsRun("defaults", "read", "com.apple.Terminal", "Startup Window Settings")
	if code != 0 || start == "" {
		return "", restore()
	}
	set := func(profile, key, typ, val string) bool {
		if _, c := tsRun("/usr/libexec/PlistBuddy", "-c", "Add :'Window Settings':'"+profile+"':"+key+" "+typ+" "+val, plist); c == 0 {
			return true
		}
		_, c := tsRun("/usr/libexec/PlistBuddy", "-c", "Set :'Window Settings':'"+profile+"':"+key+" "+val, plist)
		return c == 0
	}
	changed := false
	profiles := []string{def}
	if start != def {
		profiles = append(profiles, start)
	}
	for _, prof := range profiles {
		meta := needMeta && set(prof, "useOptionAsMetaKey", "bool", "true")
		bell := set(prof, "Bell", "bool", "false")
		changed = changed || meta || bell
	}
	if !changed {
		return "", restore()
	}
	tsRun("killall", "cfprefsd")
	lines := []string{"Configured Terminal.app settings:"}
	if needMeta {
		lines = append(lines, `- Turned on "Use Option as Meta key"`, "  "+appleTerminalOptionNote)
	}
	lines = append(lines, "- Turned off the audible bell")
	if needMeta {
		lines = append(lines, "Option+Enter will now enter a newline.")
	} else {
		lines = append(lines, "Shift+Return will now enter a newline.")
	}
	lines = append(lines, "Restart Terminal.app to apply the changes.")
	return strings.Join(lines, "\n") + "\n", nil
}
