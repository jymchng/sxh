package permissions

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sxh-io/sxh/internal/workspace"
)

// Symbolic links (Claude Code 2.1.354, live:
// docs/cc-parity/captures/cc-2.1.354/paths). A path is judged both as it
// is written and by where it leads:
//
//   - a write through a link that leads outside the working directories,
//     or to a protected path, asks the user in every mode but
//     bypassPermissions: no allow rule on the tool or the command lifts
//     it, and auto mode does not send it to the classifier. Edit rules
//     that cover the path and its target lift the first;
//   - a cp that reads its source through such a link, and an rm of the
//     link itself, ask too, but the classifier may answer in auto mode;
//   - a read follows where the link leads: outside it asks as any read
//     outside, inside it runs.

// followPath is workspace.FollowPath with slashes; unsettled: where the
// path leads could not be told. On macOS /tmp, /var and /etc are links
// into /private and keep their usual names.
func followPath(p string) (real string, unsettled bool) {
	real, ok := workspace.FollowPath(p)
	real = filepath.ToSlash(real)
	if runtime.GOOS == "darwin" {
		for _, d := range []string{"/tmp", "/var", "/etc"} {
			if rest, found := strings.CutPrefix(real, "/private"+d); found && (rest == "" || rest[0] == '/') {
				real = d + rest
			}
		}
	}
	return real, !ok
}

// linkAsk is the question about a link on the way of a call. user: only
// the user answers it, never the auto mode classifier.
type linkAsk struct {
	text string
	user bool
}

func resolvesTo(given, real string) string {
	return given + " resolves through a symlink to " + real
}

func unsettledText(given string) string {
	return "Where " + given + " leads on disk could not be determined (a link or directory on the way could not be examined, or the links do not resolve)"
}

// linkText is the question about a path the command writes (or a cp
// copies from) through a link that leaves the working directories, ""
// when no link of the project leads there.
func linkText(q Query, sp shellPath) string {
	if !filepath.IsAbs(sp.Path) || !inWorkingDirs(realDirs(workingDirs(q)), sp.Path) {
		return "" // outside as written: the ordinary question
	}
	switch {
	case sp.Unsettled && sp.LinkItself:
		return sensitiveText(sp.Given) + " It is a symbolic link that could not be followed."
	case sp.Unsettled:
		return unsettledText(sp.Given)
	case inWorkingDirs(realDirs(workingDirs(q)), sp.Real):
		return ""
	case sp.LinkItself:
		return linkItselfText(sp)
	}
	return resolvesTo(sp.Given, sp.Real) + ", which is outside the allowed working directories"
}

func linkItselfText(sp shellPath) string {
	return sp.Given + " is a symbolic link; rm removes the link, not what it points to"
}

// linkAskOf returns the question a link raises for the call (zero when
// none does).
func linkAskOf(q Query, rs RuleSet) linkAsk {
	switch {
	case isShellTool(q.Effects):
		return shellLinkAsk(q, rs)
	case isFileEditTool(q.Tool) && q.Path != nil:
		return fileLinkAsk(q, rs)
	}
	return linkAsk{}
}

func shellLinkAsk(q Query, rs RuleSet) linkAsk {
	p := parseShell(q.Resource)
	if !p.WordsRead {
		// Not readable for sure: asks as such commands do, and a rule on
		// Bash itself runs it (Claude Code 2.1.354, live:
		// docs/cc-parity/captures/cc-2.1.354/link-writes).
		return linkAsk{}
	}
	for _, seg := range p.Segments {
		if argv := simpleCommand(seg); len(argv) > 0 && argv[0] == "cd" {
			return linkAsk{}
		}
	}
	var first linkAsk
	for _, sp := range shellPaths(q.Resource, q.Home, shellCwd(q)) {
		if !sp.Write || !filepath.IsAbs(sp.Path) || sp.Glob || sp.Var {
			continue
		}
		a := linkAsk{user: sp.Edits && !sp.LinkItself}
		switch {
		case sp.Unsettled:
			a.text = linkText(q, sp)
		case ProtectedPath(sp.Real) != "" && ProtectedPath(sp.Path) == "":
			switch {
			case sp.LinkItself:
				a.text = linkItselfText(sp)
			case sp.Edits || !readableConfig(sp.Real):
				a.text = protectedText(sp.Real, q.WorkspaceRoot, q.Home) + " " + resolvesTo(sp.Given, sp.Real) + "."
				a.user = true
			}
		case !sp.covered(rs, q):
			a.text = linkText(q, sp)
		}
		if a.text != "" && (first.text == "" || a.user && !first.user) {
			first = a
		}
	}
	return first
}

// fileLinkAsk is linkAskOf for the tools that write a file.
func fileLinkAsk(q Query, rs RuleSet) linkAsk {
	abs, real := q.Path.Abs, q.Path.Real
	if real == "" || real == abs || q.Path.Internal {
		return linkAsk{}
	}
	if ProtectedPath(real) != "" && ProtectedPath(abs) == "" {
		text := sensitiveText(abs)
		if configPath(real, q.WorkspaceRoot, q.Home) {
			text = configText(abs)
		}
		return linkAsk{text: text + " " + resolvesTo(abs, real) + ".", user: true}
	}
	if why := outsideLinkText(q); why != "" && !(pathRuleCovering(rs, q, "Edit", abs) != nil && pathRuleCovering(rs, q, "Edit", real) != nil) {
		return linkAsk{text: outsideReason(q), user: true}
	}
	return linkAsk{}
}

// leafLinkRefusal is why an edit tool does not write to a path that is
// itself a link, whatever the mode and the rules (Claude Code 2.1.354,
// live, a dangling link included; a link among the folders on the way is
// followed).
func leafLinkRefusal(q Query) string {
	if q.Path == nil || !isFileEditTool(q.Tool) {
		return ""
	}
	st, err := os.Lstat(q.Path.Abs)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return ""
	}
	real, unsettled := followPath(q.Path.Abs)
	if unsettled {
		return "Refusing to write " + q.Path.Abs + ": its symbolic links do not resolve."
	}
	return "Refusing to write " + q.Path.Abs + ": it is a symbolic link. Write to the link's target path instead: " + real + "."
}

// outsideLinkText says that the path of a file tool call lies inside the
// working directories but leads out of them ("" when it does not).
func outsideLinkText(q Query) string {
	if !outsidePath(q) || q.Path.Real == "" || q.Path.Real == q.Path.Abs {
		return ""
	}
	dirs := realDirs(workingDirs(q))
	if !inWorkingDirs(dirs, q.Path.Abs) || inWorkingDirs(dirs, q.Path.Real) {
		return ""
	}
	return resolvesTo(q.Path.Abs, q.Path.Real) + ", which is outside the allowed working directories."
}

// readableConfig reports a file of a skill, an agent or a command: cp
// copies from it without asking (Claude Code 2.1.346; other protected
// paths ask as a source too, 2.1.354 live).
func readableConfig(p string) bool {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for i := 0; i+1 < len(parts); i++ {
		if strings.EqualFold(parts[i], SettingsFolderName) && oneOf(parts[i+1], "skills", "agents", "commands") {
			return true
		}
	}
	return false
}

// unionAllow is the allow answer for a file whose spellings (as written,
// where its links lead) no single rule covers but several do together:
// Claude Code asks of each spelling that some rule covers it. A rule on
// Edit also lets the file be read.
func unionAllow(q Query, rs RuleSet) *PolicyRule {
	if !resourceIsPath(q) {
		return nil
	}
	tools := []string{"Edit"}
	if q.Tool == "Read" {
		tools = []string{"Read", "Edit"}
	} else if !isFileEditTool(q.Tool) {
		return nil
	}
	for _, tool := range tools {
		var last *PolicyRule
		for _, p := range pathSpellings(q) {
			if last = pathRuleCovering(rs, q, tool, p); last == nil {
				break
			}
		}
		if last != nil {
			return last
		}
	}
	return nil
}
