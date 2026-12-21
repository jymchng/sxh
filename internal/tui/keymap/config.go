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
// case-insensitively. Claude Code's contexts that sxh registers under the
// same name (Footer, ModelPicker, EffortSlider, ThemePicker, Help,
// MessageSelector, DiffPanel, Attachments, Tabs, Select, …) need no row.
var contextAliases = map[string]Context{
	"chat": Composer, "scroll": Global, "confirmation": Confirm,
	"config": Settings, "task": Global, "pane": Agents,
	"diffdialog": Diff, "abovepromptselect": Question,
	// sxh's name, before Claude Code 2.1.353's keybindings-help named
	// the context PermissionPrompt.
	"aftercard": AfterCard,
}

// inertContexts are Claude Code's contexts of surfaces sxh does not have
// (the held-message bar, the feedback survey, plugin panes, the session
// tab strip, the proactivity menu, the plugin browser's own keys): a
// block for one is read and dropped, so Claude Code's keybindings.json
// loads without a diagnostic.
var inertContexts = map[string]bool{
	"heldmessage": true, "feedbacksurvey": true, "aboveprompt": true,
	"abovepromptinput": true, "panefield": true, "sessiontabs": true,
	"proactivitymenu": true, "plugin": true,
}

// actionAliases maps Claude Code's action names to sxh's (the names of
// Claude Code 2.1.337's keybinding table). A name sxh uses unchanged
// (app:interrupt, history:search, select:accept, footer:up, …) has no
// row.
var actionAliases = map[Action]Action{
	"chat:cancel": AppEscape, "chat:killAgents": AgentsStopAll,
	"chat:cycleMode": AppCycleMode, "chat:modelPicker": AppModelPicker,
	"chat:increaseEffort": ComposerIncreaseEffort, "chat:decreaseEffort": ComposerDecreaseEffort,
	"chat:thinkingToggle": AppToggleThinking, "chat:fastMode": AppFastMode, "chat:workflowKeywordToggle": ComposerWorkflowKeyword,
	"chat:submit": ComposerSubmit, "chat:queueSubmit": ComposerQueueSubmit,
	"chat:sendNow": ComposerSendNow, "chat:newline": ComposerNewline,
	"chat:undo": ComposerUndo, "chat:externalEditor": ComposerExternalEditor,
	"chat:stash": ComposerStash, "chat:imagePaste": ComposerPasteImage,
	"chat:clearInput": AppRedraw, "chat:clearScreen": AppRedraw,
	"history:previous":      HistoryPrev,
	"autocomplete:previous": AutocompletePrev,
	"confirm:yes":           SelectAccept, "confirm:no": SelectCancel,
	"confirm:previous": SelectPrev, "confirm:next": SelectNext,
	"confirm:nextField":        ConfirmAmend,
	"tabs:previous":            TabsPrev,
	"select:previous":          SelectPrev,
	"historySearch:cycleScope": HistorySearchScope, "historySearch:execute": HistorySearchAccept,
	"help:dismiss": SelectCancel,
	"diff:dismiss": SelectCancel, "diff:previousFile": SelectPrev, "diff:nextFile": SelectNext,
	"diff:previousSource": TabsPrev, "diff:nextSource": TabsNext,
	"scroll:pageUp": ScrollHalfPageUp, "scroll:pageDown": ScrollHalfPageDown,
	// sxh's names before Claude Code's were known (2.1.352, 2.1.353).
	"afterCard:allowOnce": AfterCardAllowOnce, "afterCard:allowAlways": AfterCardAllowAlways,
}

// contextActionAliases are the aliases that hold in one context only:
// Claude Code's scroll:* actions name the transcript's own in Transcript
// (and in the /diff dialog), while scroll:top, scroll:bottom and the
// half pages are sxh's names for the conversation's scroll elsewhere.
var contextActionAliases = map[Context]map[Action]Action{
	Transcript: {
		"scroll:lineUp": TranscriptScrollUp, "scroll:lineDown": TranscriptScrollDown,
		"scroll:halfPageUp": TranscriptHalfPageUp, "scroll:halfPageDown": TranscriptHalfPageDown,
		"scroll:fullPageUp": TranscriptPageUp, "scroll:fullPageDown": TranscriptPageDown,
		"scroll:pageUp": TranscriptPageUp, "scroll:pageDown": TranscriptPageDown,
		"scroll:top": TranscriptTop, "scroll:bottom": TranscriptBottom,
	},
}

// inertActions are Claude Code's actions of things sxh does not have
// (voice, the session strip, plugin panes, the feedback survey, fast
// model fallback, the brief toggle, the proactivity menu, …).
// An entry that names one is read and dropped: binding
// it would only take the key away from what it does in sxh.
var inertActions = map[Action]bool{}

func init() {
	for _, a := range strings.Fields(`app:toggleBrief app:toggleReplTab app:toggleDiffNoiseFilter
		app:toggleDiffPreSession app:closeSession app:toggleTerminal
		strip:jump1 strip:jump2 strip:jump3 strip:jump4 strip:jump5 strip:jump6 strip:jump7
		strip:jump8 strip:jump9 strip:next strip:previous strip:tabNext strip:tabPrevious
		strip:viewAll strip:toggle strip:new chat:cycleProactivity chat:attentionUp
		chat:attentionDown chat:defaultToNewerModel confirm:previousField
		confirm:cycleMode confirm:toggle heldMessage:alwaysDeliver
		permissionPrompt:reportUnwanted permission:toggleDebug task:background
		proactivityMenu:previousMode proactivityMenu:nextMode footer:dismiss
		abovePrompt:toggle abovePrompt:focus abovePrompt:next abovePrompt:previous
		abovePrompt:press abovePrompt:leave abovePrompt:highlightNext
		abovePrompt:highlightPrevious pane:scrollUp pane:scrollDown pane:pageUp
		pane:pageDown pane:top pane:bottom pane:grow pane:shrink pane:close pane:next
		pane:previous diff:back feedbackSurvey:bad feedbackSurvey:fine feedbackSurvey:good
		effortSlider:adaptive plugin:toggle plugin:install plugin:favorite
		plugin:cycleMarketplace settings:search settings:retry settings:periodDay
		settings:periodWeek settings:fixUsage settings:sortByTokens voice:pushToTalk
		scroll:lineUp scroll:lineDown scroll:fullPageUp scroll:fullPageDown
		agents:switchView agents:togglePin agents:find agents:nextGroup
		agents:previousGroup agents:rename agents:setGroup`) {
		inertActions[Action(a)] = true
	}
}

// canonicalAction returns sxh's name of an action written in
// keybindings.json for context ctx, and whether the entry is one of
// Claude Code's that sxh reads and drops.
func canonicalAction(ctx Context, a Action) (Action, bool) {
	if to, ok := contextActionAliases[ctx][a]; ok {
		return to, false
	}
	if to, ok := actionAliases[a]; ok {
		return to, false
	}
	// An action a feature registered (the mods panels) is live.
	reg.mu.Lock()
	_, live := reg.actions[a]
	reg.mu.Unlock()
	return a, inertActions[a] && !live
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
	// inert: one of Claude Code's actions sxh has no surface for; the
	// entry is valid and binds nothing.
	inert bool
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
		if inertContexts[strings.ToLower(block.Context)] {
			continue
		}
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
	seen := map[Context]map[string]Action{}
	for _, e := range entries {
		if e.unbind {
			continue
		}
		if first, dup := seen[e.ctx][e.keys]; dup {
			// Two spellings of one key with one action (Claude Code's
			// table has ctrl+shift+- and ctrl+shift+_) are no conflict.
			if first != e.action {
				diags = append(diags, e.diag(DiagConflict, "bound more than once in this context; the first one wins"))
			}
			continue
		}
		if !e.noop {
			if d, ok := k.bind(e); !ok {
				diags = append(diags, d)
				continue
			}
		}
		if seen[e.ctx] == nil {
			seen[e.ctx] = map[string]Action{}
		}
		seen[e.ctx][e.keys] = e.action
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
		e.action, e.inert = canonicalAction(e.ctx, Action(s))
	}
	if _, known := k.actions[e.action]; e.inert && !known {
		// One of Claude Code's actions without a surface here: valid,
		// and it binds nothing (its key may be one sxh cannot name,
		// such as wheelup).
		e.noop, e.keys = true, "\x00"+e.rawKey
		return Diagnostic{}, true
	}
	keys, err := ParseKeys(e.rawKey)
	if err != nil {
		return e.diag(DiagMalformed, err.Error()), false
	}
	e.keys = keys
	if (keys == "ctrl+c" && (e.action == TranscriptExit || e.action == HistorySearchCancel)) ||
		(keys == "ctrl+d" && e.action == ScrollHalfPageDown) {
		// Claude Code's own table has these rows on reserved keys
		// (Ctrl+C in Transcript and HistorySearch, Ctrl+D in Settings).
		// In sxh the fixed Ctrl+C already leaves transcript mode and
		// the history search, and Ctrl+D stays the exit key.
		e.noop = true
		return Diagnostic{}, true
	}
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
// `sxh --print-keybindings`): every context with bindings, Global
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
