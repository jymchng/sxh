package configcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/settings"
)

// ---- values ----

// Value readings of `set`.
const (
	readAuto   = ""
	readJSON   = "json"
	readString = "string"
)

// candidates are the JSON values an argument of `set` may stand for, in
// the order they are tried: with --json the argument as JSON, with
// --string the argument as a string; otherwise the argument as JSON when
// it parses, then as a string. The key's validation picks the first one
// it accepts, so `true`, `90` and `["a"]` are what they look like where
// that is valid, and plain words are strings.
func candidates(arg, reading string) ([]json.RawMessage, error) {
	asString, _ := json.Marshal(arg)
	switch reading {
	case readJSON:
		if !json.Valid([]byte(arg)) {
			return nil, failf("--json: %q is not valid JSON", arg)
		}
		return []json.RawMessage{json.RawMessage(arg)}, nil
	case readString:
		return []json.RawMessage{asString}, nil
	}
	if json.Valid([]byte(arg)) && strings.TrimSpace(arg) != "" {
		return []json.RawMessage{json.RawMessage(arg), asString}, nil
	}
	return []json.RawMessage{asString}, nil
}

// update tries the candidates in order and returns the result of the
// first the key accepts, or the error that says most about the value.
func (r *run) update(t target, addr string, cands []json.RawMessage) (*settings.UpdateResult, json.RawMessage, error) {
	var errs []error
	for _, c := range cands {
		res, err := r.store().Update(t.workspace, t.scope, addr, settings.OpSet, c)
		if err == nil {
			return res, c, nil
		}
		if !errors.Is(err, settings.ErrInvalid) {
			return nil, nil, err
		}
		errs = append(errs, err)
	}
	// When the argument read as a string was refused because the key
	// takes no string, the JSON reading's error is the one about the
	// value.
	err := errs[len(errs)-1]
	if first := strings.TrimSpace(string(cands[0])); len(errs) > 1 &&
		(strings.Contains(err.Error(), "received string") || strings.HasPrefix(first, "{") || strings.HasPrefix(first, "[")) {
		// So is the error of an object or a list, which nobody types
		// as a string.
		err = errs[0]
	}
	return nil, nil, err
}

// typeHint is the line that follows a refused value: what the key takes.
func typeHint(addr string, err error) string {
	text := settings.TypeTextAt(addr)
	switch {
	case strings.Contains(err.Error(), "daemon-level"):
		// The key is not this file's to set; its type is not the point.
		return ""
	case text == "" || text == "any":
		if strings.HasPrefix(addr, settings.KeyProviders+".") {
			return "\nA new provider needs its type and a model at once: sxh config set providers.<name> '{\"type\":\"openai\",\"baseUrl\":\"…\",\"apiKeyEnv\":\"…\",\"model\":\"…\"}' (docs/daemon-settings.md)"
		}
		return ""
	case strings.HasPrefix(text, "list of "):
		return "\n" + addr + " takes a " + text + ": add entries with `sxh config add " + addr + " <values...>`, or set the whole list as JSON"
	}
	return "\n" + addr + " takes: " + text
}

// ---- secrets ----

// secretName reports an environment variable whose name says that it
// holds a secret.
func secretName(name string) bool {
	n := strings.ToUpper(name)
	return strings.HasSuffix(n, "API_KEY") || strings.HasSuffix(n, "APIKEY") || strings.HasSuffix(n, "TOKEN") ||
		strings.Contains(n, "SECRET") || strings.Contains(n, "PASSWORD") || strings.Contains(n, "PASSWD")
}

// secretNames lists the env variables a write sets whose name looks
// like a secret's.
func secretNames(kpath []string, value json.RawMessage) []string {
	if len(kpath) == 0 || kpath[0] != settings.KeyEnv {
		return nil
	}
	if len(kpath) == 2 {
		if secretName(kpath[1]) {
			return []string{kpath[1]}
		}
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(value, &m) != nil {
		return nil
	}
	var out []string
	for name := range m {
		if secretName(name) {
			out = append(out, name)
		}
	}
	return out
}

const secretAdvice = "Settings files are plain text. Keep an API key out of them: store it with `sxh auth set <provider>`, or name its environment variable in the provider (apiKeyEnv)."

// ---- after a write ----

// higher lists the scopes above one, highest first, among the files
// this command reads.
func higher(scope settings.Scope) []settings.Scope {
	order := []settings.Scope{settings.ScopeManaged, settings.ScopeLocal, settings.ScopeProject, settings.ScopeUser}
	for i, s := range order {
		if s == scope {
			return order[:i]
		}
	}
	return nil
}

// scopeNoun names a scope's file in a sentence.
func scopeNoun(s settings.Scope) string {
	return string(s) + " settings"
}

// created says that a write made the file, and that git now ignores a
// new local file.
func (r *run) created(t target, res *settings.UpdateResult) {
	if res.Created {
		fmt.Fprintf(r.Stdout, "Created %s\n", r.show(res.Path, t.workspace))
	}
	if res.GitIgnore == settings.GitIgnoreAdded {
		fmt.Fprintf(r.Stdout, "git now ignores %s (added to .git/info/exclude)\n", r.show(res.Path, t.workspace))
	}
}

// after prints what follows a write: the value a higher file still
// sets, and the restart a daemon key needs.
func (r *run) after(p *cmdline.Parsed, t target, res *settings.UpdateResult, addr string, kpath []string, wrote bool) error {
	if wrote {
		// A higher file that sets the same single value wins.
		snap := r.snapshot(t.workspace)
		if v, ok := lookup(snap.Tree, kpath); !ok || scalar(v) {
			up := map[settings.Scope]bool{}
			for _, s := range higher(t.scope) {
				up[s] = true
			}
			for _, f := range loaded(snap) {
				if !up[f.Scope] {
					continue
				}
				if hv, ok := lookup(f.Tree, kpath); ok && scalar(hv) {
					fmt.Fprintf(r.Stdout, "Note: the %s (%s) set %s too, to %s, and win over the %s.\n",
						scopeNoun(f.Scope), r.show(f.Path, t.workspace), addr, compact(hv), scopeNoun(t.scope))
					break
				}
			}
		}
	}
	return r.restartNote(p, addr, res.Changed)
}

// restartNote handles a changed key that sxh-daemon reads only when it
// starts: with --restart the daemon is restarted now, otherwise a
// running daemon restarts itself once no turn runs (OWN-101), and the
// line says so.
func (r *run) restartNote(p *cmdline.Parsed, addr string, changed bool) error {
	if !changed || !settings.ReadAtDaemonStart(addr) {
		return nil
	}
	head, _, _ := strings.Cut(addr, ".")
	running := r.DaemonRunning != nil && r.DaemonRunning()
	switch {
	case p.Has("restart") && !running:
		fmt.Fprintf(r.Stdout, "sxh-daemon is not running: it reads %s when it starts.\n", head)
	case p.Has("restart"):
		fmt.Fprintf(r.Stdout, "sxh-daemon reads %s when it starts: restarting it.\n", head)
		if r.Restart == nil {
			return failf("cannot restart sxh-daemon from here: run `sxh daemon restart`")
		}
		if err := r.Restart(r.Stdout, r.Stderr); err != nil {
			return failf("sxh daemon restart: %v", err)
		}
	case running:
		fmt.Fprintf(r.Stdout, "sxh-daemon reads %s when it starts: it restarts itself to apply it once no turn is running (give --restart to restart it now).\n", head)
	}
	return nil
}

// writable refuses the scopes no command writes.
func (r *run) writable(t target) error {
	if t.scope == settings.ScopeManaged {
		return settings.ErrReadOnly
	}
	return nil
}

// ---- set, unset, add, remove ----

func (r *run) cmdSet(p *cmdline.Parsed) error {
	addr, arg := p.Args[0], p.Args[1]
	t, err := r.target(p, settings.ScopeUser)
	if err != nil {
		return err
	}
	if err := r.writable(t); err != nil {
		return err
	}
	if p.Has("json") && p.Has("string") {
		return failf("--json and --string exclude each other")
	}
	reading := readAuto
	switch {
	case p.Has("json"):
		reading = readJSON
	case p.Has("string"):
		reading = readString
	}
	_, kpath, err := settings.KeyPath(addr)
	if err != nil {
		return err
	}
	cands, err := candidates(arg, reading)
	if err != nil {
		return err
	}
	// A secret does not go into a file that is checked in.
	secrets := secretNames(kpath, cands[0])
	if len(secrets) > 0 && t.scope == settings.ScopeProject {
		return failf("%s looks like a secret, and %s is checked in: not written.\n%s\nFor a value of your own in this project, use --local (%s is not checked in).",
			strings.Join(secrets, ", "), r.show(t.path, t.workspace), secretAdvice, settings.ProjectDir+"/"+settings.LocalFileName)
	}
	res, value, err := r.update(t, addr, cands)
	if err != nil {
		if errors.Is(err, settings.ErrInvalid) {
			return failf("%s%s", r.errorText(err), typeHint(addr, err))
		}
		return err
	}
	r.created(t, res)
	if res.Changed {
		fmt.Fprintf(r.Stdout, "Set %s = %s in %s\n", addr, compactRaw(value), r.where(t))
	} else {
		fmt.Fprintf(r.Stdout, "%s is already %s in %s\n", addr, compactRaw(value), r.where(t))
	}
	if len(secrets) > 0 {
		fmt.Fprintf(r.Stderr, "Warning: %s looks like a secret. %s\n", strings.Join(secrets, ", "), secretAdvice)
	}
	return r.after(p, t, res, addr, kpath, true)
}

// compactRaw is raw JSON on one line.
func compactRaw(raw json.RawMessage) string {
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return string(raw)
	}
	return compact(v)
}

func (r *run) cmdUnset(p *cmdline.Parsed) error {
	addr := p.Args[0]
	t, err := r.target(p, settings.ScopeUser)
	if err != nil {
		return err
	}
	if err := r.writable(t); err != nil {
		return err
	}
	_, kpath, err := settings.KeyPath(addr)
	if err != nil {
		return err
	}
	res, err := r.store().Update(t.workspace, t.scope, addr, settings.OpUnset, nil)
	if err != nil {
		return err
	}
	if res.Changed {
		fmt.Fprintf(r.Stdout, "Unset %s in %s\n", addr, r.where(t))
	} else {
		fmt.Fprintf(r.Stdout, "%s is not set in %s\n", addr, r.where(t))
	}
	if err := r.after(p, t, res, addr, kpath, false); err != nil {
		return err
	}
	// What the key is now, when another file still sets it.
	if res.Changed {
		snap := r.snapshot(t.workspace)
		if v, ok := lookup(snap.Tree, kpath); ok {
			if from := r.origins(snap, t.workspace, kpath); len(from) > 0 {
				fmt.Fprintf(r.Stdout, "Note: %s is still %s, from the %s (%s).\n", addr, compact(v), scopeNoun(settings.Scope(from[0].Scope)), from[0].File)
			}
		}
	}
	return nil
}

func (r *run) cmdAdd(p *cmdline.Parsed) error    { return r.listOp(p, settings.OpAdd) }
func (r *run) cmdRemove(p *cmdline.Parsed) error { return r.listOp(p, settings.OpRemove) }

// listOp is add and remove: entries of a list of strings.
func (r *run) listOp(p *cmdline.Parsed, op settings.Op) error {
	addr, values := p.Args[0], p.Args[1:]
	t, err := r.target(p, settings.ScopeUser)
	if err != nil {
		return err
	}
	if err := r.writable(t); err != nil {
		return err
	}
	_, kpath, err := settings.KeyPath(addr)
	if err != nil {
		return err
	}
	before := r.entries(t, kpath)
	raw, _ := json.Marshal(values)
	res, err := r.store().Update(t.workspace, t.scope, addr, op, raw)
	if err != nil {
		if errors.Is(err, settings.ErrInvalid) && !strings.Contains(err.Error(), "not supported") {
			return failf("%s%s", r.errorText(err), typeHint(addr, err))
		}
		return err
	}
	r.created(t, res)
	quoted := func(list []string) string {
		q := make([]string, len(list))
		for i, s := range list {
			q[i] = compact(s)
		}
		return strings.Join(q, ", ")
	}
	var done, not []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if before[v] == (op == settings.OpRemove) {
			done = append(done, v)
		} else {
			not = append(not, v)
		}
	}
	switch {
	case op == settings.OpAdd && len(done) > 0:
		fmt.Fprintf(r.Stdout, "Added %s to %s in %s\n", quoted(done), addr, r.where(t))
	case op == settings.OpRemove && len(done) > 0:
		fmt.Fprintf(r.Stdout, "Removed %s from %s in %s\n", quoted(done), addr, r.where(t))
	}
	if len(not) > 0 {
		if op == settings.OpAdd {
			fmt.Fprintf(r.Stdout, "%s already has %s in %s\n", addr, quoted(not), r.where(t))
		} else {
			fmt.Fprintf(r.Stdout, "%s has no %s in %s\n", addr, quoted(not), r.where(t))
			// An entry of another file is not this file's to remove.
			snap := r.snapshot(t.workspace)
			for _, o := range r.origins(snap, t.workspace, kpath) {
				list, _ := o.Value.([]any)
				for _, it := range list {
					for _, v := range not {
						if s, _ := it.(string); s == v && o.Scope != string(t.scope) {
							fmt.Fprintf(r.Stdout, "Note: %s is in the %s (%s): remove it there with --scope %s.\n", compact(v), scopeNoun(settings.Scope(o.Scope)), o.File, o.Scope)
						}
					}
				}
			}
		}
	}
	return r.after(p, t, res, addr, kpath, false)
}

// entries are the strings of a list in one scope's file.
func (r *run) entries(t target, kpath []string) map[string]bool {
	out := map[string]bool{}
	tree, err := r.fileTree(t)
	if err != nil || tree == nil {
		return out
	}
	v, _ := lookup(tree, kpath)
	list, _ := v.([]any)
	for _, it := range list {
		if s, ok := it.(string); ok {
			out[s] = true
		}
	}
	return out
}
