package app

import "github.com/sxh-io/sxh/internal/tui/state"

// LAUNCH-17: the welcome header names the model with its effort, as
// Claude Code does (`gpt-6-luna with xhigh effort`). The effort is the
// session's configured one (session.config_changed), else the one
// model.list reported for the session; nothing is shown when the model
// takes no effort or none is set (provider default).

const extSessionEffort = "partc.session_effort"

// sessionEffort records model.list's session effort (loadModels).
func sessionEffort(s *state.Session, effort string, applies bool) {
	if !applies {
		effort = "-"
	}
	s.SetExt(extSessionEffort, effort)
}

// headerModel is the header's model text: the model, then " with <effort>
// effort" when an effort applies.
func headerModel(s *state.Session, provider, model string) string {
	if model == "" {
		return ""
	}
	reported, _ := s.Ext(extSessionEffort).(string)
	if reported == "-" {
		return model // the model takes no effort
	}
	if info, ok := state.FindModel(state.ModelCatalog(s), provider, model); ok && !info.SupportsEffort {
		return model
	}
	effort := state.Effort(s)
	if effort == "" {
		effort = reported
	}
	if effort == "" || effort == "auto" {
		return model
	}
	return model + " with " + effortWord(effort) + " effort"
}
