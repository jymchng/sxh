package permissions

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// Read and Edit deny rules bind shell commands (Claude Code 2.1.354,
// live: docs/cc-parity/captures/cc-2.1.354/paths): with
// Read(secret/**) denied, `cat secret/s`, `head < secret/s`,
// `cp secret/s x`, `git diff secret/s` and the other commands whose
// paths are known (shellReadVerbs) are refused in every mode,
// bypassPermissions included, and with Edit(secret/**) denied so are
// touch, rm, mkdir, cp and mv to it, tee, sed -i and output
// redirections. Relative paths, "..", ~, links and the variables the
// command sets itself are worked out first. Read and Edit ask rules, a
// rule without a path and Write(...) rules do not bind the shell.
// A program not in the list (python3, tar, /bin/cat) is not looked into.

// fileDeny returns the deny rule on tool (Read or Edit) that covers one
// of the spellings of a file.
func fileDeny(q Query, rs RuleSet, tool string, spellings ...string) *PolicyRule {
	class := EffectClassRead
	if tool != "Read" {
		class = EffectClassWrite
	}
	for _, p := range spellings {
		if !filepath.IsAbs(p) {
			continue
		}
		rq := Query{Tool: tool, Resource: p, Effects: []string{class}, WorkspaceRoot: q.WorkspaceRoot, Home: q.Home,
			Path: &tools.PathInfo{Given: p, Abs: p, Real: p, Write: tool != "Read"}}
		for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace, rs.Settings, rs.Config} {
			if r := bestMatch(layer, rq, func(r PolicyRule) bool {
				return r.Effect == Deny && r.ResourcePattern != "" && r.ResourcePattern != "*"
			}); r != nil {
				return r
			}
		}
	}
	return nil
}

// shellDeny is a path of a shell command that a deny rule covers.
type shellDeny struct {
	rule *PolicyRule
	tool string
	path shellPath
}

// shellDenyOf returns the first such path; the folder a cd enters is
// named only when nothing else is denied.
func shellDenyOf(q Query, rs RuleSet, cmd string) *shellDeny {
	var entered *shellDeny
	paths := append(shellPaths(cmd, q.Home, shellCwd(q)), gitPaths(cmd, q.Home, shellCwd(q))...)
	for _, sp := range paths {
		spellings := []string{sp.Path}
		if sp.Real != sp.Path {
			spellings = append(spellings, sp.Real)
		}
		if sp.Reads {
			if r := fileDeny(q, rs, "Read", spellings...); r != nil {
				d := &shellDeny{r, "Read", sp}
				if sp.Cmd != "cd" {
					return d
				}
				if entered == nil {
					entered = d
				}
			}
		}
		// A wildcard is expanded by the shell: what an edit of it
		// touches is not known here (Claude Code lets it run).
		if sp.Edits && !sp.Glob {
			if r := fileDeny(q, rs, "Edit", spellings...); r != nil {
				return &shellDeny{r, "Edit", sp}
			}
		}
	}
	return entered
}

// gitPaths are the files git diff and git grep read.
func gitPaths(cmd, home, cwd string) []shellPath {
	var out []shellPath
	for _, seg := range parseShell(cmd).Segments {
		argv := simpleCommand(seg)
		if len(argv) == 0 {
			continue
		}
		if argv[0] == "cd" && len(argv) > 1 {
			if to := absFrom(argv[len(argv)-1], cwd, home); to != "" {
				cwd = to
			}
			continue
		}
		if argv[0] != "git" {
			continue
		}
		dir, i := cwd, 1
		for ; i < len(argv) && strings.HasPrefix(argv[i], "-"); i++ {
			if oneOf(argv[i], "-C", "-c") && i+1 < len(argv) {
				if i++; argv[i-1] == "-C" {
					dir = absFrom(argv[i], dir, home)
				}
			}
		}
		if i >= len(argv) || !oneOf(argv[i], "diff", "grep") {
			continue
		}
		pattern := argv[i] == "grep"
		for _, a := range argv[i+1:] {
			if a == "-e" || a == "-f" {
				pattern = false
			}
		}
		for _, a := range argv[i+1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			if pattern {
				pattern = false
				continue
			}
			p := absFrom(globBase(a), dir, home)
			if p == "" {
				continue
			}
			real, _ := followPath(p)
			out = append(out, shellPath{Path: p, Given: p, Real: real, Cmd: "git", Reads: true})
		}
	}
	return out
}

// shellDenial evaluates the Read and Edit deny rules on a shell command:
// the rule that refuses it and what the model is told, in Claude Code's
// words.
func shellDenial(q Query, rs RuleSet) (*PolicyRule, string) {
	if !isShellTool(q.Effects) {
		return nil, ""
	}
	cmd := strings.TrimSpace(q.Resource)
	d := shellDenyOf(q, rs, cmd)
	if d == nil {
		return nil, ""
	}
	if d.path.Cmd != "git" && (movesOrNests(cmd) || !d.path.Reads && d.path.Real != d.path.Path && !exists(d.path.Path)) {
		what := d.path.Cmd
		if d.tool == "Read" {
			what += " from"
		} else {
			what += " to"
		}
		switch d.path.Cmd {
		case ">":
			what = "Output redirection to"
		case "<":
			what = "Input redirection from"
		}
		shown := d.path.Path
		return d.rule, what + " '" + shown + "' was blocked by a deny rule."
	}
	text := commandDenied(q, cmd, func(part string) bool { return shellDenyOf(q, rs, part) != nil })
	if d.path.Pwd {
		article := "A "
		if d.tool == "Edit" {
			article = "An "
		}
		from := settingsSourceName(d.rule.Scope)
		if d.rule.Scope == "flag" || from == "" {
			from = "the options given to this session"
		}
		text += " " + article + d.tool + " deny rule from " + from + " matches this command once the working directory is written out as a full path."
	}
	return d.rule, text
}

// commandDenied is what the model is told about a denied command. A
// pipeline is checked part by part, and the refusal names the part.
func commandDenied(q Query, cmd string, denied func(part string) bool) string {
	if parts := splitPipes(cmd); len(parts) > 1 {
		for _, part := range parts {
			if denied(part) {
				cmd = part
				break
			}
		}
	}
	return "Permission to use " + q.Tool + " with command " + cmd + " has been denied."
}

// movesOrNests reports a command with a cd before another command, or
// one in a subshell.
func movesOrNests(cmd string) bool {
	segs := parseShell(cmd).Segments
	for i, seg := range segs {
		if strings.HasPrefix(seg[0], "(") {
			return true
		}
		if argv := simpleCommand(seg); len(argv) > 0 && argv[0] == "cd" && i < len(segs)-1 {
			return true
		}
	}
	return false
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// splitPipes splits a command line at its pipes (outside quotes).
func splitPipes(cmd string) []string {
	var parts []string
	var quote byte
	start := 0
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case c == '\\' && quote != '\'':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '|' && i+1 < len(cmd) && cmd[i+1] == '|':
			i++
		case c == '|' && i > 0 && cmd[i-1] == '>': // >| file
		case c == '|':
			parts = append(parts, strings.TrimSpace(cmd[start:i]))
			if i+1 < len(cmd) && cmd[i+1] == '&' {
				i++
			}
			start = i + 1
		}
	}
	return append(parts, strings.TrimSpace(cmd[start:]))
}

// fileDenial is what the model is told when a deny rule refuses a file
// tool call ("" for other tools), in Claude Code 2.1.354's words: a path
// denied as written is refused before the permission check, one denied
// through a link by it.
func fileDenial(q Query, r *PolicyRule) string {
	if q.Path == nil || r.Match != MatchPath || !(q.Tool == "Read" || isFileEditTool(q.Tool)) {
		return ""
	}
	if MatchDenyPathRule(r.ResourcePattern, q.Path.Abs) {
		return "<tool_use_error>File is in a directory that is denied by your permission settings.</tool_use_error>"
	}
	verb := "read"
	if q.Path.Write {
		verb = "edit"
	}
	return "Permission to " + verb + " " + q.Path.Abs + " has been denied."
}

// editUnderReadDeny returns the Read deny rule that covers a file an edit
// tool would write: what may not be read is not edited either.
func editUnderReadDeny(q Query, rs RuleSet) (*PolicyRule, string) {
	if q.Path == nil || !isFileEditTool(q.Tool) {
		return nil, ""
	}
	r := fileDeny(q, rs, "Read", pathSpellings(q)...)
	if r == nil {
		// A deny rule on Read as a whole covers every file (Claude Code
		// 2.1.358, live, parity run oddsettings/deny-read: deny
		// ["Read"], a Write and an Edit in the working directory).
		rq := Query{Tool: "Read", Resource: q.Path.Abs, Effects: []string{EffectClassRead}, WorkspaceRoot: q.WorkspaceRoot, Home: q.Home,
			Path: &tools.PathInfo{Given: q.Path.Abs, Abs: q.Path.Abs, Real: q.Path.Abs}}
		for _, layer := range [][]PolicyRule{rs.Session, rs.Workspace, rs.Settings, rs.Config} {
			if r = bestMatch(layer, rq, func(r PolicyRule) bool {
				return r.Effect == Deny && (r.ResourcePattern == "" || r.ResourcePattern == "*")
			}); r != nil {
				break
			}
		}
	}
	if r == nil {
		return nil, ""
	}
	done := "edited"
	if q.Tool == "Write" {
		done = "written"
	}
	return r, "<tool_use_error>File is covered by a Read deny rule in your permission settings and cannot be " + done + ".</tool_use_error>"
}
