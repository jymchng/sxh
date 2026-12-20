package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// The "This machine" section of `sxh doctor` (Claude Code 2.1.352) and
// the sandbox warnings of 2.1.353, measured on the live binary:
// docs/cc-parity/captures/cc-2.1.353/doctor-machine/.

// Texts of the machine checks, Claude Code's with the product name.
const (
	shellNotTimed  = "- Shell start: not timed. To time it, run sxh doctor in a project folder you've trusted"
	shellSlowWhy   = "  That command normally takes under 150 ms. Slow starts delay the commands and hooks that sxh runs."
	shellSlowFix   = "  Fix: Check again when this machine is idle. If the command is still slow, show this to your IT team. A common cause is security software that scans every new process."
	fseventsdLabel = "- Memory used by macOS's file-watching service (fseventsd): "
	fseventsdFix   = "  Fix: Restart this Mac. Or run `sudo killall fseventsd` to restart only that service, then restart your open sxh sessions so they still detect changes to your settings."
)

// shellSlowAfter is the shell start time from which the check carries
// its Fix (live, Claude Code 2.1.353: 499 ms has none, 507 ms has it).
const shellSlowAfter = 500 * time.Millisecond

// fseventsdTooMuch is the memory of fseventsd from which the check
// carries its Fix. Claude Code's limit is not in its string table and
// was not measured (no macOS machine).
const fseventsdTooMuch = 1 << 30

// shellRuns is how many times the shell is started; the fastest counts.
const shellRuns = 3

// Replaced in tests.
var (
	doctorShell     = func() string { return shellenv.Detect("", os.Getenv("SHELL")).Path }
	doctorTimeShell = timeShell
	doctorTop       = func(ctx context.Context) (string, error) {
		out, err := exec.CommandContext(ctx, "/usr/bin/top", "-l", "1", "-stats", "command,mem").Output()
		return string(out), err
	}
	doctorGOOS = runtime.GOOS
)

// timeShell runs `<shell> --version`, which reads no startup file, and
// returns how long it took.
func timeShell(ctx context.Context, shell string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "--version")
	start := time.Now()
	err := cmd.Run()
	return time.Since(start), err
}

// folderTrusted reports whether dir or a folder above it is trusted in
// the global file (projects[<dir>].hasTrustDialogAccepted), as the
// trust dialog records it. An entry for the home folder or a folder
// that holds it does not count: a Yes there lasts one session.
func folderTrusted(dir string) bool {
	g, err := sxhhome.Default().ReadGlobal()
	if err != nil || g == nil || dir == "" {
		return false
	}
	home, _ := os.UserHomeDir()
	home = realOrSelf(home)
	dir = realOrSelf(filepath.Clean(dir))
	for path, p := range g.Projects {
		if p == nil || !p.HasTrustDialogAccepted || !filepath.IsAbs(path) {
			continue
		}
		path = realOrSelf(filepath.Clean(path))
		if home != "" && within(path, home) {
			continue
		}
		if within(path, dir) {
			return true
		}
	}
	return false
}

// machineLines is the "This machine" section: how long the shell takes
// to start without its startup files (only in a trusted folder: it
// runs the program $SHELL names) and, on macOS, the memory of the
// file-watching service.
func machineLines(ctx context.Context, cwd string) []string {
	var out []string
	if !folderTrusted(cwd) {
		out = append(out, shellNotTimed)
	} else if shell := doctorShell(); shell != "" {
		best := time.Duration(-1)
		for i := 0; i < shellRuns; i++ {
			d, err := doctorTimeShell(ctx, shell)
			if err != nil {
				continue
			}
			if best < 0 || d < best {
				best = d
			}
		}
		if best >= 0 {
			out = append(out, fmt.Sprintf("- Shell start, without startup files: %d ms (fastest of %d runs of %s --version)", best.Round(time.Millisecond).Milliseconds(), shellRuns, shell))
			if best >= shellSlowAfter {
				out = append(out, shellSlowWhy, shellSlowFix)
			}
		}
	}
	if doctorGOOS == "darwin" {
		if text, err := doctorTop(ctx); err == nil {
			if size, bytes, ok := fseventsdMemory(text); ok {
				out = append(out, fseventsdLabel+size)
				if bytes >= fseventsdTooMuch {
					out = append(out, fseventsdFix)
				}
			}
		}
	}
	return out
}

// fseventsdLine is Claude Code's pattern for the line of fseventsd in
// `/usr/bin/top -l 1 -stats command,mem`.
var fseventsdLine = regexp.MustCompile(`(?m)^fseventsd +(\d+)([BKMG])`)

// fseventsdMemory reads the memory of fseventsd from top's output: as
// it is shown ("812 MB") and in bytes.
func fseventsdMemory(top string) (shown string, bytes int64, ok bool) {
	m := fseventsdLine.FindStringSubmatch(top)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return "", 0, false
	}
	unit := map[string]struct {
		name string
		mul  int64
	}{"B": {"bytes", 1}, "K": {"KB", 1 << 10}, "M": {"MB", 1 << 20}, "G": {"GB", 1 << 30}}[m[2]]
	return fmt.Sprintf("%d %s", n, unit.name), n * unit.mul, true
}

// ---- sandbox settings (Claude Code 2.1.353) ----

// sandboxLists are the lists of sandbox.filesystem doctor reads, in
// the order Claude Code names them.
var sandboxLists = []string{"denyRead", "denyWrite", "allowRead", "allowWrite"}

// sandboxSources are the user's own settings files doctor reads for
// the sandbox warnings, with Claude Code's names for them (live: the
// project's shared settings and a --settings file are not named).
var sandboxSources = []struct{ scope, name string }{
	{"user", "user settings"},
	{"local", "project local settings"},
}

const (
	windowsPathsWarning = "Sandbox paths written for Windows name no folder on this computer: "
	windowsPathsFix     = "\n  Fix: Here each is read as a relative path, so a deny protects nothing and an allow opens nothing, and on Linux a write deny can leave an empty folder of that name while a command runs. To cover this computer too, add the path as it is spelled here to the same list. A list that holds a path spelled for this computer is taken as shared across systems and is not named here."
	managedOffWarning   = "Managed settings turn the sandbox off, so sandbox.enabled: true in "
	managedOffFix       = "\n  Fix: Your admin can remove sandbox.enabled from managed settings, which leaves the choice to each person. Removing sandbox.enabled from your own settings stops this warning."
)

// windowsPath reports a path spelled for Windows: a drive letter alone
// or before a slash of either kind (`E:`, `D:/x`, `C:\x`), a UNC path
// (`\\server\share`) or one that starts with a %VARIABLE%. Live,
// Claude Code 2.1.353: `C:rel`, `1:/x` and `a\b` are not named.
func windowsPath(p string) bool {
	if len(p) >= 2 && p[1] == ':' && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z') {
		return len(p) == 2 || p[2] == '/' || p[2] == '\\'
	}
	return strings.HasPrefix(p, `\\`) || windowsVariable.MatchString(p)
}

var windowsVariable = regexp.MustCompile(`^%[A-Za-z_][A-Za-z0-9_()]*%`)

// localPath reports a path spelled for this computer: absolute or
// below the home folder. A list that holds one is taken as shared
// across systems (live: `/abs`, `/`, `//c/tools` and `~/x` do so; `~`,
// `./x`, `../x` and `rel` do not).
func localPath(p string) bool {
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~/")
}

// sandboxDoc is the sandbox object of one settings file.
type sandboxDoc struct {
	Sandbox *struct {
		Enabled    *bool               `json:"enabled"`
		Filesystem map[string][]string `json:"filesystem"`
	} `json:"sandbox"`
}

func readSandboxDoc(path string) *sandboxDoc {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc sandboxDoc
	// A list that holds something else than strings fails as a whole
	// here; the "Invalid settings" list names it.
	if json.Unmarshal(data, &doc) != nil || doc.Sandbox == nil {
		return nil
	}
	return &doc
}

// sandboxWarnings are the doctor warnings about the sandbox settings of
// the user's own files (macOS and Linux): paths spelled for Windows
// while the sandbox is on, and a sandbox.enabled: true that managed
// settings turn off.
func sandboxWarnings(view *doctorView) []string {
	if doctorGOOS == "windows" || view == nil {
		return nil
	}
	docs := map[string]*sandboxDoc{}
	for _, f := range view.Files {
		if f.Exists && docs[f.Scope] == nil {
			docs[f.Scope] = readSandboxDoc(f.Path)
		}
	}
	managedOff := false
	if d := docs["managed"]; d != nil && d.Sandbox.Enabled != nil && !*d.Sandbox.Enabled {
		managedOff = true
	}
	var out []string
	// What the user's own files say; the nearer file wins.
	enabled := false
	var on []string
	for _, src := range sandboxSources {
		if d := docs[src.scope]; d != nil && d.Sandbox.Enabled != nil {
			enabled = *d.Sandbox.Enabled
			if enabled {
				on = append(on, src.name)
			}
		}
	}
	if managedOff {
		if len(on) > 0 {
			out = append(out, managedOffWarning+strings.Join(on, " and ")+" has no effect"+managedOffFix)
		}
		return out
	}
	if !enabled {
		return out
	}
	var named []string
	for _, src := range sandboxSources {
		d := docs[src.scope]
		if d == nil {
			continue
		}
		for _, list := range sandboxLists {
			paths := d.Sandbox.Filesystem[list]
			shared := false
			for _, p := range paths {
				if localPath(p) {
					shared = true
				}
			}
			if shared {
				continue
			}
			for _, p := range paths {
				if windowsPath(p) {
					named = append(named, fmt.Sprintf("%s (sandbox.filesystem.%s, %s)", p, list, src.name))
				}
			}
		}
	}
	if len(named) > 0 {
		out = append(out, windowsPathsWarning+strings.Join(named, ", ")+windowsPathsFix)
	}
	return out
}
