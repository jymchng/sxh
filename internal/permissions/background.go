package permissions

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
	if !p.Background || !readOnlyParse(q.Resource, p) || quotedDollar(p) {
		return ""
	}
	for _, seg := range p.Segments {
		// The check reads a command behind timeout and command, not
		// behind nohup, nice, time, stdbuf, env or setsid, and not a
		// line that changes folder.
		if len(seg) > 0 && seg[0] != "timeout" && seg[0] != "command" && (len(stripWrappers(seg)) != len(seg) || seg[0] == "cd") {
			return ""
		}
	}
	return backgroundText
}
