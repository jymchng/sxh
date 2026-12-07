package permissions

import "path/filepath"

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
