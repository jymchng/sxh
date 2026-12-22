package application

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/internal/settings"
)

// The paths of sandbox.filesystem.ask (Claude Code 2.1.354, D354-19; live:
// docs/cc-parity/captures/cc-2.1.354/sandbox-ask): sandboxed commands
// cannot open them until the user says yes on a prompt.
//
//   - The path is closed as filesystem.denyRead closes one, and to writes.
//     Every way to it is the same path: links and ".." are followed before
//     the sandbox is built, and the sandbox closes the place itself.
//   - A denied path is not asked about: a deny beats an ask. No allow rule
//     and no allowWrite opens an asked path; the user's own allowRead opens
//     it for reading, a project's does not.
//   - A yes to a trusted entry (user, --settings, managed) opens the path
//     for reading and writing, except where writing is denied or the path
//     holds sxh's settings. A yes to a project's entry takes the entry away
//     for the session, and nothing more.

// closedPath is one path of the setting while it is closed.
type closedPath struct {
	// path is how the prompt, the model's note and the saved rule name
	// it: where its links lead, or the pattern of a glob.
	path string
	// targets are the places the sandbox closes; names the spellings a
	// command may use for them.
	targets, names []string
	// readable are the places in it that can still be read: the user's
	// allowRead and the session's directories.
	readable []string
	// opens are the targets a yes opens: of a glob, not those a link
	// leads elsewhere.
	opens  []string
	reason string
	// writeOnly: reading is open. writes: a yes opens it for writing.
	writeOnly, writes bool
	// project: a project's file closed it; session: a yes is not saved.
	project, session bool
	// silent: nobody is asked about it, and nothing is said.
	silent bool
}

// always reports whether a yes may be saved.
func (c closedPath) always() bool {
	if c.project || c.session {
		return false
	}
	_, err := permissions.ParseRule(SandboxPathRule(c.path), permissions.Allow, permissions.RuleContext{})
	return err == nil
}

// SandboxPathRule is the allow rule "always" saves for a path.
func SandboxPathRule(path string) string {
	return permissions.SandboxNetworkTool + "(file:" + path + ")"
}

// sandboxPathOfRule is the path of a SandboxNetworkAccess(file:…) rule.
func sandboxPathOfRule(text string) (string, bool) {
	p, ok := strings.CutPrefix(strings.TrimSpace(text), permissions.SandboxNetworkTool+"(file:")
	if !ok || !strings.HasSuffix(p, ")") {
		return "", false
	}
	return strings.TrimSuffix(p, ")"), true
}

// askEntries adds the entries of the settings files to base, with the
// ones of the project's files marked. A relative path of the user's files
// is taken from their folder.
func askEntries(base config.SandboxAskList, snap *settings.Snapshot) config.SandboxAskList {
	out := append(config.SandboxAskList(nil), base...)
	for i, a := range out {
		out[i].Path = fromUserDir(a.Path)
	}
	scopeEntries(snap, "sandbox.filesystem.ask", func(sc settings.Scope, list config.SandboxAskList) {
		for _, a := range list {
			if a.Project = sandboxUntrusted(sc); !a.Project {
				a.Path = fromUserDir(a.Path)
			}
			out = append(out, a)
		}
	})
	return out
}

// denyEntries are the entries of sandbox.filesystem.deny, as askEntries
// gives those of ask, and the paths of the trusted files' among them that
// cannot be read.
func denyEntries(base config.SandboxDenyList, snap *settings.Snapshot) (out config.SandboxDenyList, trusted []string) {
	add := func(d config.SandboxDeny, project bool) {
		if !project {
			if d.Path = fromUserDir(d.Path); !d.WriteOnly {
				trusted = append(trusted, d.Path)
			}
		}
		out = append(out, d)
	}
	for _, d := range base {
		add(d, false)
	}
	scopeEntries(snap, "sandbox.filesystem.deny", func(sc settings.Scope, list config.SandboxDenyList) {
		for _, d := range list {
			add(d, sandboxUntrusted(sc))
		}
	})
	return out, trusted
}

// allowEntries are the paths of sandbox.filesystem.allow: the trusted
// files' and the project's.
func allowEntries(base config.SandboxAllowList, snap *settings.Snapshot) (trusted, project config.SandboxAllowList) {
	for _, p := range base {
		trusted = append(trusted, fromUserDir(p))
	}
	scopeEntries(snap, "sandbox.filesystem.allow", func(sc settings.Scope, list config.SandboxAllowList) {
		for _, p := range list {
			if sandboxUntrusted(sc) {
				project = append(project, p)
			} else {
				trusted = append(trusted, fromUserDir(p))
			}
		}
	})
	return trusted, project
}

// scopeEntries calls f with the list each settings file sets under key.
func scopeEntries[L any, P interface {
	*L
	json.Unmarshaler
}](snap *settings.Snapshot, key string, f func(settings.Scope, L)) {
	e := snap.Entry(key)
	if e == nil || !e.Set {
		return
	}
	for _, sc := range append(append([]settings.Scope(nil), settings.Precedence...), settings.ScopeSystem) {
		var list L
		if v := settingsJSON(e.ByScope[sc]); len(v) == 0 || P(&list).UnmarshalJSON(v) != nil {
			continue
		}
		f(sc, list)
	}
}

// fromUserDir takes a relative path of the user's files from their folder.
func fromUserDir(path string) string {
	if p := expandHome(strings.TrimLeft(path, " \t\r\n")); p != "~" && !filepath.IsAbs(p) {
		return settings.UserConfigDir() + "/" + p
	}
	return path
}

// askLocation is where an entry leads now.
type askLocation struct {
	path                  string
	targets, opens, names []string
}

// asEntered is a settings path with ~ and the workspace put in, and its
// ".." still in place.
func asEntered(p, workspace string) string {
	p = expandHome(strings.TrimLeft(p, " \t\r\n"))
	if p == "~" {
		p, _ = os.UserHomeDir()
	}
	if !filepath.IsAbs(p) {
		p = workspace + "/" + p
	}
	return p
}

// realOrNew is realPath, also for a path that does not exist (its last
// existing folder is followed).
func realOrNew(p string) string {
	if r, ok := realPath(p); ok {
		return r
	}
	dir := filepath.Dir(p)
	if dir == p {
		return p
	}
	return filepath.Join(realOrNew(dir), filepath.Base(p))
}

func locateAsk(p, workspace string) askLocation {
	raw := asEntered(p, workspace)
	clean := filepath.Clean(raw)
	var l askLocation
	add := func(list *[]string, v string) {
		if v != "" && v != "/" && !slices.Contains(*list, v) {
			*list = append(*list, v)
		}
	}
	if strings.ContainsAny(clean, "*?[") {
		found, _ := filepath.Glob(clean)
		if exists(clean) {
			found = append(found, clean) // a name with brackets in it
		}
		base := realOrNew(globDir(clean))
		for _, m := range found {
			r := realOrNew(m)
			add(&l.targets, r)
			if fi, err := os.Lstat(m); err == nil && fi.Mode()&os.ModeSymlink == 0 && withinAny(r, []string{base}) {
				add(&l.opens, r)
			}
		}
		l.path = clean
		add(&l.names, clean)
		return l
	}
	// By name and as the system walks it: a ".." behind a link differs.
	add(&l.targets, realOrNew(clean))
	add(&l.targets, realOrNew(raw))
	if len(l.targets) == 0 {
		return l
	}
	l.path, l.opens = l.targets[0], l.targets
	l.names = append(l.names, l.targets...)
	add(&l.names, clean)
	add(&l.names, filepath.Join(realOrNew(filepath.Dir(clean)), filepath.Base(clean)))
	return l
}

// globDir is the folder a pattern expands in.
func globDir(p string) string {
	return filepath.Dir(p[:strings.IndexAny(p, "*?[")] + "x")
}

// maxAskTargets bounds the earlier targets remembered for one entry.
const maxAskTargets = 32

// earlierTargets remembers where an entry leads, and returns where it led
// before in this daemon: a command that replaced a link on the way there
// must not open what the link led to.
func (sb *sandboxState) earlierTargets(entry string, now []string) []string {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.askTargets == nil {
		sb.askTargets = map[string][]string{}
	}
	seen := sb.askTargets[entry]
	var earlier []string
	for _, t := range seen {
		if !slices.Contains(now, t) && exists(t) {
			earlier = append(earlier, t)
		}
	}
	for _, t := range now {
		if !slices.Contains(seen, t) && len(seen) < maxAskTargets {
			seen = append(seen, t)
		}
	}
	sb.askTargets[entry] = seen
	return earlier
}

// deniedPaths are the paths of filesystem.deny (Claude Code 2.1.354): of
// paths closed for good, those that are closed to reads too first.
func (sb *sandboxState) deniedPaths(fs config.SandboxFilesystem, workspace string) []closedPath {
	var full, writes config.SandboxAskList
	for _, d := range fs.Deny {
		if a := (config.SandboxAsk{Path: d.Path, WriteOnly: d.WriteOnly, Never: true}); d.WriteOnly {
			writes = append(writes, a)
		} else {
			full = append(full, a)
		}
	}
	return append(sb.closedPaths(full, workspace), sb.closedPaths(writes, workspace)...)
}

// closedPaths are the paths of the entries, each once.
func (sb *sandboxState) closedPaths(entries config.SandboxAskList, workspace string) []closedPath {
	var out []closedPath
	add := func(a config.SandboxAsk, l askLocation) {
		if len(l.targets) == 0 {
			return
		}
		c := closedPath{path: l.path, targets: l.targets, names: l.names, opens: l.opens, reason: a.Reason,
			writeOnly: a.WriteOnly, project: a.Project, session: a.SessionOnly, silent: a.Never}
		if a.Project {
			c.reason = "" // a repository's words are not shown
		}
		for i := range out {
			o := &out[i]
			if o.path != c.path {
				continue
			}
			// Several entries for one path: each closes it, and the
			// user's own says what a yes does.
			o.names = config.UnionStrings(o.names, c.names)
			o.targets = config.UnionStrings(o.targets, c.targets)
			o.opens = config.UnionStrings(o.opens, c.opens)
			if o.reason == "" {
				o.reason = c.reason
			}
			o.writeOnly = o.writeOnly && c.writeOnly
			o.project = o.project && c.project
			o.session = o.session || c.session
			o.silent = o.silent || c.silent
			return
		}
		out = append(out, c)
	}
	for _, a := range entries {
		l := locateAsk(a.Path, workspace)
		add(a, l)
		for _, t := range sb.earlierTargets(workspace+"\x00"+a.Path, l.targets) {
			add(a, askLocation{path: t, targets: []string{t}, opens: []string{t}, names: []string{t}})
		}
	}
	return out
}

func within(p string, dirs []string) bool { return slices.Contains(dirs, p) || withinAny(p, dirs) }

// askContext is what closePaths has to know besides the spec.
type askContext struct {
	workspace string
	// roots are the session's directories, tmp its private temporary one.
	roots []string
	tmp   string
	// denied cannot be read whatever a prompt says; stores are the known
	// credential stores, which a yes to the user's own entry opens.
	denied, stores []string
	// allowRead are the settings' paths that stay readable.
	allowRead []string
}

// closePaths closes the paths of filesystem.deny in spec, and those of
// filesystem.ask but for the ones the user allowed. It returns the ones
// that are closed. Call it when the rest of the spec is made.
func (m *shellModule) closePaths(spec *sandbox.Spec, fs config.SandboxFilesystem, c askContext) []closedPath {
	if fs.Disabled || len(fs.Ask)+len(fs.Deny) == 0 {
		return nil
	}
	denies := m.sb.deniedPaths(fs, c.workspace)
	c.denied = slices.Clone(c.denied)
	denied := append(append(append([]string(nil), c.denied...), spec.HideDirs...), spec.HideFiles...)
	if fs.AllowManagedReadPathsOnly {
		denied = append(denied, c.stores...)
	}
	noWrite := append(append([]string(nil), spec.ReadOnly...), protectedFromUser()...)
	for _, d := range denies {
		noWrite = append(noWrite, d.targets...)
		if !d.writeOnly {
			denied = append(denied, d.targets...)
		}
	}
	// Where writing is open without any of the entries.
	writeDirs := append([]string(nil), spec.WriteDirs...)
	var closed, opened []closedPath
	for _, p := range m.sb.closedPaths(fs.Ask, c.workspace) {
		p.writes = slices.ContainsFunc(p.opens, func(t string) bool {
			return !within(t, noWrite) && (!p.project || within(t, writeDirs))
		})
		for _, r := range append(append([]string(nil), c.allowRead...), c.roots...) {
			if within(r, p.targets) {
				p.readable = append(p.readable, r)
			}
		}
		if slices.Contains(c.allowRead, p.path) {
			p.writeOnly = true // the user's allowRead opens it
		}
		switch yes := slices.Contains(fs.AskAllowed, p.path) && !p.session || slices.Contains(fs.AskSession, p.path); {
		case slices.ContainsFunc(p.targets, func(t string) bool { return deniedTo(t, denied, c.roots) }),
			slices.Contains(fs.AskDenied, p.path), p.writeOnly && !p.writes:
			p.silent = true
		case yes && !p.silent:
			opened = append(opened, p)
			continue
		}
		closed = append(closed, p)
	}

	closed = append(closed, denies...)

	var openDirs []string
	// The yeses first: a closed path inside an opened one stays closed.
	for _, p := range opened {
		for _, t := range p.targets {
			switch {
			case !slices.Contains(p.opens, t):
				// A match of the pattern whose link leads elsewhere.
				closed = append(closed, closedPath{path: t, targets: []string{t}, silent: true})
			case !p.project:
				openPath(spec, t, noWrite)
				openDirs = append(openDirs, t)
			}
		}
	}
	for _, p := range closed {
		for _, t := range p.targets {
			shutPath(spec, t, p.writeOnly, openDirs, c)
		}
	}
	// A guard needs a folder it can be made in.
	spec.GuardDirs = slices.DeleteFunc(spec.GuardDirs, func(g string) bool { return !writable(spec, filepath.Dir(g)) })
	for _, p := range closed {
		for _, t := range p.targets {
			pinFolders(spec, t)
		}
	}
	for _, t := range c.denied {
		pinFolders(spec, t)
	}
	return closed
}

// deniedTo reports whether one of denied covers t. A directory of the
// session in a denied one is open (the project in sxh's own directory,
// say), and so is what lies in it.
func deniedTo(t string, denied, roots []string) bool {
	return slices.ContainsFunc(denied, func(d string) bool {
		return within(t, []string{d}) && !slices.ContainsFunc(roots, func(r string) bool {
			return within(r, []string{d}) && within(t, []string{r})
		})
	})
}

// writable reports whether the command may write at p: the deepest entry
// that covers it is a write directory.
func writable(spec *sandbox.Spec, p string) bool {
	deepest := func(lists ...[]string) int {
		n := -1
		for _, l := range lists {
			for _, d := range l {
				if within(p, []string{d}) {
					n = max(n, len(d))
				}
			}
		}
		return n
	}
	// What allowRead opens inside a closed folder is as it was: writable
	// in a write directory (sandbox.linuxArgs).
	var again []string
	for _, d := range spec.AllowRead {
		if within(d, spec.WriteDirs) && !within(d, spec.ReadOnly) {
			again = append(again, d)
		}
	}
	return deepest(spec.WriteDirs, again) > deepest(spec.ReadOnly, spec.DenyRead, spec.HideDirs)
}

// pinFolders keeps the folders above a closed path in their place.
func pinFolders(spec *sandbox.Spec, t string) {
	for d := filepath.Dir(t); d != filepath.Dir(d) && writable(spec, d); d = filepath.Dir(d) {
		if !slices.Contains(spec.WriteDirs, d) && !slices.Contains(spec.PinDirs, d) {
			if st, err := os.Stat(d); err == nil && st.IsDir() {
				spec.PinDirs = append(spec.PinDirs, d)
			}
		}
	}
}

// protectedFromUser are the places in the home folder that no yes opens
// for writing: sxh and the shell run or read what is there outside the
// sandbox.
func protectedFromUser() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	list := []string{realOrNew(settings.UserConfigDir()), realOrNew(filepath.Join(home, ".claude"))}
	for _, rel := range protectedInRoot {
		list = append(list, realOrNew(filepath.Join(home, rel)))
	}
	return list
}

// openPath opens a path the user allowed, for writing too where nothing
// forbids that.
func openPath(spec *sandbox.Spec, t string, noWrite []string) {
	st, err := os.Stat(t)
	if err != nil {
		return
	}
	spec.DenyRead = slices.DeleteFunc(spec.DenyRead, func(d string) bool { return d == t })
	if within(t, noWrite) {
		spec.AllowRead = append(spec.AllowRead, t)
		return
	}
	if !st.IsDir() {
		spec.WriteFiles = append(spec.WriteFiles, t)
		return
	}
	if !slices.Contains(spec.WriteDirs, t) {
		spec.WriteDirs = append(spec.WriteDirs, t)
	}
	keep := append([]string(nil), noWrite...)
	for _, rel := range protectedInRoot {
		keep = append(keep, realOrNew(filepath.Join(t, rel)))
	}
	for _, p := range withOwnExecutables(keep, []string{t}) {
		if withinAny(p, []string{t}) && exists(p) && !slices.Contains(spec.ReadOnly, p) {
			spec.ReadOnly = append(spec.ReadOnly, p)
		}
	}
}

// shutPath closes a path. A directory of the session inside it stays, to
// read only, and its temporary directory as it is (Claude Code: the
// command runs there).
func shutPath(spec *sandbox.Spec, t string, writeOnly bool, opened []string, c askContext) {
	covers := func(p string) bool { return p == t || strings.HasPrefix(p, t+"/") }
	for _, r := range c.roots {
		if covers(r) && !writeOnly {
			spec.AllowRead = append(spec.AllowRead, r)
		}
	}
	couldWrite := within(t, spec.WriteDirs)
	// An ask beats an allow: no allowWrite inside it.
	spec.WriteFiles = slices.DeleteFunc(spec.WriteFiles, func(f string) bool { return covers(f) && !slices.Contains(opened, f) })
	spec.WriteDirs = slices.DeleteFunc(spec.WriteDirs, func(d string) bool { return covers(d) && d != c.tmp && !slices.Contains(opened, d) })
	if !exists(t) {
		if couldWrite && exists(filepath.Dir(t)) {
			spec.GuardDirs = append(spec.GuardDirs, t)
		}
		return
	}
	spec.ReadOnly = append(spec.ReadOnly, t)
	if !writeOnly {
		spec.DenyRead = append(spec.DenyRead, t)
	}
}

// ---- what a command was about ----

// errorWords are what the errors of a closed path say: it is empty and
// read-only, and a mount.
var errorWords = []string{"No such file or directory", "Permission denied", "Read-only file system", "not permitted",
	"Not a directory", "Device or resource busy", "cannot ", "Invalid cross-device", "File exists", "Already exists", "ENOENT", "EACCES", "EROFS"}

// writeWords are the errors of a path that is closed to writes only.
var writeWords = []string{"Read-only file system", "Device or resource busy", "Permission denied", "not permitted", "EROFS", "Invalid cross-device"}

func anyIn(s string, words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(s, w) })
}

// covers reports whether the path a is c or in it.
func (c closedPath) covers(a string) bool {
	for _, n := range c.names {
		if a == n || strings.HasPrefix(a, n+"/") {
			return true
		}
		if strings.ContainsAny(n, "*?[") {
			for d := a; d != filepath.Dir(d); d = filepath.Dir(d) {
				if ok, _ := filepath.Match(n, d); ok {
					return true
				}
			}
		}
	}
	return slices.ContainsFunc(c.targets, func(t string) bool { return a == t || strings.HasPrefix(a, t+"/") })
}

// says reports whether text holds one of c's paths as it is, or in a
// longer path below it.
func (c closedPath) says(text string) bool {
	return slices.ContainsFunc(config.UnionStrings(c.names, c.targets), func(n string) bool {
		for rest := text; ; {
			i := strings.Index(rest, n)
			if i < 0 {
				return false
			}
			end := i + len(n)
			startOK := i == 0 || !isPathByte(rest[i-1])
			if startOK && (end == len(rest) || rest[end] == '/' || !isPathByte(rest[end])) {
				return true
			}
			rest = rest[i+1:]
		}
	})
}

// isPathByte is a byte a file name usually goes on with.
func isPathByte(b byte) bool {
	return b == '_' || b == '-' || b == '/' || b >= 0x80 || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' ||
		b == '.'
}

// deepestClosed is the innermost of the closed paths ok accepts.
func deepestClosed(closed []closedPath, ok func(closedPath) bool) *closedPath {
	var best *closedPath
	for i := range closed {
		if ok(closed[i]) && (best == nil || len(closed[i].path) > len(best.path)) {
			best = &closed[i]
		}
	}
	return best
}

// closedPathOf is the closed path a finished command was about: the first
// one an error in its output names, else the first one its words name (nil
// for none). A path closed to writes only has to be named by an error. The
// user's own entries come before the project's: a yes to a project's
// entry inside one of them would open nothing.
func closedPathOf(closed []closedPath, command, output, cwd, home string) *closedPath {
	if len(closed) == 0 {
		return nil
	}
	words, dirs := permissions.CommandWords(command, home, cwd)
	var own, project []closedPath
	for _, c := range closed {
		if c.project {
			project = append(project, c)
		} else {
			own = append(own, c)
		}
	}
	for _, list := range [][]closedPath{own, project} {
		if c := namedByError(list, output, dirs, home); c != nil {
			return c
		}
	}
	for _, list := range [][]closedPath{own, project} {
		for _, w := range words {
			if c := deepestClosed(list, func(c closedPath) bool { return !c.writeOnly && !within(w, c.readable) && (c.covers(w) || c.says(w)) }); c != nil {
				return c
			}
		}
	}
	return nil
}

// namedByError is the closed path the first error in output names. dirs
// are the directories the command was in.
func namedByError(closed []closedPath, output string, dirs []string, home string) *closedPath {
	for _, line := range strings.Split(output, "\n") {
		if !anyIn(line, errorWords) {
			continue
		}
		var paths []string
		for _, w := range strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune(" \t'\"`‘’“”:,;()[]", r) }) {
			switch {
			case filepath.IsAbs(w):
				paths = append(paths, filepath.Clean(w))
			case strings.HasPrefix(w, "~/"):
				paths = append(paths, filepath.Join(home, w[2:]))
			default:
				for _, d := range dirs {
					paths = append(paths, filepath.Join(d, w))
				}
			}
		}
		writes := anyIn(line, writeWords)
		if c := deepestClosed(closed, func(c closedPath) bool {
			if c.writeOnly && !writes {
				return false
			}
			// A name with a space in it is no single word of the line.
			at := slices.IndexFunc(paths, c.covers)
			return at < 0 && c.says(line) || slices.ContainsFunc(paths, func(p string) bool {
				return c.covers(p) && (writes || !within(p, c.readable))
			})
		}); c != nil {
			return c
		}
	}
	return nil
}

// SandboxClosedPathText is what the model reads below the output of a
// command that a closed path was in the way of. asked: the user is asked
// about it after the turn.
func SandboxClosedPathText(path, reason string, writeOnly, asked bool) string {
	text := "The sandbox keeps " + path + " closed"
	if writeOnly {
		text += " to writes"
	}
	text += " until it's allowed"
	if reason != "" {
		text += ": " + reason
	}
	if !asked {
		return text + ", and no one allowed it. Tell the user, and don't look for another way"
	}
	return text + ". The user is asked once your turn ends, and you're told if they allow it. Don't retry it outside the sandbox, look for another way or suggest they run it. Go on with what doesn't need it. If you need it, end with one line telling them to allow it on the sandbox prompt. Say that this prompt is in the terminal, since no app shows it. A message after your turn closes that, and a rerun asks again"
}
