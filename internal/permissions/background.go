package permissions

import "strings"

// backgroundText is Claude Code's question about a background job.
const backgroundText = "This command uses `&` to keep running in the background, where it can't be checked. Approve only if you trust it."

// backgroundFloor is the question Claude Code 2.1.358 asks about a line
// of commands that only read where one of them is a background job
// (`ls & pwd`, `sleep 1 &`, `git status &`): such a line would run
// without asking but for its "&", and no allow rule lifts the question,
// not `Bash`, not `Bash(*)`, not a rule naming the whole command, and
// not acceptEdits mode (live, parity runs oddbg to oddbg7, -p: the
// call is refused with this text). "" for every other command.
//
// A line with a command that does not only read (`make &`, `nohup x &`,
// `env x &`, `sleep 1 & wait`, `sleep 1 & echo $!`), with a redirection
// to a file, or with a subshell, a group or a loop is not covered: the
// rules decide about it as about any command. bypassPermissions mode
// runs it.
func backgroundFloor(q Query) string {
	if q.Mode == ModeBypass || !isShellTool(q.Effects) {
		return ""
	}
	p := parseShellJobs(q.Resource, true)
	if !p.Background {
		return ""
	}
	p = backgroundParse(p)
	if len(p.Segments) > 0 && (!readOnlyParse(q.Resource, p) || quotedDollar(p)) {
		return ""
	}
	for _, seg := range p.Segments {
		// The check reads a command behind timeout, command and xargs,
		// not behind nohup, nice, time, stdbuf, env or setsid, and not a
		// line that changes folder.
		if len(seg) > 0 && seg[0] != "timeout" && seg[0] != "command" && seg[0] != "xargs" && (len(stripWrappers(seg)) != len(seg) || seg[0] == "cd") {
			return ""
		}
	}
	return backgroundText
}

// backgroundParse is p as the background question reads it (Claude
// Code 2.1.358, live, oddbg5 and oddbg7: `A=1 &`, `sleep 0.1 & pid=$!`
// and `[ 1 ] &` are asked about, `FOO=1 sleep 0.1 &`, `sleep 0.1 &
// echo $!` and `export A=1 &` are not): a command that is only
// assignments counts as one that only reads, whatever it assigns, and
// `[ … ]` is `test`. It makes the question cover more, never less.
func backgroundParse(p shellParse) shellParse {
	assigned := false
	var segs [][]string
	for _, seg := range p.Segments {
		switch {
		case len(seg) > 0 && allAssignments(seg):
			assigned = true
			continue
		case len(seg) >= 2 && seg[0] == "[" && seg[len(seg)-1] == "]":
			seg = append([]string{"test"}, seg[1:len(seg)-1]...)
		}
		segs = append(segs, seg)
	}
	if assigned && p.WordsRead {
		// Opaque for its assignments alone when nothing else of the
		// line is left to the shell to expand.
		left := false
		for _, seg := range segs {
			left = left || anyArg(seg, func(a string) bool { return strings.ContainsAny(a, "$`") })
		}
		if !left && p.Brace == "" {
			p.Opaque, p.VarOnly, p.AssignOnly = false, false, false
		}
	}
	p.Segments = segs
	return p
}

// allAssignments reports a command made of variable assignments only.
func allAssignments(seg []string) bool {
	for _, w := range seg {
		name, _, ok := strings.Cut(w, "=")
		if !ok || name == "" || strings.ContainsFunc(name, func(r rune) bool {
			return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
		}) || name[0] >= '0' && name[0] <= '9' {
			return false
		}
	}
	return true
}
