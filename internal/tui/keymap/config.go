package keymap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// DiagKind classifies a keybindings.json problem.
type DiagKind string

// Diagnostic kinds (design §5.9 validation).
const (
	DiagFile           DiagKind = "file"           // unreadable file or invalid JSON; nothing applied
	DiagVersion        DiagKind = "version"        // unsupported "version"; the file is still read as version 1
	DiagUnknownContext DiagKind = "unknownContext" // a block names an unknown context
	DiagUnknownAction  DiagKind = "unknownAction"  // the value is not a known action or "command:<name>"
	DiagMalformed      DiagKind = "malformed"      // the key does not parse, or the value is not a string or null
	DiagReserved       DiagKind = "reserved"       // ctrl+c, ctrl+d, ctrl+m, ctrl+[, ctrl+i, ctrl+h
	DiagFixed          DiagKind = "fixed"          // the action is not remappable
	DiagConflict       DiagKind = "conflict"       // the same key twice in one context
	DiagChordPrefix    DiagKind = "chordPrefix"    // a chord whose prefix is also bound alone, or vice versa
	DiagChordPrinting  DiagKind = "chordPrinting"  // a chord starting with a printing key
	DiagNotBound       DiagKind = "notBound"       // null for a key the context does not bind
)

// Diagnostic is one problem found in keybindings.json. The entry it
// describes is skipped; everything else (and the defaults) stays in force.
type Diagnostic struct {
	Context string
	Key     string // the key as written in the file
	Action  string
	Message string
	Kind    DiagKind
}

// String renders `context "key": message`, e.g.
// `global "ctrl+c": ctrl+c is reserved and cannot be rebound`.
func (d Diagnostic) String() string {
	var b strings.Builder
	b.WriteString(d.Context)
	if d.Key != "" {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(strconv.Quote(d.Key))
	}
	if b.Len() > 0 {
		b.WriteString(": ")
	}
	b.WriteString(d.Message)
	return b.String()
}

// reservedKeys cannot be bound, unbound or used as a chord's first key in
// keybindings.json (§5.9): ctrl+c and ctrl+d are the fixed interrupt/exit
// keys; the others are the same bytes as enter, esc, tab and backspace on
// legacy terminals.
var reservedKeys = map[string]bool{
	"ctrl+c": true, "ctrl+d": true, "ctrl+m": true, "ctrl+[": true, "ctrl+i": true, "ctrl+h": true,
}

// contextAliases accepts Claude Code's context names (§5.9 table), matched
// case-insensitively.
var contextAliases = map[string]Context{
	"chat": Composer, "scroll": Transcript, "confirmation": Confirm,
	"modelpicker": Select, "effortslider": Select, "messageselector": Select,
	"settings": Tabs, "help": Tabs, "task": Tasks, "footer": Tasks, "pane": Agents,
	"diffdialog": Diff, "diffpanel": Diff, "abovepromptselect": Question,
}

// fileShape is keybindings.json.
type fileShape struct {
	Version  *int `json:"version"`
	Bindings []struct {
		Context  string          `json:"context"`
		Bindings json.RawMessage `json:"bindings"`
	} `json:"bindings"`
}

// entry is one "keys": value pair of a block, in file order.
type entry struct {
	ctx     Context
	ctxName string // as written
	rawKey  string // as written
	keys    string // canonical
	action  Action
	unbind  bool // the value was null
	noop    bool // binds exactly what the context already binds
}

func (e entry) diag(kind DiagKind, msg string) Diagnostic {
	return Diagnostic{Kind: kind, Context: e.ctxName, Key: e.rawKey, Action: string(e.action), Message: msg}
}

// ApplyJSON applies keybindings.json overrides on top of the current table:
//
//	{"version": 1, "bindings": [
//	  {"context": "global", "bindings": {
//	    "alt+h": "command:status",       // an action, or a slash command
//	    "ctrl+x ctrl+d": "command:diff", // a chord: non-printing key first
//	    "alt+p": null}}]}                // null unbinds the key in that context
//
// A user binding replaces the context's binding of the same key and comes
// before the action's other keys (so hints show it); the action's default
// keys stay unless unbound with null. Unbinds apply before binds, so a file
// may free a chord prefix and reuse it in any order. An entry that binds
// what the context already binds is accepted silently, so the output of
// JSON reloads without diagnostics. Invalid entries are skipped with a
// Diagnostic; a file that is not valid JSON changes nothing and yields one
// DiagFile diagnostic. Comments and trailing commas are allowed
// (StripComments). ApplyJSON never fails.
func (k *Keymap) ApplyJSON(data []byte) []Diagnostic {
	var f fileShape
	if err := json.Unmarshal(StripComments(data), &f); err != nil {
		return []Diagnostic{{Kind: DiagFile, Message: "invalid JSON: " + err.Error()}}
	}
	var diags []Diagnostic
	if f.Version != nil && *f.Version != 1 {
		diags = append(diags, Diagnostic{Kind: DiagVersion,
			Message: fmt.Sprintf("unsupported version %d; reading it as version 1", *f.Version)})
	}
	var entries []entry
	for _, block := range f.Bindings {
		ctx, ok := k.resolveContext(block.Context)
		if !ok {
			msg := fmt.Sprintf("unknown context %q", block.Context)
			if block.Context == "" {
				msg = "missing context"
			}
			diags = append(diags, Diagnostic{Kind: DiagUnknownContext, Context: block.Context, Message: msg})
			continue
		}
		es, ds := k.parseBlock(ctx, block.Context, block.Bindings)
		entries = append(entries, es...)
		diags = append(diags, ds...)
	}
	for _, e := range entries {
		if e.unbind {
			if d, ok := k.unbind(e); !ok {
				diags = append(diags, d)
			}
		}
	}
	seen := map[Context]map[string]bool{}
	for _, e := range entries {
		if e.unbind {
			continue
		}
		if seen[e.ctx][e.keys] {
			diags = append(diags, e.diag(DiagConflict, "bound more than once in this context; the first one wins"))
			continue
		}
		if !e.noop {
			if d, ok := k.bind(e); !ok {
				diags = append(diags, d)
				continue
			}
		}
		if seen[e.ctx] == nil {
			seen[e.ctx] = map[string]bool{}
		}
		seen[e.ctx][e.keys] = true
	}
	return diags
}

// resolveContext accepts sxh context names (case-insensitively) and Claude
// Code's.
func (k *Keymap) resolveContext(name string) (Context, bool) {
	if k.knownContext(Context(name)) {
		return Context(name), true
	}
	for _, c := range k.contexts {
		if strings.EqualFold(string(c), name) {
			return c, true
		}
	}
	if c, ok := contextAliases[strings.ToLower(name)]; ok && k.knownContext(c) {
		return c, true
	}
	return "", false
}

// parseBlock reads one block's "bindings" object in file order (so a key
// written twice is seen twice) and validates each entry on its own.
func (k *Keymap) parseBlock(ctx Context, ctxName string, raw json.RawMessage) ([]entry, []Diagnostic) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, []Diagnostic{{Kind: DiagMalformed, Context: ctxName, Message: `"bindings" must be an object`}}
	}
	var entries []entry
	var diags []Diagnostic
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			break // unreachable: the object already parsed as JSON
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			break
		}
		rawKey, _ := t.(string)
		e := entry{ctx: ctx, ctxName: ctxName, rawKey: rawKey}
		if d, ok := k.parseEntry(&e, val); !ok {
			diags = append(diags, d)
			continue
		}
		entries = append(entries, e)
	}
	return entries, diags
}

// parseEntry validates one entry's key and value against the table; it
// does not look at the file's other entries.
func (k *Keymap) parseEntry(e *entry, val json.RawMessage) (Diagnostic, bool) {
	if string(val) == "null" {
		e.unbind = true
	} else {
		var s string
		if err := json.Unmarshal(val, &s); err != nil {
			return e.diag(DiagMalformed, `value must be an action name, "command:<name>" or null`), false
		}
		e.action = Action(s)
	}
	keys, err := ParseKeys(e.rawKey)
	if err != nil {
		return e.diag(DiagMalformed, err.Error()), false
	}
	e.keys = keys
	cur, bound := k.lookup(e.ctx, keys)
	if bound && !e.unbind && cur.Action == e.action {
		e.noop = true // already so (e.g. reloading the output of JSON)
		return Diagnostic{}, true
	}
	// Reserved keys cannot be bound alone or start a chord; after a prefix
	// they are unambiguous ("ctrl+x ctrl+d" is fine, §5.9's own example).
	strokes := strings.Fields(keys)
	if reservedKeys[strokes[0]] {
		return e.diag(DiagReserved, strokes[0]+" is reserved and cannot be rebound"), false
	}
	if bound && k.actions[cur.Action].Fixed {
		return e.diag(DiagFixed, fmt.Sprintf("%s is bound to %s, which is not remappable", keys, cur.Action)), false
	}
	if len(strokes) > 1 && isPrinting(strokes[0]) {
		return e.diag(DiagChordPrinting, "a chord must start with a non-printing key such as ctrl+x"), false
	}
	switch {
	case e.unbind:
		return Diagnostic{}, true
	case e.action.IsCommand():
		if strings.TrimSpace(e.action.Command()) == "" {
			return e.diag(DiagUnknownAction, `"command:" needs a command name`), false
		}
		return Diagnostic{}, true
	}
	info, ok := k.actions[e.action]
	if !ok {
		return e.diag(DiagUnknownAction, fmt.Sprintf("unknown action %q", e.action)), false
	}
	if info.Fixed {
		return e.diag(DiagFixed, fmt.Sprintf("%s is not remappable", e.action)), false
	}
	return Diagnostic{}, true
}

// unbind removes e.keys from its context.
func (k *Keymap) unbind(e entry) (Diagnostic, bool) {
	if i := k.index(e.ctx, e.keys); i >= 0 {
		k.remove(e.ctx, i)
		return Diagnostic{}, true
	}
	var where []string
	for _, c := range k.chain([]Context{e.ctx})[1:] {
		if _, ok := k.lookup(c, e.keys); ok {
			where = append(where, string(c))
		}
	}
	msg := "not bound in this context; nothing to unbind"
	if len(where) > 0 {
		msg = fmt.Sprintf("not bound in this context but in %s; unbind it there", strings.Join(where, ", "))
	}
	return e.diag(DiagNotBound, msg), false
}

// bind adds e after the context's earlier user bindings and ahead of its
// defaults, replacing the context's binding of the same keys. A chord
// whose prefix is bound alone in the context (or the reverse) would be
// unreachable, so it is refused.
func (k *Keymap) bind(e entry) (Diagnostic, bool) {
	for _, b := range k.bindings[e.ctx] {
		switch {
		case strings.HasPrefix(b.Keys, e.keys+" "):
			return e.diag(DiagChordPrefix, fmt.Sprintf("%s starts the chord %q (%s) in this context", e.keys, b.Keys, b.Action)), false
		case strings.HasPrefix(e.keys, b.Keys+" "):
			return e.diag(DiagChordPrefix, fmt.Sprintf("the chord prefix %s is bound alone to %s in this context", b.Keys, b.Action)), false
		}
	}
	if i := k.index(e.ctx, e.keys); i >= 0 {
		k.remove(e.ctx, i)
	}
	list, n := k.bindings[e.ctx], k.userN[e.ctx]
	out := make([]Binding, 0, len(list)+1)
	out = append(out, list[:n]...)
	out = append(out, Binding{Context: e.ctx, Keys: e.keys, Action: e.action})
	out = append(out, list[n:]...)
	k.bindings[e.ctx], k.userN[e.ctx] = out, n+1
	return Diagnostic{}, true
}

func (k *Keymap) index(ctx Context, keys string) int {
	for i, b := range k.bindings[ctx] {
		if b.Keys == keys {
			return i
		}
	}
	return -1
}

func (k *Keymap) remove(ctx Context, i int) {
	list := k.bindings[ctx]
	k.bindings[ctx] = append(list[:i:i], list[i+1:]...)
	if i < k.userN[ctx] {
		k.userN[ctx]--
	}
}

// LoadFile builds Default() and applies keybindings.json at path. A missing
// file is not a problem (no diagnostics); an unreadable file or invalid
// JSON leaves the defaults and returns one DiagFile diagnostic.
func LoadFile(path string) (*Keymap, []Diagnostic) {
	k := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return k, []Diagnostic{{Kind: DiagFile, Message: "cannot read " + path + ": " + err.Error()}}
	}
	if len(bytes.TrimSpace(StripComments(data))) == 0 {
		return k, nil // an empty (or all-comment) file means "no overrides"
	}
	return k, k.ApplyJSON(data)
}

// JSON returns the effective table in the keybindings.json shape (for
// `sxh-tui --print-keybindings`): every context with bindings, Global
// first, user bindings before defaults. Unbound defaults are simply absent.
// Applying the default table's JSON to Default() is a silent no-op.
func (k *Keymap) JSON() []byte {
	var b bytes.Buffer
	b.WriteString("{\n  \"version\": 1,\n  \"bindings\": [")
	first := true
	for _, c := range k.contexts {
		list := k.bindings[c]
		if len(list) == 0 {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString("\n    {\n      \"context\": ")
		b.WriteString(jsonString(string(c)))
		b.WriteString(",\n      \"bindings\": {")
		for i, bd := range list {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString("\n        ")
			b.WriteString(jsonString(bd.Keys))
			b.WriteString(": ")
			b.WriteString(jsonString(string(bd.Action)))
		}
		b.WriteString("\n      }\n    }")
	}
	b.WriteString("\n  ]\n}\n")
	return b.Bytes()
}

// jsonString quotes s as a JSON string without HTML escaping.
func jsonString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}
