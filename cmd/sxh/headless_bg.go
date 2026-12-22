package main

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// backgroundNote names the background work a headless run leaves
// running in sxh-daemon (HEAD-06; D15: print mode never waits for it):
// `sxh: 2 processes and 1 agent keep running in sxh-daemon: npm run dev,
// tail -f log, Review the diff · sxh --resume <id>`. "" when nothing
// runs. It goes to stderr, so stdout keeps only the reply or the JSON.
func backgroundNote(s *state.Session, sid string) string {
	var info app.ExitInfo
	var names []string
	b := s.Background()
	for _, p := range b.Processes() {
		if p.Running() && b.MonitorOfProcess(p.ID) == nil {
			info.Shells++
			names = append(names, firstOf(p.Name, p.Command, p.ID))
		}
	}
	for _, m := range b.Monitors() {
		if m.Active() {
			info.Monitors++
			names = append(names, firstOf(m.Description, m.Command, m.ID))
		}
	}
	for _, a := range s.Agents().All() {
		if a.Live() {
			info.Agents++
			names = append(names, a.Label())
		}
	}
	for _, w := range s.Workflows() {
		if w.Running() {
			info.Workflows++
			names = append(names, firstOf(w.Description, w.Name, w.TaskID))
		}
	}
	what := keepsRunning(info)
	if what == "" {
		return ""
	}
	for i, n := range names {
		names[i] = term.Truncate(term.Sanitize(n, term.Inline), 40)
	}
	if len(names) > 3 {
		names = append(names[:3], "…")
	}
	return "sxh: " + what + ": " + strings.Join(names, ", ") + " · sxh --resume " + sid
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}
