package configcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/settings"
)

// ---- values ----

// lookup returns the value at a path of object members.
func lookup(tree map[string]any, path []string) (any, bool) {
	var cur any = tree
	for _, seg := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[seg]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// compact is a value as one line of JSON (HTML characters as typed).
func compact(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimRight(b.String(), "\n")
}

// indented is a value as indented JSON.
func indented(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimRight(b.String(), "\n")
}

// plain is a value as `get` prints it: a string as it is, a list of
// strings one entry per line, anything else as JSON.
func plain(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		lines := make([]string, 0, len(t))
		for _, it := range t {
			s, ok := it.(string)
			if !ok {
				return compact(v)
			}
			lines = append(lines, s)
		}
		return strings.Join(lines, "\n")
	case map[string]any:
		return indented(v)
	}
	return compact(v)
}

// scalar reports a value that is neither a list nor an object: the
// highest file that sets it wins, where lists add up and objects merge.
func scalar(v any) bool {
	switch v.(type) {
	case []any, map[string]any:
		return false
	}
	return true
}

// origin is one file that sets a key.
type origin struct {
	Scope string `json:"scope"`
	File  string `json:"file"`
	Value any    `json:"value"`
}

// loaded lists the files of a snapshot that take part in the merge,
// highest precedence first.
func loaded(snap *settings.Snapshot) []settings.FileInfo {
	var out []settings.FileInfo
	for _, f := range snap.Files {
		if f.File != nil && f.Loaded && f.Tree != nil {
			out = append(out, f)
		}
	}
	return out
}

// origins lists the files that set the value at a path, highest
// precedence first.
func (r *run) origins(snap *settings.Snapshot, ws string, path []string) []origin {
	var out []origin
	for _, f := range loaded(snap) {
		if v, ok := lookup(f.Tree, path); ok {
			out = append(out, origin{Scope: string(f.Scope), File: r.show(f.Path, ws), Value: v})
		}
	}
	return out
}

// fileTree is the content of one scope's file: nil when the file does
// not exist, an error when it has errors (its content is then skipped
// whole, so there is no value to show).
func (r *run) fileTree(t target) (map[string]any, error) {
	for _, f := range r.snapshot(t.workspace).Files {
		if f.File == nil || f.Scope != t.scope || f.Path != t.path {
			continue
		}
		if !f.Exists {
			return nil, nil
		}
		if f.Rejected || f.Tree == nil {
			return nil, failf("%s has errors, so sxh skips it whole: run `sxh config validate`", r.show(t.path, t.workspace))
		}
		return f.Tree, nil
	}
	return nil, nil
}

// ---- path ----

func (r *run) cmdPath(p *cmdline.Parsed) error {
	if !p.Has("all") {
		t, err := r.target(p, settings.ScopeUser)
		if err != nil {
			return err
		}
		fmt.Fprintln(r.Stdout, t.path)
		return nil
	}
	ws, err := r.workspace(p)
	if err != nil {
		return err
	}
	rep := r.snapshot(ws).Report()
	r.fileTable(rep.Files, ws)
	return nil
}

// fileState words the state of a settings file.
func fileState(f settings.FileStatus) string {
	switch {
	case !f.Exists:
		return "not found"
	case f.Fatal > 0:
		return fmt.Sprintf("invalid: skipped whole (%s)", count(f.Fatal, "error"))
	case !f.Loaded && f.Skipped != "":
		return "skipped (" + f.Skipped + ")"
	case f.Warnings > 0:
		return fmt.Sprintf("valid (%s dropped)", count(f.Warnings, "rule"))
	}
	return "valid"
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// fileTable prints the settings files, highest precedence first, with
// their scope and state.
func (r *run) fileTable(files []settings.FileStatus, ws string) {
	rows := make([][3]string, 0, len(files))
	w0, w1 := 0, 0
	for _, f := range files {
		row := [3]string{string(f.Scope), r.show(f.Path, ws), fileState(f)}
		w0, w1 = max(w0, len(row[0])), max(w1, len(row[1]))
		rows = append(rows, row)
	}
	for _, row := range rows {
		fmt.Fprintf(r.Stdout, "%-*s  %-*s  %s\n", w0, row[0], w1, row[1], row[2])
	}
}

// ---- get ----

func (r *run) cmdGet(p *cmdline.Parsed) error {
	addr := p.Args[0]
	_, kpath, err := settings.KeyPath(addr)
	if err != nil {
		return err
	}
	t, err := r.target(p, "")
	if err != nil {
		return err
	}
	var (
		value any
		set   bool
		from  []origin
	)
	if t.given {
		tree, err := r.fileTree(t)
		if err != nil {
			return err
		}
		if value, set = lookup(tree, kpath); set {
			from = []origin{{Scope: string(t.scope), File: r.show(t.path, t.workspace), Value: value}}
		}
	} else {
		snap := r.snapshot(t.workspace)
		value, set = lookup(snap.Tree, kpath)
		from = r.origins(snap, t.workspace, kpath)
	}
	if !set {
		where := ""
		if t.given {
			where = " in " + r.where(t)
		}
		fmt.Fprintf(r.Stderr, "%s is not set%s\n", addr, where)
		return errSilent
	}
	switch {
	case p.Has("json") && p.Has("show-origin"):
		if from == nil {
			from = []origin{}
		}
		fmt.Fprintln(r.Stdout, indented(map[string]any{"key": addr, "value": value, "origin": from}))
	case p.Has("json"):
		fmt.Fprintln(r.Stdout, indented(value))
	case p.Has("show-origin"):
		for _, o := range from {
			fmt.Fprintf(r.Stdout, "%s\t%s\t%s\n", o.Scope, o.File, originValue(o.Value))
		}
	default:
		fmt.Fprintln(r.Stdout, plain(value))
	}
	return nil
}

// originValue is a value on one line: a string as it is, the rest as
// JSON.
func originValue(v any) string {
	if s, ok := v.(string); ok && !strings.ContainsAny(s, "\n\t") {
		return s
	}
	return compact(v)
}

// ---- list ----

// leaf is one `key = value` line of list.
type leaf struct {
	key   string
	path  []string
	value any
}

// flatten lists the leaves of a settings object: every value that is
// not an object, and empty objects.
func flatten(tree map[string]any) []leaf {
	var out []leaf
	var walk func(path []string, v any)
	walk = func(path []string, v any) {
		if m, ok := v.(map[string]any); ok && len(m) > 0 {
			for name, sub := range m {
				walk(append(append([]string(nil), path...), name), sub)
			}
			return
		}
		out = append(out, leaf{key: strings.Join(path, "."), path: path, value: v})
	}
	for name, v := range tree {
		walk([]string{name}, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

func (r *run) cmdList(p *cmdline.Parsed) error {
	t, err := r.target(p, "")
	if err != nil {
		return err
	}
	var tree map[string]any
	var snap *settings.Snapshot
	if t.given {
		if tree, err = r.fileTree(t); err != nil {
			return err
		}
	} else {
		snap = r.snapshot(t.workspace)
		tree = snap.Tree
	}
	if tree == nil {
		tree = map[string]any{}
	}
	if p.Has("json") {
		fmt.Fprintln(r.Stdout, indented(tree))
		return nil
	}
	for _, l := range flatten(tree) {
		line := l.key + " = " + compact(l.value)
		if p.Has("show-origin") {
			var names []string
			if t.given {
				names = []string{string(t.scope) + ": " + r.show(t.path, t.workspace)}
			} else {
				for _, o := range r.origins(snap, t.workspace, l.path) {
					names = append(names, o.Scope+": "+o.File)
					if scalar(l.value) {
						break // the highest file wins
					}
				}
			}
			if len(names) > 0 {
				line += "\t(" + strings.Join(names, ", ") + ")"
			}
		}
		fmt.Fprintln(r.Stdout, line)
	}
	if snap != nil && snap.HasErrors() {
		fmt.Fprintln(r.Stderr, "sxh config: a settings file has errors and is skipped whole: run `sxh config validate`")
	}
	return nil
}

// ---- keys, describe ----

// keyView is one key as `keys --json` prints it.
type keyView struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	TypeText    string   `json:"type_text"`
	Choices     []string `json:"choices,omitempty"`
	Status      string   `json:"status"`
	Note        string   `json:"note,omitempty"`
	Sources     []string `json:"sources"`
	SourceNote  string   `json:"source_note,omitempty"`
	Merge       string   `json:"merge,omitempty"`
	Origin      string   `json:"origin"`
	DaemonStart bool     `json:"read_at_daemon_start,omitempty"`
	Description string   `json:"description,omitempty"`
}

func viewOf(k *settings.Key) keyView {
	src := k.Sources
	if src == 0 {
		src = settings.SourceAll
	}
	return keyView{
		Name: k.Name, Type: string(k.Type), TypeText: k.TypeText(), Choices: k.Enum, Status: k.Status, Note: k.Note,
		Sources: src.Names(), SourceNote: k.SourceNote, Merge: k.Merge, Origin: k.Origin,
		DaemonStart: settings.ReadAtDaemonStart(k.Name), Description: k.Description,
	}
}

// sourcesText words the files that may set a key.
func sourcesText(k *settings.Key) string {
	if k.Sources == 0 || k.Sources == settings.SourceAll {
		return "any file"
	}
	return strings.Join(k.Sources.Names(), ", ") + " only"
}

// firstSentence is the first sentence of a description.
func firstSentence(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '.' && s[i+1] == ' ' {
			return s[:i+1]
		}
	}
	return s
}

// matchKey reports whether a key name matches a pattern of `keys`: a
// glob when it has one of *?[, else a prefix or any part of the name,
// without regard to case.
func matchKey(name, pattern string) bool {
	n, pat := strings.ToLower(name), strings.ToLower(pattern)
	if strings.ContainsAny(pat, "*?[") {
		ok, _ := path.Match(pat, n)
		return ok
	}
	return strings.Contains(n, pat)
}

func (r *run) cmdKeys(p *cmdline.Parsed) error {
	pattern := ""
	if len(p.Args) > 0 {
		pattern = p.Args[0]
	}
	var found []*settings.Key
	for _, k := range settings.Keys() {
		if pattern == "" || matchKey(k.Name, pattern) {
			found = append(found, k)
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		// Keys that start with the pattern first, then by name.
		pi := strings.HasPrefix(strings.ToLower(found[i].Name), strings.ToLower(pattern))
		pj := strings.HasPrefix(strings.ToLower(found[j].Name), strings.ToLower(pattern))
		if pi != pj {
			return pi
		}
		return found[i].Name < found[j].Name
	})
	if p.Has("json") {
		views := make([]keyView, 0, len(found))
		for _, k := range found {
			views = append(views, viewOf(k))
		}
		fmt.Fprintln(r.Stdout, indented(views))
		return nil
	}
	if len(found) == 0 {
		return failf("no settings key matches %q (sxh config keys lists them all)", pattern)
	}
	for _, k := range found {
		fmt.Fprintf(r.Stdout, "%s  %s\n", k.Name, k.TypeText())
		line := "    " + k.Status + " · " + sourcesText(k)
		if settings.ReadAtDaemonStart(k.Name) {
			line += " · read when sxh-daemon starts"
		}
		if d := firstSentence(k.Description); d != "" {
			line += " · " + d
		}
		fmt.Fprintln(r.Stdout, line)
	}
	fmt.Fprintf(r.Stderr, "%s. `sxh config describe <key>` says more about one.\n", count(len(found), "key"))
	return nil
}

// docPage is the reference page that covers a key.
func docPage(k *settings.Key) string {
	head, _, _ := strings.Cut(k.Name, ".")
	switch {
	case settings.DaemonLevel(head) && (head == settings.KeyProviders || head == settings.KeyDaemon), head == settings.KeySandbox:
		return "docs/daemon-settings.md"
	}
	return "docs/config.md"
}

func (r *run) cmdDescribe(p *cmdline.Parsed) error {
	addr := p.Args[0]
	k, ok := settings.LookupKey(addr)
	if !ok {
		return fmt.Errorf("%w %q", settings.ErrUnknownKey, addr)
	}
	w := r.Stdout
	fmt.Fprintln(w, k.Name)
	if addr != k.Name {
		fmt.Fprintf(w, "  (%s is a place in it)\n", addr)
	}
	field := func(name, text string) {
		if text != "" {
			fmt.Fprintf(w, "  %-10s %s\n", name+":", text)
		}
	}
	field("Type", k.TypeText())
	switch k.Status {
	case settings.StatusApplied:
		field("Status", strings.TrimSpace("applied: sxh acts on it. "+k.Note))
	case settings.StatusStored:
		field("Status", strings.TrimSpace("stored: sxh checks and keeps the value, and nothing acts on it. "+k.Note))
	}
	field("Set in", strings.TrimSpace(sourcesText(k)+". "+k.SourceNote))
	switch k.Merge {
	case settings.MergeDefault:
		field("Merging", "a single value comes from the highest file; lists add up; objects merge key by key")
	case settings.MergeReplace:
		field("Merging", "the highest file that sets it replaces the whole value")
	case settings.MergeShallow:
		field("Merging", "merged one level deep: an entry of a higher file replaces the same entry of a lower one")
	case settings.MergePolicy:
		field("Merging", "merged as usual, then the managed value replaces the result")
	case settings.MergeLowest:
		field("Merging", "the lowest value of any file wins")
	case settings.MergeAnyTrue:
		field("Merging", "true in any file wins")
	case settings.MergeAnyFalse:
		field("Merging", "false in any file wins")
	}
	if settings.ReadAtDaemonStart(k.Name) {
		field("Applies", "when sxh-daemon starts: run `sxh daemon restart` after changing it")
	} else {
		field("Applies", "while sxh runs: the daemon watches the settings files")
	}
	if k.Origin == "sxh" {
		field("Origin", "sxh (Claude Code has no such key)")
	} else {
		field("Origin", "Claude Code's settings")
	}
	field("Reference", docPage(k))
	if k.Description != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, indentText(wrapText(k.Description, 76), "  "))
	}
	// The value now, when the address names one place.
	if _, kpath, err := settings.KeyPath(addr); err == nil {
		ws, err := r.workspace(p)
		if err != nil {
			return err
		}
		snap := r.snapshot(ws)
		fmt.Fprintln(w)
		if v, set := lookup(snap.Tree, kpath); set {
			fmt.Fprintf(w, "  Value now: %s\n", compact(v))
			for _, o := range r.origins(snap, ws, kpath) {
				fmt.Fprintf(w, "    %s: %s\n", o.Scope, o.File)
			}
		} else {
			fmt.Fprintln(w, "  Value now: not set")
		}
		fmt.Fprintf(w, "  Change it: sxh config set %s <value>\n", addr)
	} else {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  Change one: sxh config set %s <value>   (a name in place of each <…>)\n", k.Name)
	}
	return nil
}

func indentText(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}

// wrapText breaks a paragraph at spaces.
func wrapText(s string, width int) string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && len(line)+1+len(word) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// ---- validate ----

// guessScope is the scope whose rules a named file is checked with.
func (r *run) guessScope(file string) settings.Scope {
	base := filepath.Base(file)
	dir := filepath.Dir(file)
	switch {
	case base == settings.LocalFileName:
		return settings.ScopeLocal
	case strings.HasPrefix(base, "managed-settings") || filepath.Base(dir) == "managed-settings.d":
		return settings.ScopeManaged
	case filepath.Base(dir) == settings.ProjectDir && filepath.Dir(dir) != r.Home && file != r.Paths.User:
		return settings.ScopeProject
	}
	return settings.ScopeUser
}

func (r *run) cmdValidate(p *cmdline.Parsed) error {
	t, err := r.target(p, "")
	if err != nil {
		return err
	}
	var (
		files []settings.FileStatus
		errs  []settings.ValidationError
		notes []settings.Diagnostic
	)
	collect := func(f *settings.File) {
		fs := settings.FileStatus{Scope: f.Scope, Path: f.Path, Exists: f.Exists, Loaded: !f.Rejected}
		for _, d := range f.Diagnostics {
			if d.Kind != settings.KindValidation {
				notes = append(notes, d)
				continue
			}
			sev := "fatal"
			if d.Severity == settings.SeverityWarning {
				sev = "warning"
				fs.Warnings++
			} else {
				fs.Fatal++
			}
			errs = append(errs, settings.ValidationError{File: d.File, Path: d.Key, Message: d.Message, Severity: sev,
				Suggestion: d.Suggestion, DocLink: d.DocLink, Line: d.Line, Column: d.Column, Scope: d.Scope})
		}
		files = append(files, fs)
	}
	switch {
	case len(p.Args) > 0:
		for _, name := range p.Args {
			file := name
			if !filepath.IsAbs(file) {
				file = filepath.Join(r.Cwd, file)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				return failf("%s: %v", name, errText(err))
			}
			scope := r.guessScope(file)
			if t.given {
				scope = t.scope
			}
			collect(settings.Parse(scope, file, data))
		}
	default:
		rep := r.snapshot(t.workspace).Report()
		for _, f := range rep.Files {
			if !t.given || (f.Scope == t.scope && (f.Path == t.path || t.scope == settings.ScopeManaged)) {
				files = append(files, f)
			}
		}
		keep := map[string]bool{}
		for _, f := range files {
			keep[f.Path] = true
		}
		for _, e := range rep.Errors {
			if keep[e.File] {
				errs = append(errs, e)
			}
		}
		for _, n := range rep.Notes {
			if keep[n.File] || !t.given {
				notes = append(notes, n)
			}
		}
	}
	r.fileTable(files, t.workspace)
	if len(errs) > 0 {
		for i := range errs {
			errs[i].File = r.show(errs[i].File, t.workspace)
		}
		fmt.Fprintln(r.Stdout)
		fmt.Fprintln(r.Stdout, "Invalid settings")
		for _, line := range settings.DoctorLines(errs) {
			fmt.Fprintln(r.Stdout, line)
		}
	}
	if len(notes) > 0 {
		fmt.Fprintln(r.Stdout)
		fmt.Fprintln(r.Stdout, "Notes")
		for _, n := range notes {
			line := "- " + r.show(n.File, t.workspace)
			if n.Key != "" {
				line += " › " + n.Key
			}
			fmt.Fprintln(r.Stdout, line+": "+n.Message)
		}
	}
	if len(errs) > 0 {
		fatal := false
		for _, e := range errs {
			fatal = fatal || e.Severity == "fatal"
		}
		fmt.Fprintln(r.Stdout)
		if fatal {
			fmt.Fprintln(r.Stdout, settings.DialogFooter+" Fix them with `sxh config edit`.")
		} else {
			fmt.Fprintln(r.Stdout, "The rules above were dropped; the rest of their files applies.")
		}
		return errSilent
	}
	return nil
}

// errText is an OS error without the repeated path.
func errText(err error) string {
	if pe, ok := err.(*os.PathError); ok {
		return pe.Err.Error()
	}
	return err.Error()
}
