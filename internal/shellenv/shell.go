package shellenv

import (
	"os"
	"os/exec"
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

func kindOf(path string) Kind {
	switch filepath.Base(path) {
	case "bash":
		return Bash
	case "zsh":
		return Zsh
	}
	return Posix
}

func executable(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// Detect selects the shell: configured when set (any executable; a shell
// that is neither bash nor zsh is driven as a POSIX sh), else envShell
// ($SHELL) when it is bash or zsh, else bash, else /bin/sh.
func Detect(configured, envShell string) Shell {
	if c := strings.TrimSpace(configured); c != "" {
		if !filepath.IsAbs(c) {
			if p, err := exec.LookPath(c); err == nil {
				c = p
			}
		}
		if executable(c) {
			return Shell{Path: c, Kind: kindOf(c)}
		}
	}
	if k := kindOf(envShell); k != Posix && executable(envShell) {
		return Shell{Path: envShell, Kind: k}
	}
	for _, c := range []string{"/bin/bash", "/usr/bin/bash", "/usr/local/bin/bash", "/opt/homebrew/bin/bash"} {
		if executable(c) {
			return Shell{Path: c, Kind: Bash}
		}
	}
	if p, err := exec.LookPath("bash"); err == nil && executable(p) {
		return Shell{Path: p, Kind: Bash}
	}
	return Shell{Path: "/bin/sh", Kind: Posix}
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
	// CwdFile, when set, receives the shell's final working directory
	// (pwd -P) when the shell exits.
	CwdFile string
}

// Argv builds the argument vector that runs o.Command in the shell. The
// command is passed through eval, so a syntax error in it cannot disturb
// the prologue or the exit trap, aliases of the snapshot apply, and the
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
	if o.CwdFile != "" {
		redirect := ">|" // not stopped by noclobber
		if s.Kind == Posix {
			redirect = ">"
		}
		b.WriteString("trap " + quote("pwd -P "+redirect+" "+Quote(o.CwdFile)+" 2>/dev/null") + " EXIT; ")
	}
	b.WriteString("eval " + Quote(o.Command) + "\n")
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
