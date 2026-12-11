package permissions

import (
	"path/filepath"
	"strings"
)

// The stored API keys (security review 2026-12-11, AUTH-08). `sxh auth
// set` keeps keys in the Keychain, the secret service or
// <sxh dir>/credentials.json, with the salt of their ids in
// credentials-meta.json. The model's tools never read those files: a
// file tool's call on one is denied, in every mode, whatever the rules
// and the "reads outside" choice say; a search that would go through
// their folder, and a command that names them or asks the Keychain or
// the secret service for sxh's items, always asks (an allow rule naming
// that exact command lifts it, as for the other floors).

// WithSecrets adds the files that hold keys (absolute paths; their
// symlinked spellings are added too) and returns st.
func (st *DaemonState) WithSecrets(files ...string) *DaemonState {
	if st == nil {
		st = &DaemonState{}
	}
	for _, p := range NewDaemonState(nil, files).Files {
		dup := false
		for _, s := range st.Secrets {
			dup = dup || s == p
		}
		if !dup {
			st.Secrets = append(st.Secrets, p)
		}
	}
	return st
}

// abs makes p absolute: "~/" from home, a relative path from root ("" when
// it cannot).
func absFrom(p, root, home string) string {
	switch {
	case p == "~" || p == "$HOME" || p == "${HOME}":
		p = home
	case strings.HasPrefix(p, "~/"):
		if home == "" {
			return ""
		}
		p = filepath.Join(home, p[2:])
	case strings.HasPrefix(p, "$HOME/"):
		if home == "" {
			return ""
		}
		p = filepath.Join(home, p[len("$HOME/"):])
	case strings.HasPrefix(p, "${HOME}/"):
		if home == "" {
			return ""
		}
		p = filepath.Join(home, p[len("${HOME}/"):])
	case !filepath.IsAbs(p):
		if root == "" {
			return ""
		}
		p = filepath.Join(root, p)
	}
	return filepath.Clean(p)
}

// secretFile is the key file p names ("" when none): the file itself, a
// link to it, or a glob that matches it.
func (st *DaemonState) secretFile(p, root, home string) string {
	if st == nil || p == "" || len(st.Secrets) == 0 {
		return ""
	}
	a := absFrom(p, root, home)
	if a == "" {
		return ""
	}
	for _, cand := range []string{a, resolveLinks(a)} {
		for _, s := range st.Secrets {
			if cand == s {
				return s
			}
			if strings.ContainsAny(cand, "*?[") {
				if ok, _ := filepath.Match(cand, s); ok {
					return s
				}
			}
		}
	}
	return ""
}

// secretBelow is a key file in or below dir ("" when none).
func (st *DaemonState) secretBelow(dir, root, home string) string {
	if st == nil || dir == "" {
		return ""
	}
	a := absFrom(dir, root, home)
	if a == "" {
		return ""
	}
	for _, cand := range []string{a, resolveLinks(a)} {
		for _, s := range st.Secrets {
			if cand == s || cand == "/" || strings.HasPrefix(s, cand+sep) {
				return s
			}
		}
	}
	return ""
}

// secretReason is the denial of a file tool's call on a key file.
func secretReason(f string) string {
	return f + " holds the API keys `sxh auth set` stored (or their salt); the model's tools never read or write it. " +
		"The user can check the keys with `sxh auth status` in their own terminal."
}

// secretFileCall is the denial of a file tool's call on a key file
// ("" otherwise).
func secretFileCall(q Query) string {
	if q.Daemon == nil || !(isFileEditTool(q.Tool) || outsideReadTools[q.Tool]) {
		return ""
	}
	if resourceIsPath(q) || isFileEditTool(q.Tool) || q.Tool == "Read" {
		if f := q.Daemon.secretFile(q.Resource, q.WorkspaceRoot, q.Home); f != "" {
			return secretReason(f)
		}
	}
	for _, p := range pathSpellings(q) {
		if f := q.Daemon.secretFile(p, q.WorkspaceRoot, q.Home); f != "" {
			return secretReason(f)
		}
	}
	return ""
}

// secretFloor is the floor of a call that could read the stored keys
// without naming a key file as its path: a search through their folder,
// or a shell command ("" otherwise).
func secretFloor(q Query) string {
	if q.Daemon == nil || len(q.Daemon.Secrets) == 0 {
		return ""
	}
	switch {
	case isShellTool(q.Effects):
		if why := secretShell(q); why != "" {
			return why
		}
	case q.Tool == "Grep":
		dir := q.WorkspaceRoot
		if q.Path != nil && q.Path.Abs != "" {
			dir = q.Path.Abs
		}
		if f := q.Daemon.secretBelow(dir, q.WorkspaceRoot, q.Home); f != "" {
			return "searching " + dir + " would read " + f + ", which holds the stored API keys: always confirmed"
		}
	}
	return ""
}

// recursiveReaders read whole folders by default; recursiveFlag ones
// with -r, -R, -a or --recursive.
var (
	recursiveReaders = map[string]bool{"rg": true, "ag": true, "ack": true, "tar": true, "zip": true, "7z": true, "rsync": true, "scp": true}
	recursiveFlag    = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "cp": true, "find": true}
)

// secretShell explains why a shell command could read the stored keys
// ("" when it does not appear to).
func secretShell(q Query) string {
	st, cmd := q.Daemon, q.Resource
	const why = "this command could read the API keys `sxh auth set` stored: always confirmed"
	// The files by name, wherever they appear (quoted code included).
	for _, s := range st.Secrets {
		if strings.Contains(cmd, s) {
			return why
		}
		if q.Home != "" && strings.HasPrefix(s, q.Home+sep) {
			rel := s[len(q.Home)+1:]
			for _, prefix := range []string{"~/", "$HOME/", "${HOME}/"} {
				if strings.Contains(cmd, prefix+rel) {
					return why
				}
			}
		}
	}
	if strings.Contains(cmd, "/.sxh/credentials") || strings.Contains(cmd, "sxh-api-key") {
		return why
	}
	p := parseShell(cmd)
	for _, in := range append(append([]string(nil), p.Inputs...), p.Redirects...) {
		if st.secretFile(in, q.WorkspaceRoot, q.Home) != "" {
			return why
		}
	}
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) == 0 {
			continue
		}
		name := filepath.Base(argv[0])
		args := argv[1:]
		has := func(words ...string) bool {
			for _, a := range args {
				for _, w := range words {
					if a == w {
						return true
					}
				}
			}
			return false
		}
		switch name {
		case "security":
			// The Keychain: a dump, an export, or a lookup that does not
			// name another service.
			if has("dump-keychain", "export") || (has("find-generic-password") && !has("-s")) {
				return why
			}
		case "secret-tool":
			if (has("lookup") || has("search")) && !has("service") {
				return why
			}
		}
		recursive := recursiveReaders[name]
		if recursiveFlag[name] {
			recursive = name == "find" || has("--recursive") || anyShortFlag(args, "rRa")
		}
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			if st.secretFile(a, q.WorkspaceRoot, q.Home) != "" {
				return why
			}
			if recursive && st.secretBelow(a, q.WorkspaceRoot, q.Home) != "" {
				return why
			}
		}
	}
	return ""
}

// anyShortFlag reports whether a short option cluster of args (-rn, -a)
// holds one of letters.
func anyShortFlag(args []string, letters string) bool {
	for _, a := range args {
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.ContainsAny(a[1:], letters) {
			return true
		}
	}
	return false
}
