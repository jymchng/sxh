package state

import "encoding/json"

// Session lifecycle and configuration events.

func init() {
	for _, typ := range []string{"session.created", "session.updated", "session.paused", "session.resumed",
		"session.archived", "session.completed", "session.failed"} {
		Register(typ, reduceSessionStatus)
	}
	Register("session.config_changed", reduceConfigChanged)
	Register("shell.cwd_changed", reduceShellCwd)
	Register("workspace.moved", reduceWorkspaceMoved)
}

// reduceWorkspaceMoved handles workspace.moved {workspace_path, cwd}:
// EnterWorktree or ExitWorktree moved the session's primary root (the
// shell.cwd_changed that follows sets the working directory).
func reduceWorkspaceMoved(s *Session, e Event) Change {
	var p struct {
		WorkspacePath string `json:"workspace_path"`
	}
	if err := e.Decode(&p); err != nil || p.WorkspacePath == "" {
		return Change{}
	}
	s.info.WorkspacePath = p.WorkspacePath
	if s.info.Config != nil && s.info.Config[ConfigShellCwd] == p.WorkspacePath {
		delete(s.info.Config, ConfigShellCwd)
	}
	return Change{Session: true}
}

// ConfigShellCwd is the session config key holding the working directory
// of its shell commands when it differs from the workspace (daemon:
// application.ConfigShellCwd).
const ConfigShellCwd = "shell.cwd"

// reduceShellCwd handles shell.cwd_changed {cwd}: "/cd" or a "!cd" moved
// the session's working directory.
func reduceShellCwd(s *Session, e Event) Change {
	var p struct {
		Cwd string `json:"cwd"`
	}
	if err := e.Decode(&p); err != nil || p.Cwd == "" {
		return Change{}
	}
	if s.info.Config == nil {
		s.info.Config = map[string]string{}
	}
	if p.Cwd == s.info.WorkspacePath {
		delete(s.info.Config, ConfigShellCwd)
	} else {
		s.info.Config[ConfigShellCwd] = p.Cwd
	}
	return Change{Session: true}
}

// reduceSessionStatus handles {session_id, status, name?, metadata?}.
func reduceSessionStatus(s *Session, e Event) Change {
	var p struct {
		Status   string            `json:"status"`
		Name     string            `json:"name"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := e.Decode(&p); err != nil {
		return Change{}
	}
	if p.Status != "" {
		s.info.Status = p.Status
	}
	if p.Name != "" {
		s.info.Name = p.Name
	}
	if p.Metadata != nil {
		s.info.Metadata = p.Metadata
	}
	if !e.OccurredAt.IsZero() {
		s.info.UpdatedAt = e.OccurredAt
	}
	return Change{Session: true}
}

// reduceConfigChanged handles session.config_changed {changed:{key:value}}
// (contract D1). A null value removes the key.
func reduceConfigChanged(s *Session, e Event) Change {
	var p struct {
		Changed map[string]json.RawMessage `json:"changed"`
	}
	if err := e.Decode(&p); err != nil {
		return Change{}
	}
	if s.info.Config == nil {
		s.info.Config = map[string]string{}
	}
	for k, raw := range p.Changed {
		if len(raw) == 0 || string(raw) == "null" {
			delete(s.info.Config, k)
			continue
		}
		v := string(raw)
		var str string
		if json.Unmarshal(raw, &str) == nil {
			v = str
		}
		if k == "permission_mode" && v == "plan" && s.PermissionMode() != "plan" {
			if s.beforePlan = s.PermissionMode(); s.beforePlan == "" {
				s.beforePlan = "default"
			}
		}
		s.info.Config[k] = v
		switch k {
		case "model":
			s.model = v
		case "provider":
			s.provider = v
		}
	}
	return Change{Session: true}
}
