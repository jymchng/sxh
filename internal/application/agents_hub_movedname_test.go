package application

import (
	"testing"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// OWN-129: the agents view's row for a session started in a terminal as
// an agent reads the agent's name until the session has one (Claude
// Code 2.1.358, live, captures cc-2.1.358/session-marks/agent-view.txt:
// the row of a moved `claude --agent rev` session is `rev`). A
// background job is named after its task, as before.
func TestMovedAgentName(t *testing.T) {
	sess := func(name, source, settings string, cfg, meta map[string]string) *session.Session {
		s := &session.Session{Name: name, Config: map[string]string{}, Metadata: map[string]string{}}
		if settings != "" {
			s.Config[ConfigSettings] = settings
		}
		if source != "" {
			s.Metadata[session.MetaNameSource] = source
		}
		for k, v := range cfg {
			s.Config[k] = v
		}
		for k, v := range meta {
			s.Metadata[k] = v
		}
		return s
	}
	rev := `{"agent":"rev"}`
	for _, c := range []struct {
		what string
		s    *session.Session
		want string
	}{
		{"terminal agent session", sess("", "", rev, nil, nil), "rev"},
		{"with the name given at creation", sess("fix it", "", rev, nil, nil), "rev"},
		{"the claude agent", sess("", "", `{"agent":"claude"}`, nil, nil), "sxh"},
		{"renamed by the person", sess("my name", "user", rev, nil, nil), ""},
		{"named by the daemon", sess("parser fix", "auto", rev, nil, nil), ""},
		{"no agent", sess("", "", `{"model":"x"}`, nil, nil), ""},
		{"no flag settings", sess("", "", "", nil, nil), ""},
		{"a task of the view", sess("", "", rev, map[string]string{ConfigBackground: "true"}, map[string]string{"started_from": "agents_view"}), ""},
		{"sxh --bg --agent", sess("fix it", "", rev, nil, map[string]string{"background": "running"}), ""},
	} {
		if got := movedAgentName(c.s); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
	sub := sess("", "", rev, nil, nil)
	sub.Kind = session.KindSubagent
	if got := movedAgentName(sub); got != "" {
		t.Errorf("a subagent session: %q", got)
	}
}

// OWN-129: session.overview marks the sessions started as background
// jobs (background_job): by the config key of `sxh --bg` and of an
// agents view's tasks, by the metadata of `sxh --bg`, or by the mark of
// a view's task. A session of a terminal is none.
func TestBackgroundJob(t *testing.T) {
	for _, c := range []struct {
		cfg, meta map[string]string
		want      bool
	}{
		{nil, nil, false},
		{map[string]string{ConfigBackground: "true"}, nil, true},
		{map[string]string{ConfigBackground: "false"}, nil, false},
		{nil, map[string]string{"background": "running"}, true},
		{nil, map[string]string{"started_from": "agents_view"}, true},
		{map[string]string{ConfigModel: "x"}, map[string]string{session.MetaNameSource: "user"}, false},
	} {
		s := &session.Session{Config: c.cfg, Metadata: c.meta}
		if got := backgroundJob(s); got != c.want {
			t.Errorf("config %v metadata %v: %v, want %v", c.cfg, c.meta, got, c.want)
		}
	}
}
