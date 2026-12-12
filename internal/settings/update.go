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

// SplitKey resolves a key address: a key name ("model",
// "permissions.allow", "statusLine.command"), or a place below one: one
// entry of a map ("env.NAME", "modelSettings.<model id>.effortLevel") or
// a member of an object the registry does not list separately. It
// returns the key's definition and what the address adds to its name.
func SplitKey(addr string) (k *Key, entry string, err error) {
	k, path, _, err := resolveAddr(addr)
	if err != nil {
		return nil, "", err
	}
	if n := len(k.path()); !k.Wildcard() && len(path) > n {
		entry = strings.Join(path[n:], ".")
	}
	return k, entry, nil
}

// KeyPath is the path of object members a key address names in a
// settings file ("env.MY_VAR" is ["env", "MY_VAR"]; an entry name keeps
// its dots: "modelSettings.gpt-5.5.effortLevel" is ["modelSettings",
// "gpt-5.5", "effortLevel"]), with the registered key it belongs to.
func KeyPath(addr string) (*Key, []string, error) {
	k, path, _, err := resolveAddr(addr)
	if err != nil {
		return nil, nil, err
	}
	return k, append([]string(nil), path...), nil
}

// TypeTextAt describes the value a key address accepts, as
// Key.TypeText does for a registered key ("" for an unknown address).
// An address below an object the schema does not detail ("providers",
// "daemon") is "any": a write there is checked as part of that object.
func TypeTextAt(addr string) string {
	_, _, n, err := resolveAddr(addr)
	if err != nil || n == nil {
		return ""
	}
	return n.describe()
}

// ReadAtDaemonStart reports whether sxh-daemon reads a key only when it
// starts, so that a change needs `sxh daemon restart`: the daemon-level
// keys ("providers", "daemon", "apiKeyHelper", "customHeadersHelper")
// and "proxyAuthHelper". Every other key is a session's: the daemon
// watches the settings files and applies it while it runs ("model" and
// "sandbox" too: sessions read them from their merged settings).
func ReadAtDaemonStart(name string) bool {
	head, _, _ := strings.Cut(name, ".")
	return daemonLevel(head) || head == "proxyAuthHelper"
}

// DaemonLevel reports whether a key belongs to the daemon rather than
// to a session: it is honoured in the user, flag and managed settings
// only (docs/daemon-settings.md).
func DaemonLevel(name string) bool { return daemonLevel(name) }

// resolveAddr finds the place a key address names: the registered key it
// belongs to (the address itself, the family of a map entry, or the
// nearest listed ancestor), the path of object members to it in a file,
// and the shape of the value there.
func resolveAddr(addr string) (*Key, []string, *node, error) {
	compile()
	unknown := func() (*Key, []string, *node, error) {
		return nil, nil, nil, fmt.Errorf("%w %q (the settings reference lists the keys: docs/config.md)", ErrUnknownKey, addr)
	}
	if k, ok := keyIndex[addr]; ok && !k.Wildcard() {
		return k, k.path(), k.node(), nil
	}
	if addr == "" || strings.ContainsAny(addr, "<>[]") {
		return unknown()
	}
	segs := strings.Split(addr, ".")
	var path, pattern []string
	cur := root
	for i := 0; i < len(segs); {
		if cur.kind == kindUnion {
			for _, a := range cur.alts {
				if a.kind == kindObject || a.kind == kindRecord {
					cur = a
					break
				}
			}
		}
		switch cur.kind {
		case kindObject:
			pn, ok := cur.props[segs[i]]
			if !ok {
				if cur.passthrough && len(cur.props) == 0 && cur != root && len(path) > 0 && !emptySeg(segs[i:]) {
					// A member of an object the schema keeps whole
					// without naming its members ("providers",
					// "daemon", "sandbox", "hooks"): the rest of the
					// address is a path of object members, and a write
					// there is validated as a part of that object. (An
					// object with named members, as "permissions",
					// takes those only.)
					free := &node{kind: kindAny, anchor: cur, anchorDepth: len(path)}
					path, pattern = append(path, segs[i:]...), append(pattern, segs[i:]...)
					k := listedKey(pattern[:free.anchorDepth])
					if k == nil {
						return unknown()
					}
					return k, path, free, nil
				}
				// Members the schema does not name are kept in a file
				// but never written.
				return unknown()
			}
			path, pattern = append(path, segs[i]), append(pattern, segs[i])
			cur, i = pn, i+1
		case kindRecord:
			// The entry name is the rest of the address, less the
			// members of the entry it goes on to name.
			rest := segs[i:]
			take := len(rest)
			if cur.values.kind == kindObject {
				for j := 1; j < len(rest); j++ {
					if walks(cur.values, rest[j:]) {
						take = j
						break
					}
				}
			}
			path, pattern = append(path, strings.Join(rest[:take], ".")), append(pattern, "<>")
			cur, i = cur.values, i+take
		default:
			return unknown()
		}
	}
	if k := listedKey(pattern); k != nil {
		return k, path, cur, nil
	}
	return unknown()
}

// listedKey is the registered key of an address pattern (entry names
// replaced by "<>"): the family the pattern names, else the nearest
// listed ancestor.
func listedKey(pattern []string) *Key {
	for n := len(pattern); n > 0; n-- {
		for _, k := range keys {
			ks := k.path()
			if len(ks) != n {
				continue
			}
			match := true
			for j := range ks {
				wild := strings.HasPrefix(ks[j], "<")
				match = match && ((pattern[j] == "<>" && wild) || (pattern[j] != "<>" && pattern[j] == ks[j]))
			}
			if match {
				return k
			}
		}
	}
	return nil
}

func emptySeg(segs []string) bool {
	for _, s := range segs {
		if s == "" {
			return true
		}
	}
	return false
}

// walks reports whether a chain of member names leads somewhere below an
// object node.
func walks(n *node, segs []string) bool {
	for _, seg := range segs {
		if n.kind != kindObject {
			return false
		}
		pn, ok := n.props[seg]
		if !ok {
			return false
		}
		n = pn
	}
	return true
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

// getPath returns the raw value at a path of object members.
func (d *odoc) getPath(path []string) (json.RawMessage, bool, error) {
	raw, ok := d.vals[path[0]]
	if len(path) == 1 || !ok {
		return raw, ok && len(path) == 1, nil
	}
	sub, err := parseODoc(raw)
	if err != nil {
		return nil, false, fmt.Errorf("%q is not an object", path[0])
	}
	v, ok, err := sub.getPath(path[1:])
	if err != nil {
		return nil, false, fmt.Errorf("%s.%v", path[0], err)
	}
	return v, ok, nil
}

// setPath sets (raw != nil) or deletes (raw == nil) the value at a path
// of object members. An emptied parent object is removed.
func (d *odoc) setPath(path []string, raw json.RawMessage) error {
	head := path[0]
	if len(path) == 1 {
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
	} else if raw == nil {
		return nil
	}
	if err := sub.setPath(path[1:], raw); err != nil {
		return err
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

// checkWrite validates a value about to be written at an address: the
// shape (strictly: a value a file would only tolerate is refused too),
// then the keys the scope may not set.
func checkWrite(scope Scope, k *Key, addr string, path []string, n *node, v any) (any, error) {
	strict := *n
	strict.lenient, strict.coerce = false, false
	c := &vctx{}
	clean, keep := strict.validate(v, addr, addr, c)
	for _, i := range c.issues {
		where := i.path
		if where == "" {
			where = addr
		}
		return nil, invalidf("%s: %s", where, i.message)
	}
	if !keep {
		return nil, invalidf("%s: invalid value", addr)
	}
	if msg := sourceRestriction(k, scope, scope, clean); msg != "" {
		return nil, invalidf("%s: %s", k.Name, msg)
	}
	// The listed keys inside the written value.
	if m, isObj := clean.(map[string]any); isObj {
		for _, sub := range entryKeys {
			sp := sub.path()
			if len(sp) <= len(path) || strings.Join(sp[:len(path)], ".") != strings.Join(path, ".") {
				continue
			}
			if sv, has := lookupPath(m, sp[len(path):]); has {
				if msg := sourceRestriction(sub, scope, scope, sv); msg != "" {
					return nil, invalidf("%s: %s", sub.Name, msg)
				}
			}
		}
	}
	// env: the names every file refuses, and those a project may not set.
	checkEnv := func(name string, val any) error {
		s, _ := val.(string)
		if why := envKeyProblem(name, s); why != "" {
			return invalidf("Env key %s is refused: %s", name, why)
		}
		if scope == ScopeProject || scope == ScopeLocal {
			if msg, refused := EnvRefused(name, s, projectFileLabel(scope, scope, "")); refused {
				return invalidf("%s", msg)
			}
		}
		return nil
	}
	switch {
	case len(path) == 1 && path[0] == KeyEnv:
		if m, isObj := clean.(map[string]any); isObj {
			for _, name := range sortedKeys(m) {
				if err := checkEnv(name, m[name]); err != nil {
					return nil, err
				}
			}
		}
	case len(path) == 2 && path[0] == KeyEnv:
		if err := checkEnv(path[1], clean); err != nil {
			return nil, err
		}
	}
	return clean, nil
}

// nextValue computes the new raw value at an address (nil = delete it)
// from its current raw value and an operation.
func nextValue(scope Scope, k *Key, addr string, path []string, n *node, op Op, cur json.RawMessage, has bool, value json.RawMessage) (json.RawMessage, error) {
	needValue := op != OpUnset
	if needValue && len(bytes.TrimSpace(value)) == 0 {
		return nil, invalidf("%s needs a value", op)
	}
	switch op {
	case OpUnset:
		return nil, nil
	case OpSet:
		v, err := decodeJSON(value)
		if err != nil {
			return nil, invalidf("%s: the value is not valid JSON", addr)
		}
		if _, isStr := v.(string); !isStr && n.kind == kindString && n.coerce {
			return nil, invalidf("%s must be a string", addr)
		}
		clean, err := checkWrite(scope, k, addr, path, n, v)
		if err != nil {
			return nil, err
		}
		// The client's own text is kept when validation changed nothing
		// (the order of an object's members matters to people).
		if jsonEqual(encodeJSON(v), encodeJSON(clean)) {
			var buf bytes.Buffer
			if json.Compact(&buf, value) == nil {
				return buf.Bytes(), nil
			}
		}
		return encodeJSON(clean), nil
	case OpAdd, OpRemove:
		if !n.isStringList() {
			return nil, invalidf("%s is not supported on %s (not a list of strings; use set or unset)", op, addr)
		}
		operands, err := stringsOf(value)
		if err != nil {
			return nil, err
		}
		var items []json.RawMessage
		if has {
			if json.Unmarshal(cur, &items) != nil {
				return nil, invalidf("%s in the file is not a list; fix or unset it first", addr)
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
				if n.items.rule != "" {
					if msg := ruleProblem(s, n.items.rule); msg != "" {
						return nil, invalidf("%s: Invalid permission rule %q: %s", addr, s, msg)
					}
				} else {
					if s == "" || strings.ContainsRune(s, 0) {
						return nil, invalidf("%s: empty entry", addr)
					}
					c := &vctx{}
					if _, keep := n.items.validate(s, addr, addr, c); !keep || len(c.issues) > 0 {
						msg := "invalid entry"
						if len(c.issues) > 0 {
							msg = c.issues[0].message
						}
						return nil, invalidf("%s: %s", addr, msg)
					}
				}
				if !present[s] {
					present[s] = true
					raw, _ := json.Marshal(s)
					items = append(items, raw)
				}
			}
			var list []any
			for _, it := range items {
				if s, ok := text(it); ok {
					list = append(list, s)
				}
			}
			if _, err := checkWrite(scope, k, addr, path, n, list); err != nil && len(list) == len(items) {
				return nil, err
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

// freeValue is nextValue for an address below an object whose members
// the schema does not name (resolveAddr's free path): the new value is
// any JSON, and what is validated is the listed object it belongs to
// (the anchor: "providers" for "providers.main.baseUrl") as the file
// would hold it after the write. data is the file's content.
func freeValue(scope Scope, k *Key, addr string, path []string, n *node, op Op, cur json.RawMessage, has bool, value, data []byte) (json.RawMessage, error) {
	var next json.RawMessage
	switch op {
	case OpUnset:
	case OpSet:
		if len(bytes.TrimSpace(value)) == 0 {
			return nil, invalidf("%s needs a value", op)
		}
		var buf bytes.Buffer
		if _, err := decodeJSON(value); err != nil || json.Compact(&buf, value) != nil {
			return nil, invalidf("%s: the value is not valid JSON", addr)
		}
		next = buf.Bytes()
	case OpAdd, OpRemove:
		operands, err := stringsOf(value)
		if err != nil {
			return nil, err
		}
		var items []json.RawMessage
		if has && json.Unmarshal(cur, &items) != nil {
			return nil, invalidf("%s is not supported on %s (not a list; use set or unset)", op, addr)
		}
		text := func(raw json.RawMessage) (string, bool) {
			var s string
			return s, json.Unmarshal(raw, &s) == nil
		}
		in := map[string]bool{}
		for _, s := range operands {
			in[s] = true
		}
		if op == OpAdd {
			for _, it := range items {
				if s, ok := text(it); ok {
					delete(in, s)
				}
			}
			for _, s := range operands {
				if in[s] {
					delete(in, s)
					raw, _ := json.Marshal(s)
					items = append(items, raw)
				}
			}
		} else {
			kept := items[:0:0]
			for _, it := range items {
				if s, ok := text(it); ok && in[s] {
					continue
				}
				kept = append(kept, it)
			}
			items = kept
		}
		if len(items) > 0 {
			next, _ = json.Marshal(items)
		}
	default:
		return nil, invalidf("unknown operation %q (accepted: set, unset, add, remove)", op)
	}
	// The anchor as the file would hold it.
	doc, err := parseODoc(data)
	if err != nil {
		return nil, invalidf("%s: %v", addr, err)
	}
	if err := doc.setPath(path, next); err != nil {
		return nil, invalidf("%s: %v", addr, err)
	}
	anchorPath := path[:n.anchorDepth]
	raw, ok, err := doc.getPath(anchorPath)
	if err != nil {
		return nil, invalidf("%s: %v", addr, err)
	}
	if !ok {
		return next, nil // the object emptied out with the last member
	}
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, invalidf("%s: the value is not valid JSON", addr)
	}
	if _, err := checkWrite(scope, k, strings.Join(anchorPath, "."), anchorPath, n.anchor, v); err != nil {
		return nil, err
	}
	return next, nil
}

// Update applies one operation to the file of a scope and reloads it.
// The write is atomic and keeps every key of the file this package does
// not know. workspace is required for the project and local scopes.
func (st *Store) Update(workspace string, scope Scope, key string, op Op, value json.RawMessage) (*UpdateResult, error) {
	if scope == ScopeManaged {
		return nil, ErrReadOnly
	}
	k, kpath, kn, err := resolveAddr(key)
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
	cur, has, err := doc.getPath(kpath)
	if err != nil {
		if kn.anchor != nil {
			return nil, invalidf("%s: %v in %s", key, err, path)
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrBrokenFile, path, err)
	}
	var next json.RawMessage
	if kn.anchor != nil {
		next, err = freeValue(scope, k, key, kpath, kn, op, cur, has, value, data)
	} else {
		next, err = nextValue(scope, k, key, kpath, kn, op, cur, has, value)
	}
	if err != nil {
		return nil, err
	}
	res := &UpdateResult{Scope: scope, Path: path, Key: k}
	same := (next == nil && !has) || (next != nil && has && jsonEqual(cur, next))
	if !same {
		if err := doc.setPath(kpath, next); err != nil {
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
			res.GitIgnore = EnsureGitIgnored(workspace, path)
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

// EnsureGitIgnored makes git ignore the local settings file of a
// workspace, as Claude Code does for settings.local.json. It appends the
// file to the repository's exclude file ($GIT_DIR/info/exclude), which is
// local to the clone, so no tracked file changes. Nothing happens outside
// a git repository or when the file is already ignored.
func EnsureGitIgnored(workspace, path string) string {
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

// WriteFile replaces a scope's settings file with data, atomically and
// with the checks of Update: for a project or local file the directory
// must resolve inside the workspace. The caller validates data (Parse).
func WriteFile(path, workspace string, data []byte, scope Scope) error {
	if scope == ScopeManaged {
		return ErrReadOnly
	}
	ws := ""
	if scope == ScopeProject || scope == ScopeLocal {
		ws = workspace
	}
	return writeAtomic(path, ws, data, scope)
}
