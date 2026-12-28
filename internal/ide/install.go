package ide

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
)

// The editor extension install of /ide (Claude Code 2.1.337's
// "Set up Claude Code in an IDE" flow, owner decision OWN-037). When no
// editor with the extension answers, /ide looks for running editors by
// their processes; for one of VS Code's family it installs the extension
// with the editor's command line, for a JetBrains one it names the
// Marketplace. The extension is Anthropic's (sxh speaks its protocol and
// has none of its own).

// ExtensionID is the extension sxh connects to (Claude Code's Q).
const ExtensionID = "anthropic.claude-code"

// InstallGuideURL is Claude Code's "install it yourself" page (Zrn).
const InstallGuideURL = "https://code.claude.com/docs/en/vs-code#install-the-extension"

// JetBrainsGuideURL is the page the JetBrains message names.
const JetBrainsGuideURL = "https://code.claude.com/docs/en/jetbrains#installation"

// SkipInstallEnv, when set, turns the install off.
const SkipInstallEnv = "CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL"

// Running is an editor found among the running processes: one row of
// Claude Code's table LNn.
type Running struct {
	Key       string // cursor, windsurf, vscode, intellij, pycharm, …
	Name      string // display name
	JetBrains bool
	mac       []string
	linux     []string
}

// known is Claude Code's LNn, in its order (the keys' order decides the
// picker's).
var known = []Running{
	{Key: "cursor", Name: "Cursor", mac: []string{"Cursor Helper", "Cursor.app"}, linux: []string{"cursor"}},
	{Key: "windsurf", Name: "Devin Desktop", mac: []string{"Windsurf Helper", "Windsurf.app", "Devin Helper", "Devin.app"}, linux: []string{"windsurf", "devin-desktop"}},
	{Key: "vscode", Name: "VS Code", mac: []string{"Visual Studio Code", "Code Helper"}, linux: []string{"code"}},
	{Key: "intellij", Name: "IntelliJ IDEA", JetBrains: true, mac: []string{"IntelliJ IDEA"}, linux: []string{"idea", "intellij"}},
	{Key: "pycharm", Name: "PyCharm", JetBrains: true, mac: []string{"PyCharm"}, linux: []string{"pycharm"}},
	{Key: "webstorm", Name: "WebStorm", JetBrains: true, mac: []string{"WebStorm"}, linux: []string{"webstorm"}},
	{Key: "phpstorm", Name: "PhpStorm", JetBrains: true, mac: []string{"PhpStorm"}, linux: []string{"phpstorm"}},
	{Key: "rubymine", Name: "RubyMine", JetBrains: true, mac: []string{"RubyMine"}, linux: []string{"rubymine"}},
	{Key: "clion", Name: "CLion", JetBrains: true, mac: []string{"CLion"}, linux: []string{"clion"}},
	{Key: "goland", Name: "GoLand", JetBrains: true, mac: []string{"GoLand"}, linux: []string{"goland"}},
	{Key: "rider", Name: "Rider", JetBrains: true, mac: []string{"Rider"}, linux: []string{"rider"}},
	{Key: "datagrip", Name: "DataGrip", JetBrains: true, mac: []string{"DataGrip"}, linux: []string{"datagrip"}},
	{Key: "appcode", Name: "AppCode", JetBrains: true, mac: []string{"AppCode"}, linux: []string{"appcode"}},
	{Key: "dataspell", Name: "DataSpell", JetBrains: true, mac: []string{"DataSpell"}, linux: []string{"dataspell"}},
	{Key: "aqua", Name: "Aqua", JetBrains: true},
	{Key: "gateway", Name: "Gateway", JetBrains: true},
	{Key: "fleet", Name: "Fleet", JetBrains: true},
	{Key: "androidstudio", Name: "Android Studio", JetBrains: true, mac: []string{"Android Studio"}, linux: []string{"android-studio"}},
}

// The process filters of Claude Code's scan (Re).
var (
	macProcRE   = regexp.MustCompile(`Visual Studio Code|Code Helper|Cursor Helper|Windsurf Helper|Devin Helper|Devin.app|IntelliJ IDEA|PyCharm|WebStorm|PhpStorm|RubyMine|CLion|GoLand|Rider|DataGrip|AppCode|DataSpell|Aqua|Gateway|Fleet|Android Studio`)
	linuxProcRE = regexp.MustCompile(`code|cursor|windsurf|devin-desktop|idea|pycharm|webstorm|phpstorm|rubymine|clion|goland|rider|datagrip|dataspell|aqua|gateway|fleet|android-studio`)
)

// Processes lists the command lines of the running processes (replaced
// in tests).
var Processes = processes

func processes() []string {
	if runtime.GOOS == "linux" {
		dirs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
		lines := make([]string, 0, len(dirs))
		for _, f := range dirs {
			if b, err := os.ReadFile(f); err == nil && len(b) > 0 {
				lines = append(lines, strings.TrimSpace(string(bytes.ReplaceAll(b, []byte{0}, []byte{' '}))))
			}
		}
		return lines
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axo", "command").Output()
	if err != nil {
		return nil
	}
	return strings.Split(string(out), "\n")
}

// RunningEditors is Claude Code's process scan (Re): the editors of the
// table with a running process. On Linux the command lines are matched
// in lower case, and VS Code counts only when no line names Cursor or
// AppCode (their processes carry "code" too).
func RunningEditors() []Running {
	return runningIn(runtime.GOOS, Processes())
}

func runningIn(goos string, procs []string) []Running {
	re := linuxProcRE
	if goos == "darwin" {
		re = macProcRE
	}
	var kept []string
	for _, p := range procs {
		if re.MatchString(p) && !strings.Contains(p, "grep") {
			kept = append(kept, p)
		}
	}
	text := strings.Join(kept, "\n")
	if goos != "darwin" {
		text = strings.ToLower(text)
	}
	var found []Running
	for _, e := range known {
		words := e.linux
		if goos == "darwin" {
			words = e.mac
		}
		for _, w := range words {
			if !strings.Contains(text, w) {
				continue
			}
			if goos != "darwin" && e.Key == "vscode" && (strings.Contains(text, "cursor") || strings.Contains(text, "appcode")) {
				continue
			}
			found = append(found, e)
			break
		}
	}
	return found
}

// installCommands is Claude Code's ke: the command lines of an editor of
// VS Code's family, the first one found on PATH wins.
var installCommands = map[string][]string{
	"vscode":   {"code", "codium"},
	"cursor":   {"cursor"},
	"windsurf": {"windsurf", "devin"},
}

// LookPath finds a command (replaced in tests).
var LookPath = exec.LookPath

// InstallCommand is the command line that manages the editor's
// extensions ("" for a JetBrains editor): the first of its names on
// PATH, else the first name.
func InstallCommand(key string) string {
	names := installCommands[key]
	if len(names) == 0 {
		return ""
	}
	for _, n := range names {
		if _, err := LookPath(n); err == nil {
			return n
		}
	}
	return names[0]
}

// CommandResult is what a command run gave.
type CommandResult struct {
	Stdout, Stderr string
	Code           int   // exit status (-1: the command did not run or did not finish)
	Err            error // the start or wait error of a command that gave no status
}

// RunCommand runs an editor command with Claude Code's environment (on
// Linux no DISPLAY and no WAYLAND_DISPLAY, so the command line never
// opens a window). Tests replace it.
var RunCommand = runCommand

func runCommand(ctx context.Context, name string, args ...string) CommandResult {
	cmd := exec.CommandContext(ctx, name, args...)
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		if runtime.GOOS == "linux" && (strings.HasPrefix(kv, "DISPLAY=") || strings.HasPrefix(kv, "WAYLAND_DISPLAY=")) {
			continue
		}
		env = append(env, kv)
	}
	if runtime.GOOS == "linux" {
		env = append(env, "DISPLAY=", "WAYLAND_DISPLAY=")
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := CommandResult{Stdout: stdout.String(), Stderr: stderr.String()}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		res.Code = exit.ExitCode()
	default:
		res.Code, res.Err = -1, err
	}
	return res
}

// installPause is Claude Code's wait before the install command.
var installPause = 500 * time.Millisecond

// InstallResult is the outcome of [Install].
type InstallResult struct {
	// Installed: the extension is in the editor now.
	Installed bool
	// PreviouslyInstalled: it was there already (the window needs a
	// reload, not an install).
	PreviouslyInstalled bool
	// Version is the installed version when the editor listed it.
	Version string
}

// ExtensionVersion is the version of the extension the editor lists
// (`<command> --list-extensions --show-versions`, a line
// "anthropic.claude-code@<version>"); ok is false when it is not there.
func ExtensionVersion(ctx context.Context, command string) (version string, ok bool) {
	res := RunCommand(ctx, command, "--list-extensions", "--show-versions")
	for _, line := range strings.Split(res.Stdout, "\n") {
		id, ver, found := strings.Cut(strings.TrimSpace(line), "@")
		if found && strings.EqualFold(id, ExtensionID) {
			return ver, true
		}
	}
	return "", false
}

// Install puts the extension into an editor of VS Code's family, as
// Claude Code's De: nothing when the editor lists it already, otherwise
// `<command> --force --install-extension anthropic.claude-code`. The
// error is Claude Code's text (the command's status and up to 500
// characters of its stderr). Claude Code also reinstalls an extension
// older than itself; sxh has no version of the extension to compare with.
func Install(ctx context.Context, key string) (InstallResult, error) {
	command := InstallCommand(key)
	if command == "" {
		return InstallResult{}, nil
	}
	if ver, ok := ExtensionVersion(ctx, command); ok {
		return InstallResult{Installed: true, PreviouslyInstalled: true, Version: ver}, nil
	}
	select {
	case <-ctx.Done():
		return InstallResult{}, ctx.Err()
	case <-time.After(installPause):
	}
	res := RunCommand(ctx, command, "--force", "--install-extension", ExtensionID)
	if res.Code != 0 {
		return InstallResult{}, errors.New(installFailure(command, res, "--force", "--install-extension", ExtensionID))
	}
	ver, _ := ExtensionVersion(ctx, command)
	return InstallResult{Installed: true, Version: ver}, nil
}

// installFailure is Claude Code's Te.
func installFailure(command string, res CommandResult, args ...string) string {
	if errors.Is(res.Err, exec.ErrNotFound) {
		// No such command (Claude Code 2.1.358, live, OWN-122, with no
		// `code` on PATH): its process library's two lines.
		return "Command failed with ENOENT: " + strings.Join(append([]string{command}, args...), " ") +
			"\nExecutable not found in $PATH: \"" + command + "\""
	}
	msg := fmt.Sprintf("The %s command exited with status %d", command, res.Code)
	if res.Code < 0 {
		msg = "The " + command + " command couldn't be run or didn't finish"
	}
	stderr := strings.TrimSpace(res.Stderr)
	if r := []rune(stderr); len(r) > 500 {
		stderr = strings.TrimSpace(string(r[:500]))
	}
	if stderr != "" && !strings.Contains(msg, stderr) {
		msg += "\n" + stderr
	}
	return msg
}

// SkipReason is Claude Code's Ari: why the extension is not installed
// ("" = it may be): the environment variable, or the
// autoInstallIdeExtension setting turned off.
func SkipReason(settingOn bool) string {
	if envx.Get(SkipInstallEnv) != "" {
		return SkipInstallEnv + " is set"
	}
	if !settingOn {
		return "the autoInstallIdeExtension setting is off"
	}
	return ""
}
