package state

import (
	"path/filepath"
	"strings"
)

// On-demand instruction files (MEM-04): when a file tool touches a path
// that activates a nested CLAUDE.md or a path-scoped rule, the daemon
// emits instructions.loaded {trigger: "path", call_id, files}; Claude
// Code shows each file under the tool call as `⎿ Loaded <path>` (its
// nested_memory attachment), the path relative to the working directory.

const extLoaded = "instructions.loaded"

func init() { Register("instructions.loaded", reduceInstructionsLoaded) }

func reduceInstructionsLoaded(s *Session, e Event) Change {
	var p struct {
		Trigger string `json:"trigger"`
		CallID  string `json:"call_id"`
		Files   []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	if e.Decode(&p) != nil || p.Trigger != "path" || p.CallID == "" || len(p.Files) == 0 {
		return Change{}
	}
	m, _ := s.Ext(extLoaded).(map[string][]string)
	if m == nil {
		m = map[string][]string{}
		s.SetExt(extLoaded, m)
	}
	for _, f := range p.Files {
		if f.Path == "" || containsStr(m[p.CallID], f.Path) {
			continue
		}
		m[p.CallID] = append(m[p.CallID], f.Path)
	}
	return Change{Items: s.touchCall(p.CallID)}
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// LoadedBy returns the instruction files a tool call loaded, as Claude
// Code displays them: relative to the working directory when inside it.
func (s *Session) LoadedBy(callID string) []string {
	m, _ := s.Ext(extLoaded).(map[string][]string)
	paths := m[callID]
	if len(paths) == 0 {
		return nil
	}
	cwd := s.Cwd()
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if cwd != "" {
			if rel, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(rel, "..") {
				p = rel
			}
		}
		out = append(out, p)
	}
	return out
}
