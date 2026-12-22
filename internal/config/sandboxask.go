package config

import (
	"encoding/json"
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

// AskProblem is an entry of sandbox.filesystem.ask that cannot be read:
// its place in the list (-1 for the value itself), and whether it names
// no path, so that what it was to close is not known.
type AskProblem struct {
	Index    int
	Pathless bool
}

// ParseSandboxAsk reads the value of sandbox.filesystem.ask.
func ParseSandboxAsk(v any) (list SandboxAskList, problems []AskProblem) {
	if v == nil {
		return nil, nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil, []AskProblem{{Index: -1, Pathless: true}}
	}
	for i, it := range items {
		entry, paths, ok := parseAsk(it)
		if !ok {
			problems = append(problems, AskProblem{Index: i, Pathless: len(paths) == 0})
			entry = SandboxAsk{Never: true}
		}
		for _, p := range paths {
			e := entry
			e.Path = p
			list = append(list, e)
		}
	}
	return list, problems
}

// parseAsk reads one entry. paths are those it names, also when the
// entry as a whole is not valid (ok false).
func parseAsk(v any) (e SandboxAsk, paths []string, ok bool) {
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

// Claude Code 2.1.354's words for an entry that cannot be read (its
// allow and deny lists of filesystem are not sxh's keys).
const askUnreadable = "An entry here can't be read, so its path stays closed with no prompt. If the entry names no path, this file's allow, allowRead and allowWrite lists open nothing."

// RepairSandboxAsk checks sandbox.filesystem.ask of a settings document.
// The path of an entry that cannot be read stays closed. When one names
// no path, the lists of the same file that open paths are taken out of
// top: what the entry was to close must not be open through them.
func RepairSandboxAsk(top map[string]any) []SandboxRepair {
	sb, _ := top[KeySandbox].(map[string]any)
	fs, _ := sb["filesystem"].(map[string]any)
	v, has := fs["ask"]
	if !has {
		return nil
	}
	_, problems := ParseSandboxAsk(v)
	if len(problems) == 0 {
		return nil
	}
	for _, p := range problems {
		if p.Pathless {
			delete(fs, "allowRead")
			delete(fs, "allowWrite")
		}
		if p.Index < 0 {
			delete(fs, "ask")
		}
	}
	return []SandboxRepair{{Path: "sandbox.filesystem.ask", Message: askUnreadable}}
}
