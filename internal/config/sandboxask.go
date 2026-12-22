package config

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// SandboxAsk is one path of sandbox.filesystem.ask (Claude Code 2.1.354):
// closed to sandboxed commands until the user allows it on a prompt. An
// entry is a path, or an object {path, access, reason, yesLasts} whose
// path may be a list.
type SandboxAsk struct {
	// Path is as written: absolute, from ~, or relative to the folder of
	// its settings file. A glob names every match.
	Path string `json:"path"`
	// WriteOnly: only writing is closed (access: "write").
	WriteOnly bool `json:"write_only,omitempty"`
	// Reason is shown in the prompt and told to the model.
	Reason string `json:"reason,omitempty"`
	// SessionOnly: a yes is never saved (yesLasts: "session").
	SessionOnly bool `json:"session_only,omitempty"`
	// Never: the entry could not be read, so its path stays closed and
	// nobody is asked.
	Never bool `json:"never,omitempty"`
	// Project: a project's file set it. A yes then lasts for the session
	// and opens no more than would be open without the entry.
	Project bool `json:"project,omitempty"`
}

// SandboxAskList is the value of sandbox.filesystem.ask.
type SandboxAskList []SandboxAsk

// UnmarshalJSON reads a settings value. An entry that cannot be read
// closes the path it names.
func (l *SandboxAskList) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	list, _ := ParseSandboxAsk(v)
	*l = list
	return nil
}

// SandboxDeny is one path of sandbox.filesystem.deny (Claude Code
// 2.1.354): sandboxed commands can neither read nor write it.
type SandboxDeny struct {
	// Path is as written, as SandboxAsk.Path.
	Path string `json:"path"`
	// WriteOnly: reading is open (access: "write").
	WriteOnly bool `json:"write_only,omitempty"`
}

// SandboxDenyList is the value of sandbox.filesystem.deny.
type SandboxDenyList []SandboxDeny

// UnmarshalJSON reads a settings value. An entry that cannot be read
// closes the path it names.
func (l *SandboxDenyList) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*l, _ = ParseSandboxDeny(v)
	return nil
}

// SandboxAllowList is the value of sandbox.filesystem.allow (Claude Code
// 2.1.354): the paths sandboxed commands may write, as allowWrite names
// them.
type SandboxAllowList []string

// UnmarshalJSON reads a settings value. An entry that cannot be read
// opens nothing.
func (l *SandboxAllowList) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*l, _ = ParseSandboxAllow(v)
	return nil
}

// AskProblem is an entry of sandbox.filesystem.ask, deny or allow that
// cannot be read: its place in the list (-1 for the value itself), and
// whether it names no path, so that what it was to close is not known.
type AskProblem struct {
	Index    int
	Pathless bool
}

// ParseSandboxAsk reads the value of sandbox.filesystem.ask.
func ParseSandboxAsk(v any) (list SandboxAskList, problems []AskProblem) {
	problems = eachEntry(v, "access yesLasts reason", func(e SandboxAsk, ok bool) {
		if !ok {
			e = SandboxAsk{Path: e.Path, Never: true}
		}
		list = append(list, e)
	})
	return list, problems
}

// ParseSandboxDeny reads the value of sandbox.filesystem.deny.
func ParseSandboxDeny(v any) (list SandboxDenyList, problems []AskProblem) {
	problems = eachEntry(v, "access", func(e SandboxAsk, ok bool) {
		list = append(list, SandboxDeny{Path: e.Path, WriteOnly: ok && e.WriteOnly})
	})
	return list, problems
}

// ParseSandboxAllow reads the value of sandbox.filesystem.allow.
func ParseSandboxAllow(v any) (list SandboxAllowList, problems []AskProblem) {
	problems = eachEntry(v, "", func(e SandboxAsk, ok bool) {
		if ok {
			list = append(list, e.Path)
		}
	})
	if len(problems) > 0 && problems[0].Index < 0 {
		list = nil
	}
	return list, problems
}

// eachEntry calls f with every path the entries of the list v name, with
// what its entry says of it; ok is false when the entry as a whole is not
// valid. keys are the keys an entry may have besides path.
func eachEntry(v any, keys string, f func(e SandboxAsk, ok bool)) (problems []AskProblem) {
	if v == nil {
		return nil
	}
	items, ok := v.([]any)
	if !ok {
		// An entry without its list still closes its path, but is not
		// what the file should say.
		problems, items = []AskProblem{{Index: -1, Pathless: true}}, []any{v}
	}
	allowed := strings.Fields(keys)
	for i, it := range items {
		entry, paths, ok := parseAsk(it, allowed)
		if !ok && len(problems) == 0 || !ok && problems[0].Index >= 0 {
			problems = append(problems, AskProblem{Index: i, Pathless: len(paths) == 0})
		}
		for _, p := range paths {
			entry.Path = p
			f(entry, ok)
		}
	}
	return problems
}

// parseAsk reads one entry. paths are those it names, also when the
// entry as a whole is not valid (ok false).
func parseAsk(v any, allowed []string) (e SandboxAsk, paths []string, ok bool) {
	ok = true
	path := func(v any) {
		if s, isStr := v.(string); isStr && strings.TrimSpace(s) != "" {
			paths = append(paths, s)
			return
		}
		ok = false
	}
	m, isObj := v.(map[string]any)
	if !isObj {
		path(v)
		return e, paths, ok
	}
	if list, isList := m["path"].([]any); isList {
		ok = len(list) > 0
		for _, p := range list {
			path(p)
		}
	} else {
		path(m["path"])
	}
	for k, v := range m {
		s, isStr := v.(string)
		switch {
		case k == "path":
		case !slices.Contains(allowed, k):
			ok = false
		case k == "access" && s == "write":
			e.WriteOnly = true
		case k == "yesLasts" && s == "session":
			e.SessionOnly = true
		case k == "reason" && isStr:
			e.Reason = strings.Join(strings.Fields(s), " ")
		default:
			ok = false
		}
	}
	return e, paths, ok
}

// Claude Code 2.1.354's words for an entry that cannot be read.
const askUnreadable = "An entry here can't be read, so its path stays closed with no prompt. If the entry names no path, this file's allow, allowRead and allowWrite lists open nothing."

// allowUnreadable is Claude Code 2.1.354's too.
const allowUnreadable = "Something here can't be read, so it opens nothing."

// RepairSandboxAsk checks sandbox.filesystem.ask, deny and allow of a
// settings document. The path of an entry of ask or deny that cannot be
// read stays closed. When one names no path, the lists of the same file
// that open paths are taken out of top: what the entry was to close must
// not be open through them.
func RepairSandboxAsk(top map[string]any) (repairs []SandboxRepair) {
	listNetworkRules(top)
	sb, _ := top[KeySandbox].(map[string]any)
	fs, _ := sb["filesystem"].(map[string]any)
	for _, key := range []string{"deny", "ask"} {
		v, has := fs[key]
		if !has {
			continue
		}
		var problems []AskProblem
		if key == "deny" {
			_, problems = ParseSandboxDeny(v)
		} else {
			_, problems = ParseSandboxAsk(v)
		}
		if len(problems) == 0 {
			continue
		}
		for _, p := range problems {
			if p.Pathless {
				delete(fs, "allow")
				delete(fs, "allowRead")
				delete(fs, "allowWrite")
			}
			if p.Index < 0 {
				fs[key] = []any{v}
			}
		}
		repairs = append(repairs, SandboxRepair{Path: "sandbox.filesystem." + key, Message: askUnreadable})
	}
	if v, has := fs["allow"]; has {
		if _, problems := ParseSandboxAllow(v); len(problems) > 0 {
			if problems[0].Index < 0 {
				delete(fs, "allow")
			}
			repairs = append(repairs, SandboxRepair{Path: "sandbox.filesystem.allow", Message: allowUnreadable})
		}
	}
	return repairs
}

// repairAskDoc is RepairSandboxAsk for a settings document the daemon
// reads: what an entry that cannot be read closes for the sessions is not
// opened again by the daemon's own copy of the file. The other keys keep
// their order.
func repairAskDoc(doc json.RawMessage) json.RawMessage {
	keys, values, err := orderedObject(doc)
	if err != nil {
		return doc
	}
	var sb map[string]any
	dec := json.NewDecoder(bytes.NewReader(values[KeySandbox]))
	dec.UseNumber()
	if dec.Decode(&sb) != nil || sb == nil {
		return doc
	}
	before, _ := json.Marshal(sb)
	RepairSandboxAsk(map[string]any{KeySandbox: sb})
	after, err := json.Marshal(sb)
	if err != nil || bytes.Equal(before, after) {
		return doc
	}
	values[KeySandbox] = after
	return encodeObject(keys, values)
}
