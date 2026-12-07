package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Op is an update operation.
type Op string

const (
	// OpSet replaces the value of a key (or of one entry of a map key,
	// addressed as "env.NAME").
	OpSet Op = "set"
	// OpUnset removes a key (or one map entry).
	OpUnset Op = "unset"
	// OpAdd appends entries to a list key (existing entries are kept
	// once).
	OpAdd Op = "add"
	// OpRemove removes entries from a list key.
	OpRemove Op = "remove"
)

// Update errors.
var (
	// ErrReadOnly: the managed scope is never written by the daemon.
	ErrReadOnly = errors.New("settings: the managed scope is read-only")
	// ErrNoScope: the scope has no file here (no workspace, or a disabled
	// user scope).
	ErrNoScope = errors.New("settings: the scope has no file")
	// ErrUnknownKey: the key is not a settings key.
	ErrUnknownKey = errors.New("settings: unknown key")
	// ErrInvalid: the operation or value is not valid for the key.
	ErrInvalid = errors.New("settings: invalid value")
	// ErrBrokenFile: the file on disk is not valid JSON; the daemon does
	// not overwrite a file it cannot read back.
	ErrBrokenFile = errors.New("settings: the file has syntax errors")
)

// GitIgnore outcomes of creating the local file.
const (
	GitIgnoreAdded   = "added"
	GitIgnoreAlready = "already_ignored"
	GitIgnoreNoRepo  = "not_a_repository"
	GitIgnoreFailed  = "failed"
)

// UpdateResult describes an applied update.
type UpdateResult struct {
	Scope Scope
	Path  string
	// Key is the key definition the update addressed.
	Key *Key
	// Changed is false when the file already had the requested content
	// (nothing was written).
	Changed bool
	// Created reports that the file did not exist before.
	Created bool
	// GitIgnore is set when the local file was created: what happened to
	// the workspace's git exclude file (GitIgnore* constants).
	GitIgnore string
	// File is the file as loaded after the update.
	File *File
}

// SplitKey resolves a key address: a key name, or "<map key>.<entry>"
// ("env.NAME").
func SplitKey(addr string) (k *Key, entry string, err error) {
	if k, ok := keyIndex[addr]; ok {
		return k, "", nil
	}
	if i := strings.IndexByte(addr, '.'); i > 0 {
		if mk, ok := keyIndex[addr[:i]]; ok && mk.Type == TypeStringMap && addr[i+1:] != "" {
			return mk, addr[i+1:], nil
		}
	}
	return nil, "", fmt.Errorf("%w %q (known keys: %s)", ErrUnknownKey, addr, strings.Join(KeyNames(), ", "))
}

// odoc is a JSON object that keeps the order and the raw text of its
// members, so rewriting a file preserves keys this package does not know.
type odoc struct {
	keys []string
	vals map[string]json.RawMessage
}

func parseODoc(data []byte) (*odoc, error) {
	d := &odoc{vals: map[string]json.RawMessage{}}
	if len(bytes.TrimSpace(data)) == 0 {
		return d, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("not a JSON object")
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := kt.(string)
		if !ok {
			return nil, errors.New("not a JSON object")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		if _, dup := d.vals[name]; !dup {
			d.keys = append(d.keys, name)
		}
		d.vals[name] = raw
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("unexpected data after the JSON object")
	}
	return d, nil
}

func (d *odoc) set(name string, raw json.RawMessage) {
	if _, ok := d.vals[name]; !ok {
		d.keys = append(d.keys, name)
	}
	d.vals[name] = raw
}

func (d *odoc) del(name string) {
	if _, ok := d.vals[name]; !ok {
		return
	}
	delete(d.vals, name)
	for i, k := range d.keys {
		if k == name {
			d.keys = append(d.keys[:i], d.keys[i+1:]...)
			break
		}
	}
}

func (d *odoc) marshal() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range d.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		name, _ := json.Marshal(k)
		b.Write(name)
		b.WriteByte(':')
		b.Write(bytes.TrimSpace(d.vals[k]))
	}
	b.WriteByte('}')
	return b.Bytes()
}

// getPath returns the raw value at a dotted key name (one or two
// segments).
func (d *odoc) getPath(name string) (json.RawMessage, bool, error) {
	head, rest, nested := strings.Cut(name, ".")
	raw, ok := d.vals[head]
	if !nested || !ok {
		return raw, ok, nil
	}
	sub, err := parseODoc(raw)
	if err != nil {
		return nil, false, fmt.Errorf("%q is not an object", head)
	}
	v, ok := sub.vals[rest]
	return v, ok, nil
}

// setPath sets (raw != nil) or deletes (raw == nil) the value at a dotted
// key name. An emptied parent object is removed.
func (d *odoc) setPath(name string, raw json.RawMessage) error {
	head, rest, nested := strings.Cut(name, ".")
	if !nested {
		if raw == nil {
			d.del(head)
		} else {
			d.set(head, raw)
		}
		return nil
	}
	sub := &odoc{vals: map[string]json.RawMessage{}}
	if cur, ok := d.vals[head]; ok {
		var err error
		if sub, err = parseODoc(cur); err != nil {
			return fmt.Errorf("%q is not an object", head)
		}
	}
	if raw == nil {
		sub.del(rest)
	} else {
		sub.set(rest, raw)
	}
	if len(sub.keys) == 0 {
		d.del(head)
	} else {
		d.set(head, sub.marshal())
	}
	return nil
}

func invalidf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// stringsOf decodes an add/remove operand: one string or a list of
// strings.
func stringsOf(value json.RawMessage) ([]string, error) {
	var one string
	if json.Unmarshal(value, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	if json.Unmarshal(value, &many) == nil && many != nil {
		return many, nil
	}
	return nil, invalidf("value must be a string or a list of strings")
}

// nextValue computes the new raw value of a key (nil = delete it) from
// its current raw value and an operation.
func nextValue(scope Scope, k *Key, entry string, op Op, cur json.RawMessage, has bool, value json.RawMessage) (json.RawMessage, error) {
	needValue := op != OpUnset
	if needValue && len(bytes.TrimSpace(value)) == 0 {
		return nil, invalidf("%s needs a value", op)
	}
	if entry != "" {
		// One entry of a map key.
		m := map[string]json.RawMessage{}
		if has {
			if json.Unmarshal(cur, &m) != nil || m == nil {
				return nil, invalidf("%s in the file is not an object; fix or unset it first", k.Name)
			}
		}
		switch op {
		case OpSet:
			var s string
			if json.Unmarshal(value, &s) != nil {
				return nil, invalidf("%s.%s must be a string", k.Name, entry)
			}
			m[entry] = value
		case OpUnset:
			delete(m, entry)
		default:
			return nil, invalidf("%s is not supported on %s.%s (use set or unset)", op, k.Name, entry)
		}
		if len(m) == 0 {
			return nil, nil
		}
		out, _ := json.Marshal(m)
		if _, _, err := decodeValue(k, out); err != nil {
			return nil, invalidf("%s: %v", k.Name, err)
		}
		return out, nil
	}
	switch op {
	case OpUnset:
		return nil, nil
	case OpSet:
		v, bad, err := decodeValue(k, value)
		if err != nil {
			return nil, invalidf("%s: %v", k.Name, err)
		}
		for i, msg := range bad {
			return nil, invalidf("%s[%d]: %s", k.Name, i, msg)
		}
		if msg := scopeRestriction(scope, k.Name, v); msg != "" {
			return nil, invalidf("%s: %s", k.Name, msg)
		}
		if k.Type == TypeObject {
			return v.(json.RawMessage), nil
		}
		out, _ := json.Marshal(v)
		return out, nil
	case OpAdd, OpRemove:
		if k.Type != TypeStringList {
			return nil, invalidf("%s is not supported on %s (not a list; use set or unset)", op, k.Name)
		}
		operands, err := stringsOf(value)
		if err != nil {
			return nil, err
		}
		var items []json.RawMessage
		if has {
			if json.Unmarshal(cur, &items) != nil {
				return nil, invalidf("%s in the file is not a list; fix or unset it first", k.Name)
			}
		}
		text := func(raw json.RawMessage) (string, bool) {
			var s string
			return s, json.Unmarshal(raw, &s) == nil
		}
		if op == OpAdd {
			present := map[string]bool{}
			for _, it := range items {
				if s, ok := text(it); ok {
					present[s] = true
				}
			}
			for _, s := range operands {
				s = strings.TrimSpace(s)
				if k.checkItem != nil {
					if err := k.checkItem(s); err != nil {
						return nil, invalidf("%s: %v", k.Name, err)
					}
				}
				if !present[s] {
					present[s] = true
					raw, _ := json.Marshal(s)
					items = append(items, raw)
				}
			}
		} else {
			drop := map[string]bool{}
			for _, s := range operands {
				drop[strings.TrimSpace(s)] = true
			}
			kept := items[:0:0]
			for _, it := range items {
				if s, ok := text(it); ok && drop[s] {
					continue
				}
				kept = append(kept, it)
			}
			items = kept
		}
		if len(items) == 0 {
			return nil, nil
		}
		out, _ := json.Marshal(items)
		return out, nil
	}
	return nil, invalidf("unknown operation %q (accepted: set, unset, add, remove)", op)
}

// Update applies one operation to the file of a scope and reloads it.
// The write is atomic and keeps every key of the file this package does
// not know. workspace is required for the project and local scopes.
func (st *Store) Update(workspace string, scope Scope, key string, op Op, value json.RawMessage) (*UpdateResult, error) {
	if scope == ScopeManaged {
		return nil, ErrReadOnly
	}
	k, entry, err := SplitKey(key)
	if err != nil {
		return nil, err
	}
	path := st.PathFor(scope, workspace)
	if path == "" {
		return nil, fmt.Errorf("%w: %s", ErrNoScope, scope)
	}
	ws := ""
	if scope == ScopeProject || scope == ScopeLocal {
		ws = workspace
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	exists, data, problem := probe(path)
	if problem != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrBrokenFile, path, problem)
	}
	doc, err := parseODoc(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: fix the file, then retry", ErrBrokenFile, path)
	}
	cur, has, err := doc.getPath(k.Name)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrBrokenFile, path, err)
	}
	next, err := nextValue(scope, k, entry, op, cur, has, value)
	if err != nil {
		return nil, err
	}
	res := &UpdateResult{Scope: scope, Path: path, Key: k}
	same := (next == nil && !has) || (next != nil && has && jsonEqual(cur, next))
	if !same {
		if err := doc.setPath(k.Name, next); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrBrokenFile, path, err)
		}
		var out bytes.Buffer
		if err := json.Indent(&out, doc.marshal(), "", "  "); err != nil {
			return nil, fmt.Errorf("settings: encode %s: %w", path, err)
		}
		out.WriteByte('\n')
		if err := writeAtomic(path, ws, out.Bytes(), scope); err != nil {
			return nil, err
		}
		res.Changed, res.Created = true, !exists
		if res.Created && scope == ScopeLocal {
			res.GitIgnore = ensureGitIgnored(workspace, path)
		}
	}
	// Reload: the cache and every snapshot reflect the write at once.
	if _, ok := st.files[path]; ok {
		st.reloadLocked(path)
	} else {
		st.fileLocked(scope, path, ws)
	}
	st.snaps = map[snapKey]*Snapshot{}
	res.File = st.files[path]
	return res, nil
}

func jsonEqual(a, b json.RawMessage) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return false
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

// writeAtomic replaces path with data through a temporary file in the
// same directory. For a workspace file the directory must resolve inside
// the workspace (a symbolic link must not redirect the write).
func writeAtomic(path, workspace string, data []byte, scope Scope) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("settings: create %s: %w", dir, err)
	}
	if workspace != "" {
		realDir, err1 := filepath.EvalSymlinks(dir)
		realWS, err2 := filepath.EvalSymlinks(workspace)
		if err1 != nil || err2 != nil {
			return fmt.Errorf("settings: resolve %s: %v", dir, errors.Join(err1, err2))
		}
		if rel, err := filepath.Rel(realWS, realDir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("settings: %s resolves outside the workspace; refusing to write", dir)
		}
	}
	mode := os.FileMode(0o600)
	if scope == ScopeProject {
		mode = 0o644
	}
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("settings: write %s: %w", path, err)
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("settings: write %s: %w", path, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("settings: write %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("settings: write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("settings: write %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		cleanup()
		return fmt.Errorf("settings: write %s: %w", path, err)
	}
	return nil
}

// gitRun runs git in dir without inheriting repository-selecting
// environment variables.
func gitRun(dir string, args ...string) (string, int) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") || strings.HasPrefix(kv, "GIT_INDEX_FILE=") {
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", ee.ExitCode()
		}
		return "", -1
	}
	return strings.TrimRight(string(out), "\r\n"), 0
}

// ensureGitIgnored makes git ignore the local settings file of a
// workspace, as Claude Code does for settings.local.json. It appends the
// file to the repository's exclude file ($GIT_DIR/info/exclude), which is
// local to the clone, so no tracked file changes. Nothing happens outside
// a git repository or when the file is already ignored.
func ensureGitIgnored(workspace, path string) string {
	if out, code := gitRun(workspace, "rev-parse", "--is-inside-work-tree"); code != 0 || out != "true" {
		if code == -1 {
			return GitIgnoreFailed // git is not installed
		}
		return GitIgnoreNoRepo
	}
	if _, code := gitRun(workspace, "check-ignore", "-q", path); code == 0 {
		return GitIgnoreAlready
	}
	top, code := gitRun(workspace, "rev-parse", "--show-toplevel")
	if code != 0 || top == "" {
		return GitIgnoreFailed
	}
	exclude, code := gitRun(workspace, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if code != 0 || exclude == "" {
		return GitIgnoreFailed
	}
	realPath := path
	if d, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		realPath = filepath.Join(d, filepath.Base(path))
	}
	realTop := top
	if d, err := filepath.EvalSymlinks(top); err == nil {
		realTop = d
	}
	rel, err := filepath.Rel(realTop, realPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return GitIgnoreFailed
	}
	line := "/" + filepath.ToSlash(rel)
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		return GitIgnoreFailed
	}
	prev, _ := os.ReadFile(exclude)
	var b bytes.Buffer
	b.Write(prev)
	if len(prev) > 0 && !bytes.HasSuffix(prev, []byte("\n")) {
		b.WriteByte('\n')
	}
	b.WriteString(line + "\n")
	if err := os.WriteFile(exclude, b.Bytes(), 0o644); err != nil {
		return GitIgnoreFailed
	}
	return GitIgnoreAdded
}

// Member returns the raw value of a top-level member of a settings file
// (ok is false when the file or the member is missing).
func Member(path, name string) (raw json.RawMessage, ok bool, err error) {
	_, data, problem := probe(path)
	if problem != nil {
		return nil, false, fmt.Errorf("%w: %s: %v", ErrBrokenFile, path, problem)
	}
	doc, err := parseODoc(data)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %s: fix the file, then retry", ErrBrokenFile, path)
	}
	raw, ok = doc.vals[name]
	return raw, ok, nil
}

// RemoveMember removes a top-level member of a settings file, keeping
// every other member and their order; the write is atomic. It reports
// whether the member was there. A running daemon notices the change as
// it does any edit of the file.
func RemoveMember(path, name string) (removed bool, err error) {
	_, data, problem := probe(path)
	if problem != nil {
		return false, fmt.Errorf("%w: %s: %v", ErrBrokenFile, path, problem)
	}
	doc, err := parseODoc(data)
	if err != nil {
		return false, fmt.Errorf("%w: %s: fix the file, then retry", ErrBrokenFile, path)
	}
	if _, ok := doc.vals[name]; !ok {
		return false, nil
	}
	doc.del(name)
	var out bytes.Buffer
	if err := json.Indent(&out, doc.marshal(), "", "  "); err != nil {
		return false, fmt.Errorf("settings: encode %s: %w", path, err)
	}
	out.WriteByte('\n')
	return true, writeAtomic(path, "", out.Bytes(), ScopeUser)
}
