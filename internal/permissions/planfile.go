package permissions

import (
	"path/filepath"
	"strings"
)

// PlanFileFunc returns the plan file of a session ("" when it has none).
type PlanFileFunc func(sessionID string) string

// SetPlanFiles installs the plan file lookup. In plan mode the model
// writes its plan to that file with Write and Edit, as in Claude Code
// ("this is the only file you are allowed to edit"); every other write
// stays denied.
func (s *Service) SetPlanFiles(fn PlanFileFunc) {
	s.planMu.Lock()
	defer s.planMu.Unlock()
	s.planFile = fn
}

func (s *Service) planFileOf(sessionID string) string {
	s.planMu.RLock()
	defer s.planMu.RUnlock()
	if s.planFile == nil || sessionID == "" {
		return ""
	}
	return s.planFile(sessionID)
}

// planFileCall reports a Read, Write or Edit of the session's plan file
// in plan mode: allowed without asking (Claude Code's plan mode allows
// the plan file and nothing else).
func planFileCall(q Query) bool {
	if q.Mode != ModePlan || q.PlanFile == "" || q.Path == nil {
		return false
	}
	switch q.Tool {
	case "Read", "Write", "Edit":
	default:
		return false
	}
	want := filepath.Clean(q.PlanFile)
	return filepath.Clean(q.Path.Abs) == want || filepath.Clean(q.Path.Real) == want
}

// MemoryDirsFunc returns the memory directories of a session (the
// project's, and the agent's for an agent with its own memory).
type MemoryDirsFunc func(sessionID string) []string

// SetMemoryDirs installs the memory directory lookup. As in Claude Code,
// the model writes its memory files with Write and Edit ("write to it
// directly with the Write tool") without being asked, outside plan mode.
func (s *Service) SetMemoryDirs(fn MemoryDirsFunc) {
	s.planMu.Lock()
	defer s.planMu.Unlock()
	s.memoryDirs = fn
}

func (s *Service) memoryDirsOf(sessionID string) []string {
	s.planMu.RLock()
	defer s.planMu.RUnlock()
	if s.memoryDirs == nil || sessionID == "" {
		return nil
	}
	return s.memoryDirs(sessionID)
}

// memoryFileCall reports a Read, Write or Edit of a file below one of the
// session's memory directories, outside plan mode.
func memoryFileCall(q Query) bool {
	if q.Mode == ModePlan || len(q.MemoryDirs) == 0 || q.Path == nil {
		return false
	}
	switch q.Tool {
	case "Read", "Write", "Edit":
	default:
		return false
	}
	for _, dir := range q.MemoryDirs {
		dir = filepath.Clean(dir)
		if dir == "" || dir == "." || dir == string(filepath.Separator) {
			continue
		}
		inside := func(p string) bool {
			rel, err := filepath.Rel(dir, filepath.Clean(p))
			return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
		}
		if inside(q.Path.Abs) && inside(q.Path.Real) {
			return true
		}
	}
	return false
}
