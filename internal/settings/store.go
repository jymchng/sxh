package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// maxFileSize bounds a settings file.
const maxFileSize = 4 << 20

// workspaceIdle is how long an unused workspace stays watched.
const workspaceIdle = 30 * time.Minute

// Store caches the scope files, detects their changes and writes them.
// It is safe for concurrent use.
type Store struct {
	// GlobalFile is the path of sxh's global state file (~/.sxh.json),
	// named by the message about a workspace nobody has trusted.
	GlobalFile string

	paths  Paths
	home   string
	system []SystemValue

	mu sync.Mutex
	// files caches every file read so far by path; owner maps a
	// workspace file to its workspace.
	files map[string]*File
	owner map[string]string
	// used records when a workspace was last asked for.
	used  map[string]time.Time
	snaps map[snapKey]*Snapshot
	// dropIns is the last listing of the managed drop-in files.
	dropIns []string
	// policyGen and policyFile are the policy helper's output in force
	// (config.ManagedPolicy) and its generation.
	policyGen  uint64
	policyFile *File
	// pluginBase returns the settings of the enabled plugins: the
	// lowest layer (pluginbase.go).
	pluginBase PluginBaseFunc
}

type snapKey struct {
	workspace  string
	trusted    bool
	untrusted  bool
	localAllow bool
	inherited  bool
	profile    string
	inline     string
	sources    string
	managed    string
	plugins    string
}

// Request selects the settings of one session: its workspace and trust,
// its active profile and the settings its client gave ("--settings", a
// JSON object as text).
type Request struct {
	Workspace string
	Trusted   bool
	Profile   string
	Inline    string
	// Sources limits the user, project and local files that load
	// ("--setting-sources"): a canonical list from ParseSources. "" loads
	// all three. The managed policy, the flag scope and the system layer
	// always load.
	Sources string
	// AllowUntrusted: the session was created by a client that could not
	// ask whether the folder is trusted (a non-interactive run) and
	// nobody has decided since. Its project and local files then load
	// without their permissions.allow entries, as in Claude Code's print
	// mode. Ignored when Trusted.
	AllowUntrusted bool
	// LocalAllow, with AllowUntrusted: the local settings file keeps its
	// permissions.allow entries. Claude Code 2.1.351's print mode applies
	// an undecided folder's .claude/settings.local.json allow rules and
	// ignores only .claude/settings.json's (live, captures
	// cc-2.1.351/sdkctl/sdk3-allow).
	LocalAllow bool
	// Managed is the session's inline managed settings (JSON text,
	// --managed-settings): Claude Code's SDK parent tier (parent.go).
	Managed string
	// Inherited: the workspace is trusted only through the decision of
	// a folder above it. Its project and local files load without their
	// permissions.allow and permissions.additionalDirectories entries:
	// in Claude Code 2.1.341 those apply only once the folder itself is
	// trusted ("They apply only if you trust this directory explicitly
	// (it is trusted through a parent directory so far)."). Only
	// counts when Trusted.
	Inherited bool
}

// SourcesNone is the Sources value that loads none of the user, project
// and local files.
const SourcesNone = "none"

// ParseSources validates a --setting-sources value: a comma-separated
// list of user, project and local (Claude Code's flag), or "none". It
// returns the canonical form: "" when all three are named, else the
// names in the order user, project, local.
func ParseSources(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if s == SourcesNone {
		return SourcesNone, nil
	}
	seen := map[Scope]bool{}
	for _, part := range strings.Split(s, ",") {
		switch sc := Scope(strings.TrimSpace(part)); sc {
		case ScopeUser, ScopeProject, ScopeLocal:
			seen[sc] = true
		default:
			return "", fmt.Errorf("%w: setting source %q (valid: user, project, local)", ErrInvalid, strings.TrimSpace(part))
		}
	}
	var out []string
	for _, sc := range []Scope{ScopeUser, ScopeProject, ScopeLocal} {
		if seen[sc] {
			out = append(out, string(sc))
		}
	}
	if len(out) == 3 {
		return "", nil
	}
	return strings.Join(out, ","), nil
}

// SkippedBySources is FileInfo.Skipped of a file left out by Sources.
const SkippedBySources = "excluded by setting sources"

func sourceLoads(sources string, scope Scope) bool {
	if sources == "" || (scope != ScopeUser && scope != ScopeProject && scope != ScopeLocal) {
		return true
	}
	for _, part := range strings.Split(sources, ",") {
		if Scope(part) == scope {
			return true
		}
	}
	return false
}

// FlagPath is the pseudo file name of a session's inline settings.
const FlagPath = "session settings (--settings)"

// NewStore builds a store over the user and managed files. system is the
// lowest layer (values of the daemon configuration file); home anchors
// "~/" in file rules.
func NewStore(paths Paths, system []SystemValue, home string) *Store {
	return &Store{
		paths: paths, home: home, system: system,
		files: map[string]*File{}, owner: map[string]string{}, used: map[string]time.Time{},
		snaps: map[snapKey]*Snapshot{},
	}
}

// Paths returns the user and managed files.
func (st *Store) Paths() Paths { return st.paths }

// PathFor returns the file of a scope ("" when the scope has none: a
// disabled user or managed scope, or a workspace scope without a
// workspace).
func (st *Store) PathFor(scope Scope, workspace string) string {
	switch scope {
	case ScopeManaged:
		return st.paths.Managed
	case ScopeUser:
		return st.paths.User
	case ScopeProject:
		if workspace != "" {
			return ProjectPath(workspace)
		}
	case ScopeLocal:
		if workspace != "" {
			return LocalPath(workspace)
		}
	}
	return ""
}

// probe reads the state of a path: missing, unreadable (why) or its
// bytes.
//
// It asks the workspace fact cache (PERF-DMN-15), which answers from
// memory until the file or a folder on its way changes.
func probe(path string) (exists bool, data []byte, problem error) {
	fi, err := facts.Cached.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, nil, nil
	case err != nil:
		return true, nil, err
	case fi.IsDir():
		return true, nil, errors.New("it is a directory")
	case fi.Size() > maxFileSize:
		return true, nil, errors.New("the file is larger than 4 MiB")
	}
	data, err = facts.Cached.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return true, nil, err
	}
	// The cache's bytes are shared: the caller gets its own.
	return true, append([]byte{}, data...), nil
}

// build turns a probed state into a File. A file with errors is rejected
// as a whole; when prev (the previous load of the same path) was valid,
// its content stays in effect until the file is fixed, so that a typo
// made while the daemon runs does not drop the file's deny rules.
func build(scope Scope, path string, exists bool, data []byte, problem error, prev *File) *File {
	var f *File
	switch {
	case !exists:
		return missingFile(scope, path)
	case problem != nil:
		f = unreadableFile(scope, path, problem)
	default:
		f = Parse(scope, path, data)
	}
	keepLastValid(f, prev)
	return f
}

// keepLastValid carries the content of the last valid version of a file
// over to its rejected new version.
func keepLastValid(f, prev *File) {
	if prev == nil || !f.Rejected || prev.Tree == nil || len(prev.Tree) == 0 {
		return
	}
	f.Tree = prev.Tree
	for k, v := range prev.Values {
		f.Values[k] = v
		f.Stale[k] = true
	}
	for i := range f.Diagnostics {
		if f.Diagnostics[i].Severity == SeverityError {
			f.Diagnostics[i].KeptLastValid = true
		}
	}
}

func read(scope Scope, path string, prev *File) *File {
	exists, data, problem := probe(path)
	return build(scope, path, exists, data, problem, prev)
}

// buildAny dispatches to the profile builder for profile files.
func buildAny(old *File, path string, exists bool, data []byte, problem error) *File {
	if old.Scope == ScopeGlobal {
		return buildGlobal(path, exists, data, problem)
	}
	if old.Scope == ScopeProfile {
		return buildProfile(old.Profile, old.ProfileScope, path, exists, data, problem, old)
	}
	return build(old.Scope, path, exists, data, problem, old)
}

// fileLocked returns the cached file of a path, reading it on first use.
func (st *Store) fileLocked(scope Scope, path, workspace string) *File {
	if f, ok := st.files[path]; ok {
		return f
	}
	f := read(scope, path, nil)
	st.files[path] = f
	if workspace != "" {
		st.owner[path] = workspace
	}
	return f
}

// Snapshot returns the merged settings of a workspace. workspace may be
// empty (user and managed scopes only). Project and local files are
// consulted only when trusted. The result is shared: do not modify it.
func (st *Store) Snapshot(workspace string, trusted bool) *Snapshot {
	return st.SnapshotFor(Request{Workspace: workspace, Trusted: trusted})
}

// SnapshotFor returns the merged settings of one session: the scope
// files of its workspace plus the flag scope (inline settings above the
// active profile), between the managed and the local scope. A profile
// that cannot be found is an error diagnostic and contributes nothing.
func (st *Store) SnapshotFor(req Request) *Snapshot {
	workspace, trusted := req.Workspace, req.Trusted
	st.mu.Lock()
	defer st.mu.Unlock()
	if workspace != "" {
		st.used[workspace] = time.Now()
	}
	untrusted := req.AllowUntrusted && !trusted
	localAllow := untrusted && req.LocalAllow
	inherited := req.Inherited && trusted
	var plugins []PluginSettings
	if st.pluginBase != nil {
		plugins = st.pluginBase(req)
	}
	key := snapKey{workspace, trusted, untrusted, localAllow, inherited, req.Profile, req.Inline, req.Sources, req.Managed, pluginBaseKey(plugins)}
	if s, ok := st.snaps[key]; ok {
		return s
	}
	if len(st.snaps) > 2048 {
		st.snaps = map[snapKey]*Snapshot{}
	}
	var files []FileInfo
	var extra []Diagnostic
	for _, scope := range Precedence {
		if scope == ScopeFlag {
			if strings.TrimSpace(req.Inline) != "" {
				files = append(files, FileInfo{File: Parse(ScopeFlag, FlagPath, []byte(req.Inline)), Loaded: true})
			}
			continue
		}
		if scope == ScopeProfile {
			if req.Profile == "" {
				continue
			}
			if f := st.profileLocked(req.Profile, workspace, trusted); f != nil {
				files = append(files, FileInfo{File: f, Loaded: true})
			} else {
				extra = append(extra, Diagnostic{Scope: ScopeProfile, File: req.Profile, Severity: SeverityError,
					Message: fmt.Sprintf("profile %q does not exist (or exists only in an untrusted workspace); it contributes nothing", req.Profile)})
			}
			continue
		}
		path := st.PathFor(scope, workspace)
		if path == "" {
			if scope == ScopeManaged && strings.TrimSpace(req.Managed) != "" {
				files = append(files, FileInfo{File: parentFile(req.Managed), Loaded: true})
			}
			continue
		}
		if scope == ScopeManaged {
			// Drop-ins merge over the base file in name order: the
			// last one is the highest.
			st.dropIns = ManagedDropIns(path)
			for i := len(st.dropIns) - 1; i >= 0; i-- {
				fi := FileInfo{File: st.fileLocked(ScopeManaged, st.dropIns[i], ""), Loaded: true}
				if fi.Rejected && len(fi.Stale) == 0 {
					fi.Loaded, fi.Skipped = false, SkippedInvalid
				}
				files = append(files, fi)
			}
		}
		ws := ""
		if scope == ScopeProject || scope == ScopeLocal {
			ws = workspace
		}
		fi := FileInfo{File: st.fileLocked(scope, path, ws), Loaded: true}
		if ws != "" && inherited {
			fi.RulesOff = true
		}
		if ws != "" && !trusted {
			if untrusted {
				fi.Untrusted = !(scope == ScopeLocal && localAllow)
			} else {
				fi.Loaded = false
				if fi.Exists {
					fi.Skipped = SkippedUntrusted
				}
			}
		}
		if scope == ScopeManaged {
			var replaced bool
			if files, replaced = st.applyPolicyLocked(files, fi); replaced && fi.Loaded {
				fi.Loaded, fi.Skipped = false, SkippedPolicyHelper
			}
		}
		if scope == ScopeManaged && strings.TrimSpace(req.Managed) != "" {
			// The parent tier: under the managed files when they say
			// "merge", alone when there are none, else left out.
			admin := append(files[len(files)-len(st.dropIns):len(files):len(files)], fi)
			pf := FileInfo{File: parentFile(req.Managed), Loaded: true}
			switch {
			case !hasAdminTier(admin) || parentBehavior(admin) == "merge":
				files = append(files, fi)
				fi = pf
			default:
				pf.Loaded, pf.Skipped = false, "left out: the managed settings files are the policy tier (parentSettingsBehavior is not \"merge\")"
				files = append(files, fi)
				fi = pf
			}
		}
		if !sourceLoads(req.Sources, scope) {
			fi.Loaded = false
			if fi.Exists {
				fi.Skipped = SkippedBySources
			}
		}
		if fi.Loaded && fi.Rejected && len(fi.Stale) == 0 {
			// Skipped entirely; its problems are still reported.
			fi.Loaded, fi.Skipped = false, SkippedInvalid
		}
		files = append(files, fi)
	}
	// The plugin base: below the user file (pluginbase.go).
	files = append(files, pluginFiles(plugins)...)
	if st.paths.Global != "" {
		files = append(files, FileInfo{File: st.globalLocked(st.paths.Global), Loaded: true})
	}
	for i := range files {
		if fi := &files[i]; fi.Loaded && fi.Rejected && len(fi.Stale) == 0 {
			fi.Loaded, fi.Skipped = false, SkippedInvalid
		}
	}
	if pr := config.CurrentPolicy(); pr.Notice != "" && st.paths.Managed != "" {
		extra = append(extra, Diagnostic{Scope: ScopeManaged, File: config.PolicyHelperPath, Severity: SeverityWarning, Kind: KindNote, Message: pr.Notice})
	}
	if f := managedChangeable(st.paths.Managed, st.dropIns); f != "" {
		extra = append(extra, managedChangeableNote(f))
	}
	s := mergeWith(workspace, trusted, files, st.system, st.home, st.GlobalFile)
	s.Profile = req.Profile
	s.Sources = req.Sources
	s.Diagnostics = append(s.Diagnostics, extra...)
	st.snaps[key] = s
	return s
}

// Change reports one file whose content changed on disk.
type Change struct {
	Scope Scope
	Path  string
	// Workspace is the workspace of a project or local file; empty for
	// the user and managed files (which concern every workspace).
	Workspace string
	// Keys are the known keys whose effective value in this file
	// changed, sorted.
	Keys []string
	// Errors is the number of error diagnostics of the new content.
	Errors int
	// Profile is the profile name when the file is a profile.
	Profile string
}

func changedKeys(old, cur *File) []string {
	seen := map[string]bool{}
	var out []string
	for k, v := range cur.Values {
		seen[k] = true
		if ov, ok := old.Values[k]; !ok || !reflect.DeepEqual(ov, v) {
			out = append(out, k)
		}
	}
	for k := range old.Values {
		if !seen[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func errorCount(f *File) int {
	n := 0
	for _, d := range f.Diagnostics {
		if d.Severity == SeverityError {
			n++
		}
	}
	return n
}

// reloadLocked re-reads one cached path and reports whether its state on
// disk changed.
func (st *Store) reloadLocked(path string) (Change, bool) {
	old := st.files[path]
	if old == nil {
		return Change{}, false
	}
	exists, data, problem := probe(path)
	switch {
	case !exists && !old.Exists:
		return Change{}, false
	case exists && old.Exists && problem == nil && old.data != nil && bytes.Equal(data, old.data):
		return Change{}, false
	case exists && old.Exists && problem != nil && old.data == nil &&
		len(old.Diagnostics) == 1 && strings.HasPrefix(old.Diagnostics[0].Message, unreadableMessage(problem)):
		return Change{}, false // still unreadable, same reason
	}
	cur := buildAny(old, path, exists, data, problem)
	st.files[path] = cur
	return Change{Scope: old.Scope, Path: path, Workspace: st.owner[path], Keys: changedKeys(old, cur), Errors: errorCount(cur), Profile: old.Profile}, true
}

// Refresh re-reads every watched file and returns those that changed.
// Workspaces nobody asked about for a while stop being watched.
func (st *Store) Refresh() []Change {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	for ws, t := range st.used {
		if now.Sub(t) > workspaceIdle {
			delete(st.used, ws)
			for path, owner := range st.owner {
				if owner == ws {
					delete(st.owner, path)
					delete(st.files, path)
				}
			}
			for k := range st.snaps {
				if k.workspace == ws {
					delete(st.snaps, k)
				}
			}
		}
	}
	paths := make([]string, 0, len(st.files))
	for p := range st.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var out []Change
	for _, p := range paths {
		if c, ok := st.reloadLocked(p); ok {
			out = append(out, c)
		}
	}
	// A managed drop-in that appeared or went away.
	if st.paths.Managed != "" {
		if cur := ManagedDropIns(st.paths.Managed); !reflect.DeepEqual(cur, st.dropIns) {
			keep := map[string]bool{}
			for _, d := range cur {
				keep[d] = true
			}
			for _, d := range st.dropIns {
				if !keep[d] {
					delete(st.files, d)
				}
			}
			st.dropIns = cur
			out = append(out, Change{Scope: ScopeManaged, Path: strings.TrimSuffix(st.paths.Managed, ".json") + ".d"})
		}
	}
	// A policy helper refresh that changed the managed tier.
	if st.policyGen != 0 && config.PolicyGeneration() != st.policyGen {
		out = append(out, Change{Scope: ScopeManaged, Path: config.PolicyHelperPath})
	}
	if len(out) > 0 {
		st.snaps = map[snapKey]*Snapshot{}
	}
	return out
}

// SkippedPolicyHelper is FileInfo.Skipped of a managed file whose
// settings the policy helper's output replaces.
const SkippedPolicyHelper = "replaced by the policy helper's output"

// applyPolicyLocked runs the policy helpers the managed files name
// (config.ManagedPolicy) and puts their output in the managed tier:
// above the managed files, which it replaces unless the entry says
// "merge". files ends with the managed drop-ins (highest first); base is
// the managed file, not yet in files. replaced reports that the output
// replaces the managed files: the drop-ins are marked skipped here, the
// caller marks base.
func (st *Store) applyPolicyLocked(files []FileInfo, base FileInfo) (out []FileInfo, replaced bool) {
	n := len(st.dropIns)
	if n > len(files) {
		n = len(files)
	}
	admin := append(append([]FileInfo{}, files[len(files)-n:]...), base)
	doc := map[string]any{}
	for i := len(admin) - 1; i >= 0; i-- { // lowest first
		if fi := admin[i]; fi.File != nil && fi.Loaded && fi.Tree != nil {
			for _, k := range []string{"policyHelper", "policyHelpers"} {
				if v, ok := fi.Tree[k]; ok {
					doc[k] = v
				}
			}
		}
	}
	res := config.ManagedPolicy(doc)
	if res.Settings == nil {
		st.policyGen, st.policyFile = res.Generation, nil
		return files, false
	}
	if st.policyFile == nil || st.policyGen != res.Generation {
		data, err := json.Marshal(res.Settings)
		if err != nil {
			return files, false
		}
		f := Parse(ScopeManaged, res.From, data)
		f.Exists = true
		st.policyFile, st.policyGen = f, res.Generation
	}
	helper := FileInfo{File: st.policyFile, Loaded: true}
	out = append(append([]FileInfo{}, files[:len(files)-n]...), helper)
	for _, fi := range files[len(files)-n:] {
		if !res.Merge && fi.Loaded {
			fi.Loaded, fi.Skipped = false, SkippedPolicyHelper
		}
		out = append(out, fi)
	}
	return out, !res.Merge
}

// Workspaces lists the watched workspaces.
func (st *Store) Workspaces() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]string, 0, len(st.used))
	for ws := range st.used {
		out = append(out, ws)
	}
	sort.Strings(out)
	return out
}

// globalLocked returns the cached env layer of the global state file.
func (st *Store) globalLocked(path string) *File {
	if f, ok := st.files[path]; ok {
		return f
	}
	exists, data, problem := probe(path)
	f := buildGlobal(path, exists, data, problem)
	st.files[path] = f
	return f
}

// buildGlobal reads the "env" of the global state file (~/.sxh.json), the
// lowest source of env as in Claude Code. The file is not a settings
// file: its other members, and a file that cannot be read, are not
// reported here.
func buildGlobal(path string, exists bool, data []byte, problem error) *File {
	f := missingFile(ScopeGlobal, path)
	if !exists || problem != nil {
		return f
	}
	f.Exists, f.data = true, data
	doc, err := decodeJSON(data)
	top, isObj := doc.(map[string]any)
	if err != nil || !isObj {
		return f
	}
	env, has := top[KeyEnv]
	if !has {
		return f
	}
	c := &vctx{}
	clean, keep := rec(str().coerced()).validate(env, KeyEnv, KeyEnv, c)
	m, isMap := clean.(map[string]any)
	if !keep || c.fatal() || !isMap {
		return f
	}
	for _, name := range sortedKeys(m) {
		val, _ := m[name].(string)
		if why := envKeyProblem(name, val); why != "" {
			delete(m, name)
		}
	}
	f.Tree = map[string]any{KeyEnv: m}
	f.Values = valuesOf(f.Tree)
	return f
}
