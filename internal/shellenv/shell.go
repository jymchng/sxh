package shellenv

import (
	"path/filepath"
	"strings"
)

// Kind is the dialect of a shell.
type Kind string

const (
	Bash Kind = "bash"
	Zsh  Kind = "zsh"
	// Posix is any other shell, run as "sh -c": no snapshot.
	Posix Kind = "sh"
)

// Shell is the program commands run in.
type Shell struct {
	Path string `json:"path"`
	Kind Kind   `json:"kind"`
}

// kindOf is the dialect a shell program is driven in: zsh or bash by
// its name (zsh-5.9, mybash2), else POSIX sh.
func kindOf(path string) Kind {
	b := filepath.Base(path)
	switch {
	case strings.Contains(b, "zsh"):
		return Zsh
	case strings.Contains(b, "bash"):
		return Bash
	}
	return Posix
}

// Supported reports whether Claude Code takes shell as a bash or zsh
// shell: its path contains "bash" or "zsh" (Claude Code 2.1.341, live:
// $SHELL=…/mybash2 and …/zsh-5.9 are used as they are).
func Supported(shell string) bool {
	return strings.Contains(shell, "bash") || strings.Contains(shell, "zsh")
}

func executable(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	st, err := fsys.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// Detect selects the shell: configured when set (any executable; a shell
// that is neither bash nor zsh is driven as a POSIX sh), else Claude
// Code 2.1.341's search (live, docs/cc-parity/captures/cc-2.1.341/shell):
// envShell ($SHELL) when it is a bash or zsh and executable; else, when
// $SHELL names bash, bash on PATH, then bash and zsh in /bin, /usr/bin,
// /usr/local/bin and /opt/homebrew/bin; otherwise zsh on PATH, zsh then
// bash in those folders, then bash on PATH. With none, /bin/sh (Claude
// Code stops with "No suitable shell found").
func Detect(configured, envShell string) Shell {
	if c := strings.TrimSpace(configured); c != "" {
		if !filepath.IsAbs(c) {
			if p, err := lookPath(c); err == nil {
				c = p
			}
		}
		if executable(c) {
			return Shell{Path: c, Kind: kindOf(c)}
		}
	}
	var cands []string
	if Supported(envShell) {
		cands = append(cands, envShell)
	}
	onPath := func(name string) string {
		p, _ := lookPath(name)
		return p
	}
	order := []string{"zsh", "bash"}
	preferBash := strings.Contains(envShell, "bash")
	if preferBash {
		order = []string{"bash", "zsh"}
		cands = append(cands, onPath("bash"))
	} else {
		cands = append(cands, onPath("zsh"))
	}
	for _, sh := range order {
		for _, dir := range []string{"/bin", "/usr/bin", "/usr/local/bin", "/opt/homebrew/bin"} {
			cands = append(cands, dir+"/"+sh)
		}
	}
	if !preferBash {
		cands = append(cands, onPath("bash"))
	}
	for _, c := range cands {
		if c != "" && executable(c) {
			k := kindOf(c)
			if k == Posix {
				k = Bash // a $SHELL path that names bash or zsh in a folder
			}
			return Shell{Path: c, Kind: k}
		}
	}
	return Shell{Path: "/bin/sh", Kind: Posix}
}

// EnvironmentName is Claude Code 2.1.341's "Shell:" value in the
// environment message (live): the name of the shell commands run in,
// then "(login shell: <name of $SHELL>)" when $SHELL is set and names
// another program.
func (s Shell) EnvironmentName(envShell string) string {
	name := filepath.Base(s.Path)
	if envShell != "" {
		if login := filepath.Base(envShell); login != name {
			name += " (login shell: " + login + ")"
		}
	}
	return name
}

// Quote renders s as one single-quoted shell word.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// WrapOptions configures [Shell.Argv].
type WrapOptions struct {
	// Command is the user's or the model's command line.
	Command string
	// Snapshot is the snapshot file to source first ("" = none).
	Snapshot string
	// Export lists KEY=VALUE entries exported after the snapshot was
	// sourced, so a session's own environment (launch environment,
	// settings env) wins over what the rc files set.
	Export []string
	// CwdFile, when set, receives the shell's working directory (pwd -P)
	// once the command succeeded. A command that fails, or ends the shell
	// (exit 0), reports none, as in Claude Code 2.1.358.
	CwdFile string
	// PathFirst, when set, is put first on PATH after the exports: the
	// rm guard's folder (rmguard.go).
	PathFirst string
}

// Argv builds the argument vector that runs o.Command in the shell. The
// command is passed through eval, so a syntax error in it cannot disturb
// the prologue, aliases of the snapshot apply, and the
// command's exit status is the shell's.
//
// The prologue and the eval are one script line, so the shell counts the
// command's lines from 1 in its messages, as when the command is run
// alone (`bash: line 1: nosuch: command not found`, what Claude Code
// shows for a `!` job and for the Bash tool).
func (s Shell) Argv(o WrapOptions) []string {
	var b strings.Builder
	// quote keeps a value's line breaks out of the script line where the
	// shell has $'...' (bash, zsh).
	quote := func(v string) string {
		q := Quote(v)
		if s.Kind != Posix {
			q = strings.ReplaceAll(q, "\n", `'$'\n''`)
		}
		return q
	}
	if o.Snapshot != "" && s.Kind != Posix {
		q := quote(o.Snapshot)
		b.WriteString("if [ -r " + q + " ]; then . " + q + " >/dev/null 2>&1; fi; ")
	}
	for _, kv := range o.Export {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !ValidName(k) {
			continue
		}
		b.WriteString("export " + k + "=" + quote(v) + "; ")
	}
	if o.PathFirst != "" {
		b.WriteString("PATH=" + quote(o.PathFirst) + `"${PATH:+:$PATH}"; export PATH; `)
	}
	b.WriteString("eval " + Quote(o.Command))
	if o.CwdFile != "" {
		redirect := ">|" // not stopped by noclobber
		if s.Kind == Posix {
			redirect = ">"
		}
		// Claude Code's form: with && the shell also passes over the
		// command's own `set -e`.
		b.WriteString(" && { pwd -P " + redirect + " " + quote(o.CwdFile) + " 2>/dev/null || :; }")
	}
	b.WriteString("\n")
	return []string{s.Path, "-c", b.String()}
}

// ValidName reports whether k is a portable environment variable name.
func ValidName(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		switch {
		case r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
