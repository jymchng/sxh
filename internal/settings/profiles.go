package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Profiles: named settings files a session selects (docs/config.md,
// "Profiles"). A profile has the schema of settings.json plus an optional
// "description". It lives in the user profile directory (next to the user
// settings file: $XDG_CONFIG_HOME/sxh/profiles/<name>.json) or in the
// project (<workspace>/.sxh/profiles/<name>.json, trusted workspaces
// only); a project profile shadows a user profile of the same name. The
// active profile of a session is the ScopeProfile layer of its snapshot.

// RedactedValue replaces the value of an env variable shown to a reader
// who may not see it; the variable names stay.
const RedactedValue = "<redacted>"

// RedactEnv returns settings JSON text (a profile, session settings) with
// every value of its "env" object replaced by RedactedValue. The second
// result reports whether anything was hidden. Text that is not a JSON
// object is replaced as a whole when it is not empty.
func RedactEnv(text string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return text, false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &obj) != nil || obj == nil {
		return `"` + RedactedValue + `"`, true
	}
	raw, has := obj[KeyEnv]
	if !has {
		return text, false
	}
	shown := make(map[string]any, len(obj))
	for k, v := range obj {
		shown[k] = v
	}
	var env map[string]json.RawMessage
	if json.Unmarshal(raw, &env) == nil {
		if len(env) == 0 {
			return text, false
		}
		masked := make(map[string]string, len(env))
		for k := range env {
			masked[k] = RedactedValue
		}
		shown[KeyEnv] = masked
	} else {
		shown[KeyEnv] = RedactedValue
	}
	// No HTML escaping: "<redacted>" must read as written.
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(shown)
	return strings.TrimSuffix(out.String(), "\n"), true
}

// RedactEnvObject is RedactEnv for text that is itself an env object
// ({"NAME": "value"}), such as a session's launch environment.
func RedactEnvObject(text string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return text, false
	}
	wrapped, hidden := RedactEnv(`{"` + KeyEnv + `":` + text + `}`)
	if !hidden {
		return text, false
	}
	inner, ok := strings.CutPrefix(wrapped, `{"`+KeyEnv+`":`)
	if !ok || !strings.HasSuffix(inner, "}") {
		return `"` + RedactedValue + `"`, true
	}
	return strings.TrimSuffix(inner, "}"), true
}

// ProfilesDirName is the directory of profile files in a scope.
const ProfilesDirName = "profiles"

var profileNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidProfileName reports whether s can name a profile.
func ValidProfileName(s string) bool { return profileNameRE.MatchString(s) }

// Profile errors.
var (
	// ErrProfileName: the name does not match ^[a-z0-9][a-z0-9_-]{0,63}$.
	ErrProfileName = errors.New("settings: invalid profile name")
	// ErrProfileNotFound: no such profile in the scope.
	ErrProfileNotFound = errors.New("settings: profile not found")
)

// UserProfilesDir is the user profile directory ("" when the user scope
// is disabled).
func (st *Store) UserProfilesDir() string {
	if st.paths.User == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(st.paths.User), ProfilesDirName)
}

// ProjectProfilesDir is the project profile directory of a workspace.
func ProjectProfilesDir(workspace string) string {
	return filepath.Join(workspace, ProjectDir, ProfilesDirName)
}

// ProfilePath returns the file of a profile in a scope (ScopeUser or
// ScopeProject); "" when the scope has no directory here.
func (st *Store) ProfilePath(name string, scope Scope, workspace string) string {
	switch scope {
	case ScopeUser:
		if d := st.UserProfilesDir(); d != "" {
			return filepath.Join(d, name+".json")
		}
	case ScopeProject:
		if workspace != "" {
			return filepath.Join(ProjectProfilesDir(workspace), name+".json")
		}
	}
	return ""
}

func buildProfile(name string, where Scope, path string, exists bool, data []byte, problem error, prev *File) *File {
	var f *File
	switch {
	case !exists:
		f = missingFile(ScopeProfile, path)
	case problem != nil:
		f = unreadableFile(ScopeProfile, path, problem)
	default:
		f = parseAs(ScopeProfile, where, path, data)
	}
	f.Profile, f.ProfileScope = name, where
	if prev == nil || !exists {
		return f
	}
	// Same last-valid-value rules as the other files (store.go, build).
	if f.SyntaxError {
		for k, v := range prev.Values {
			f.Values[k] = v
			f.Stale[k] = true
		}
		f.Description = prev.Description
		if len(prev.Values) > 0 {
			for i := range f.Diagnostics {
				f.Diagnostics[i].Message += "; the last valid version of the file stays in effect"
			}
		}
		return f
	}
	for k := range f.Invalid {
		if v, ok := prev.Values[k]; ok {
			f.Values[k] = v
			f.Stale[k] = true
		}
	}
	return f
}

// profileFileLocked returns the cached file of a profile in one scope,
// reading it on first use.
func (st *Store) profileFileLocked(name string, where Scope, workspace string) *File {
	path := st.ProfilePath(name, where, workspace)
	if path == "" {
		return nil
	}
	if f, ok := st.files[path]; ok {
		return f
	}
	exists, data, problem := probe(path)
	f := buildProfile(name, where, path, exists, data, problem, nil)
	st.files[path] = f
	if where == ScopeProject {
		st.owner[path] = workspace
	}
	return f
}

// profileLocked resolves a profile name for a workspace: the project
// profile of a trusted workspace, else the user profile; nil when neither
// exists. Both candidates stay watched, so creating one later is seen.
func (st *Store) profileLocked(name, workspace string, trusted bool) *File {
	if !ValidProfileName(name) {
		return nil
	}
	if trusted && workspace != "" {
		if f := st.profileFileLocked(name, ScopeProject, workspace); f != nil && f.Exists {
			return f
		}
	}
	if f := st.profileFileLocked(name, ScopeUser, workspace); f != nil && f.Exists {
		return f
	}
	return nil
}

// ProfileInfo describes one profile file.
type ProfileInfo struct {
	Name string
	// Scope is ScopeUser or ScopeProject.
	Scope       Scope
	Path        string
	Description string
	// Valid is false when the file has error diagnostics; Error is the
	// first of them.
	Valid bool
	Error string
	// Shadowed reports a user profile hidden by a project profile of the
	// same name; Skipped a project profile of an untrusted workspace.
	Shadowed bool
	Skipped  string
	// File is the parsed file.
	File *File
}

func profileInfo(f *File) ProfileInfo {
	p := ProfileInfo{Name: f.Profile, Scope: f.ProfileScope, Path: f.Path, Description: f.Description, Valid: true, File: f}
	for _, d := range f.Diagnostics {
		if d.Severity == SeverityError {
			p.Valid, p.Error = false, d.String()
			break
		}
	}
	return p
}

func listDir(dir string, where Scope) []ProfileInfo {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []ProfileInfo
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || !ValidProfileName(name) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		exists, data, problem := probe(path)
		if !exists {
			continue
		}
		out = append(out, profileInfo(buildProfile(name, where, path, exists, data, problem, nil)))
	}
	return out
}

// Profiles lists the profiles available to a workspace, read from disk:
// project profiles first, then user profiles, each sorted by name.
// Project profiles of an untrusted workspace are listed as skipped.
func (st *Store) Profiles(workspace string, trusted bool) []ProfileInfo {
	var out []ProfileInfo
	project := map[string]bool{}
	if workspace != "" {
		list := listDir(ProjectProfilesDir(workspace), ScopeProject)
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		for _, p := range list {
			if !trusted {
				p.Skipped = "untrusted workspace"
			} else {
				project[p.Name] = true
			}
			out = append(out, p)
		}
	}
	if d := st.UserProfilesDir(); d != "" {
		list := listDir(d, ScopeUser)
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		for _, p := range list {
			p.Shadowed = project[p.Name]
			out = append(out, p)
		}
	}
	return out
}

// Profile reads one profile from disk. scope "" resolves like a session
// does (project profile of a trusted workspace, else user).
func (st *Store) Profile(name string, scope Scope, workspace string, trusted bool) (ProfileInfo, error) {
	if !ValidProfileName(name) {
		return ProfileInfo{}, fmt.Errorf("%w: %q", ErrProfileName, name)
	}
	try := []Scope{scope}
	if scope == "" {
		try = []Scope{ScopeUser}
		if trusted {
			try = []Scope{ScopeProject, ScopeUser}
		}
	}
	for _, where := range try {
		path := st.ProfilePath(name, where, workspace)
		if path == "" {
			continue
		}
		exists, data, problem := probe(path)
		if !exists {
			continue
		}
		p := profileInfo(buildProfile(name, where, path, exists, data, problem, nil))
		if where == ScopeProject && !trusted {
			p.Skipped = "untrusted workspace"
		}
		return p, nil
	}
	return ProfileInfo{}, fmt.Errorf("%w: %q", ErrProfileNotFound, name)
}

// CheckProfile parses profile content for a scope without writing it.
func CheckProfile(name string, where Scope, content []byte) *File {
	return buildProfile(name, where, "profile "+name, true, content, nil, nil)
}

// SaveProfile validates and writes a profile (mode 0600, atomically).
// Content with error diagnostics is refused (ErrInvalid) and nothing is
// written. It returns the path and whether the file was created.
func (st *Store) SaveProfile(name string, where Scope, workspace string, content []byte) (string, bool, error) {
	if !ValidProfileName(name) {
		return "", false, fmt.Errorf("%w: %q (lowercase letters, digits, - and _; at most 64 characters)", ErrProfileName, name)
	}
	if where != ScopeUser && where != ScopeProject {
		return "", false, invalidf("a profile is saved in the user or project scope")
	}
	path := st.ProfilePath(name, where, workspace)
	if path == "" {
		return "", false, fmt.Errorf("%w: %s", ErrNoScope, where)
	}
	if _, err := parseODoc(content); err != nil || len(bytes.TrimSpace(content)) == 0 {
		return "", false, invalidf("a profile is a JSON object")
	}
	f := CheckProfile(name, where, content)
	for _, d := range f.Diagnostics {
		if d.Severity == SeverityError {
			return "", false, invalidf("%s", strings.TrimPrefix(d.String(), "profile "+name+":"))
		}
		if d.Key == KeyDefaultMode || d.Key == KeyDefaultProf {
			return "", false, invalidf("%s: %s", d.Key, d.Message)
		}
	}
	var out bytes.Buffer
	if err := json.Indent(&out, bytes.TrimSpace(content), "", "  "); err != nil {
		return "", false, invalidf("a profile is a JSON object")
	}
	out.WriteByte('\n')
	ws := ""
	if where == ScopeProject {
		ws = workspace
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	_, statErr := os.Lstat(path)
	if err := writeAtomic(path, ws, out.Bytes(), ScopeProfile); err != nil {
		return "", false, err
	}
	_ = os.Chmod(path, 0o600)
	return path, errors.Is(statErr, os.ErrNotExist), nil
}

// DeleteProfile removes a profile file.
func (st *Store) DeleteProfile(name string, where Scope, workspace string) (string, error) {
	if !ValidProfileName(name) {
		return "", fmt.Errorf("%w: %q", ErrProfileName, name)
	}
	path := st.ProfilePath(name, where, workspace)
	if path == "" {
		return "", fmt.Errorf("%w: %s", ErrNoScope, where)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %q in the %s scope", ErrProfileNotFound, name, where)
		}
		return "", fmt.Errorf("settings: delete %s: %w", path, err)
	}
	return path, nil
}
