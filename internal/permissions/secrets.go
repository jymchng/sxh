package permissions

import (
	"path/filepath"
	"regexp"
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
// ("" when it does not appear to). It is best effort, not a boundary: a
// command can always hide a path from a reading of its text (the
// sandbox's hiding of the files is the control). It asks for:
//
//   - a word that resolves to a key file (following the command's cd's,
//     links, ~ and $HOME spellings, globs), or names one by its folder
//     and file (.sxh/credentials.json), or is built at run time and ends
//     in a key file's name;
//   - a cd into the key files' folder, and the folder completed at run
//     time or kept in a variable;
//   - a link made to the folder or a key file;
//   - a recursive reader of a folder that holds them;
//   - every Keychain or secret-service read, unless it names, as a plain
//     word, a service that is not sxh's.
//
// A file of the same name elsewhere (./credentials.json,
// ~/.claude/.credentials.json) is not theirs.
func secretShell(q Query) string {
	st, cmd := q.Daemon, q.Resource
	const why = "this command could read the API keys `sxh auth set` stored: always confirmed"
	bases := map[string]bool{}
	dirs := map[string]bool{}
	var suffixes []string
	for _, s := range st.Secrets {
		b, d := filepath.Base(s), filepath.Dir(s)
		bases[b] = true
		dirs[d] = true
		if r := resolveLinks(d); r != "" {
			dirs[r] = true
		}
		// The folder and file named together: only for sxh's own folder
		// name (.sxh), not a data directory's generic one.
		if strings.Contains(filepath.Base(d), "sxh") {
			suffixes = append(suffixes, filepath.Base(d)+"/"+b)
		}
	}
	// The folder and file named together, wherever (quoted code too).
	for _, sfx := range suffixes {
		if strings.Contains(cmd, "/"+sfx) || strings.HasPrefix(cmd, sfx) || strings.Contains(cmd, " "+sfx) || strings.Contains(cmd, "'"+sfx) || strings.Contains(cmd, "\""+sfx) {
			return why
		}
	}
	if strings.Contains(cmd, "sxh-api-key") || keychainText.MatchString(cmd) || secretToolText.MatchString(cmd) {
		// Calls reached through bash -c, xargs or a script line; a direct
		// call is judged below.
		if !directStoreCallsOnly(cmd) {
			return why
		}
	}
	// A word built at run time that ends in a key file's name (also as a
	// glob): $(echo ~/.sx)h/credentials.json, ~/$d/cred*.
	for _, tok := range roughTokens(cmd) {
		if !strings.ContainsAny(tok, "$`)") {
			continue
		}
		tb := filepath.Base(strings.Trim(tok, `"'`))
		// What follows a substitution or an expansion: ${d%x/}credentials.json.
		if k := strings.LastIndexAny(tb, "})`"); k >= 0 {
			tb = tb[k+1:]
		}
		for b := range bases {
			if ok, _ := filepath.Match(tb, b); ok || tb == b {
				return why
			}
		}
	}
	// The folder completed at run time (~/.sxh/$f, "$HOME/.sxh/"$(…)), or
	// kept in a variable (f=~/.sxh/cred; cat ${f}entials.json).
	if strings.ContainsAny(cmd, "$`") {
		for d := range dirs {
			for _, sp := range dirSpellings(d, q.Home) {
				if runtimeUse(cmd, sp) {
					return why
				}
			}
		}
	}
	p := parseShell(cmd)
	cwd := q.WorkspaceRoot
	for _, w := range append(append([]string(nil), p.Inputs...), p.Redirects...) {
		if st.secretFile(w, cwd, q.Home) != "" {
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
		switch name {
		case "security":
			if keychainRead(args) {
				return why
			}
		case "secret-tool":
			if secretToolRead(args) {
				return why
			}
		case "cd", "pushd":
			// Follow the directory: later words are taken from it. A
			// cd into the key files' folder asks by itself.
			target := ""
			for _, a := range args {
				if !strings.HasPrefix(a, "-") || a == "-" {
					target = a
					break
				}
			}
			switch {
			case target == "" || target == "~":
				cwd = q.Home
			case target == "-":
				cwd = ""
			default:
				cwd = absFrom(target, cwd, q.Home)
			}
			if cwd != "" && (dirs[cwd] || dirs[resolveLinks(cwd)]) {
				return why
			}
			continue
		case "ln":
			// A link to the folder or a key file, to read through later.
			for _, a := range args {
				if strings.HasPrefix(a, "-") {
					continue
				}
				if t := absFrom(a, cwd, q.Home); t != "" && (dirs[t] || dirs[resolveLinks(t)] || st.secretFile(a, cwd, q.Home) != "") {
					return why
				}
			}
		}
		for _, a := range argv {
			if v, ok := strings.CutPrefix(a, "--"); ok {
				if _, val, found := strings.Cut(v, "="); found {
					a = val
				}
			}
			if st.secretFile(a, cwd, q.Home) != "" {
				return why
			}
		}
		recursive := recursiveReaders[name]
		if recursiveFlag[name] {
			recursive = name == "find" || hasWord(args, "--recursive") || anyShortFlag(args, "rRa")
		}
		if !recursive {
			continue
		}
		for _, a := range args {
			if !strings.HasPrefix(a, "-") && st.secretBelow(a, cwd, q.Home) != "" {
				return why
			}
		}
	}
	return ""
}

// keychainText and secretToolText find a Keychain or secret-service
// read anywhere in a command's text, with security or secret-tool as a
// command word (not "cd src/security && export …").
var (
	keychainText   = regexp.MustCompile(`(^|[\s;&|(` + "`" + `'"/])security\s+(-\S+\s+)*(find-generic-password|find-internet-password|find-key|dump-keychain|export|export-identities)\b`)
	secretToolText = regexp.MustCompile(`(^|[\s;&|(` + "`" + `'"/])secret-tool\s+(lookup|search)\b`)
)

// directStoreCallsOnly reports whether every Keychain or secret-service
// read in cmd is a plain command of its own (judged by keychainRead
// and secretToolRead): not inside bash -c, xargs, a substitution or a
// loop.
func directStoreCallsOnly(cmd string) bool {
	p := parseShell(cmd)
	if p.Opaque {
		return false
	}
	want := len(keychainText.FindAllStringIndex(cmd, -1)) + len(secretToolText.FindAllStringIndex(cmd, -1))
	got := 0
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) == 0 {
			continue
		}
		switch filepath.Base(argv[0]) {
		case "security", "secret-tool":
			got++
		}
	}
	return got >= want && !strings.Contains(cmd, "sxh-api-key")
}

// roughTokens splits a command's text on blanks and operators (quotes
// are kept: enough to find a word's last path element).
func roughTokens(cmd string) []string {
	return strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == ';' || r == '&' || r == '|' || r == '<' || r == '>'
	})
}

func hasWord(args []string, words ...string) bool {
	for _, a := range args {
		for _, w := range words {
			if a == w {
				return true
			}
		}
	}
	return false
}

// keychainRead reports whether `security args` could read a secret of
// sxh's: every password lookup, dump or export, unless -s names, as a
// plain word, a service that does not start with "sxh-".
func keychainRead(args []string) bool {
	if len(args) == 0 {
		return false
	}
	sub := ""
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			sub = a
			break
		}
	}
	switch sub {
	case "dump-keychain", "export", "export-identities":
		return true
	case "find-generic-password", "find-internet-password", "find-key":
	default:
		return false
	}
	for i, a := range args {
		svc, ok := "", false
		switch {
		case a == "-s" && i+1 < len(args):
			svc, ok = args[i+1], true
		case strings.HasPrefix(a, "-s") && len(a) > 2 && !strings.HasPrefix(a, "--"):
			svc, ok = a[2:], true
		}
		if ok {
			return !plainOtherService(svc)
		}
	}
	return true
}

// secretToolRead reports whether `secret-tool args` could read a secret
// of sxh's: lookup and search, unless the service attribute is a plain
// word that does not start with "sxh-".
func secretToolRead(args []string) bool {
	if len(args) == 0 || (args[0] != "lookup" && args[0] != "search") {
		return false
	}
	for i := 1; i+1 < len(args); i++ {
		if args[i] == "service" {
			return !plainOtherService(args[i+1])
		}
	}
	return true
}

// plainOtherService: a literal service name that is not sxh's.
func plainOtherService(s string) bool {
	return s != "" && !strings.HasPrefix(strings.ToLower(s), "sxh-") && !strings.ContainsAny(s, "$`*?[{\\\"'")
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

// dirSpellings are the ways a command names folder d: its path, and
// through ~, $HOME or ${HOME} when it is in home.
func dirSpellings(d, home string) []string {
	out := []string{d}
	if home != "" && strings.HasPrefix(d, home+sep) {
		rel := d[len(home)+1:]
		out = append(out, "~/"+rel, "$HOME/"+rel, "${HOME}/"+rel)
	}
	return out
}

// assignRe finds a variable assignment's start before a value.
var assignRe = regexp.MustCompile(`(^|[\s;&|(])[A-Za-z_][A-Za-z0-9_]*=["']?$`)

// climbRe finds what can take a path back up to a parent folder at run
// time: a ".." component, dirname, or a ${var…} expansion with an
// operator (${d%skills/x}, ${d/skills/}).
var climbRe = regexp.MustCompile(`(^|[^.])\.\.($|[^.])|\bdirname\b|\$\{[A-Za-z_][A-Za-z0-9_]*[^A-Za-z0-9_}]`)

// subfolderRe matches the start of a value that goes on below the
// folder: a complete, plain path component followed by "/"
// (skills/x/…, plugins/…), which cannot name a key file in the folder.
var subfolderRe = regexp.MustCompile(`^/["']?[A-Za-z0-9_@+,=-][A-Za-z0-9_.@+,=-]*/`)

// runtimeUse reports whether cmd names folder spelling sp with what
// follows built at run time, or assigns it to a variable. A spelling
// that goes on into a subfolder (SK=~/.sxh/skills/x, a skill's bundled
// scripts) is not the folder, unless the command could climb back out
// of it (.., dirname, ${SK%…}).
func runtimeUse(cmd, sp string) bool {
	climbs := climbRe.MatchString(cmd)
	for i := 0; ; {
		j := strings.Index(cmd[i:], sp)
		if j < 0 {
			return false
		}
		at := i + j
		i = at + len(sp)
		after := cmd[at+len(sp):]
		if !climbs && subfolderRe.MatchString(after) {
			continue
		}
		rest := strings.TrimLeft(after, `"'`)
		if strings.HasPrefix(rest, "/") {
			rest = strings.TrimLeft(rest[1:], `"'`)
		}
		if strings.HasPrefix(rest, "$") || strings.HasPrefix(rest, "`") {
			return true
		}
		if assignRe.MatchString(cmd[:at]) {
			return true
		}
	}
}
