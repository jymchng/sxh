package permissions

// SetsVariable reports whether a shell command sets a variable: an
// assignment (FOO=1 cmd, FOO=1), or export, declare, typeset, readonly,
// local or env with an assignment. Claude Code 2.1.349 asks before such a
// command runs outside the sandbox when the shell reads a startup file
// for every command (shellenv.Shell.EveryCommandStartupFile).
func SetsVariable(cmd string) bool {
	p := parseShell(cmd)
	for _, seg := range p.Segments {
		if len(seg) == 0 {
			continue
		}
		if envAssignRe.MatchString(seg[0]) {
			return true
		}
		switch seg[0] {
		case "export", "declare", "typeset", "readonly", "local", "env", "setenv":
			for _, a := range seg[1:] {
				if envAssignRe.MatchString(a) {
					return true
				}
			}
		}
	}
	return false
}
