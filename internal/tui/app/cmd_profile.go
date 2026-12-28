package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/profilepick"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /profile [name | none | show [name]] (CFG-15): settings profiles.
//
//	/profile              the picker: profiles by scope, the active one
//	                      marked; Enter for details, switch, show
//	/profile <name>       switch the session to the profile
//	/profile none         stop using a profile
//	/profile show [name]  the profile's file (the active one by default)
//
// Data: profiles.list and profiles.get; switching: session.configure
// {profile}, approver role (docs/protocol/profiles.md). sxh-daemon
// validates the name and applies the switch from the next tool call.

func init() {
	commands.Register(&commands.Command{
		Name: "profile", ArgHint: "[name|none|show [name]]",
		Description: "List, switch or show settings profiles",
		Gate:        string(daemonlink.GateProfiles),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runProfile(strings.Fields(args))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case profilepick.Chosen:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.setProfile(msg.(profilepick.Chosen).Name) }
		case profilepick.Show:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				s := msg.(profilepick.Show)
				return m.showProfile(s.Name, s.Scope)
			}
		}
		return nil
	})
}

func (m *Model) runProfile(args []string) tea.Cmd {
	switch {
	case len(args) == 0:
		return call(m, "profiles.list", map[string]any{"session_id": m.sid()}, func(m *Model, l profilepick.List, err error) tea.Cmd {
			if err != nil {
				return m.failed("profiles.list", err)
			}
			d := profilepick.New(l)
			d.FocusCurrent(m.env())
			return m.Push(d)
		})
	case args[0] == "show" && len(args) <= 2:
		if len(args) == 2 {
			return m.showProfile(args[1], "")
		}
		return call(m, "profiles.list", map[string]any{"session_id": m.sid()}, func(m *Model, l profilepick.List, err error) tea.Cmd {
			if err != nil {
				return m.failed("profiles.list", err)
			}
			if l.Active == "" {
				m.toast("No active profile · /profile to choose one", 5*time.Second)
				return nil
			}
			return m.showProfile(l.Active, "")
		})
	case len(args) == 1 && (args[0] == "none" || args[0] == "off"):
		return m.setProfile("")
	case len(args) == 1:
		return m.setProfile(args[0])
	}
	m.toast("Usage: /profile [name|none|show [name]]", 5*time.Second)
	return nil
}

// setProfile sends session.configure {profile}; the daemon reports an
// unknown, invalid or untrusted profile.
func (m *Model) setProfile(name string) tea.Cmd {
	return m.configure(map[string]any{"profile": name}, func(m *Model) {
		if name == "" {
			m.toast("Stopped using a profile · applies from the next tool call", 5*time.Second)
			return
		}
		m.toast("Switched to profile "+kit.Clean(name)+" · applies from the next tool call", 5*time.Second)
	})
}

// profileDetail is the part of profiles.get the pane shows.
type profileDetail struct {
	Profile     profilepick.Profile `json:"profile"`
	Active      bool                `json:"active"`
	Text        string              `json:"text"`
	Redacted    bool                `json:"redacted"`
	Diagnostics []struct {
		Severity string `json:"severity"`
		Message  string `json:"message"`
		Key      string `json:"key"`
		Line     int    `json:"line"`
	} `json:"diagnostics"`
}

// showProfile opens the profile's file in a text pane.
func (m *Model) showProfile(name, scope string) tea.Cmd {
	params := map[string]any{"session_id": m.sid(), "name": name}
	if scope != "" {
		params["scope"] = scope
	}
	return call(m, "profiles.get", params, func(m *Model, d profileDetail, err error) tea.Cmd {
		if err != nil {
			return m.failed("profiles.get", err)
		}
		return m.Push(&kit.TextPane{
			PaneID: profilepick.ShowID, Heading: "Profile " + kit.Clean(d.Profile.Name),
			Render: func(env dialogs.Env, w int) []string { return profileLines(env, d, w) },
		})
	})
}

func profileLines(env dialogs.Env, d profileDetail, w int) []string {
	state := d.Profile.Scope + " profile"
	if d.Active {
		state += " · active"
	}
	out := []string{"  " + kit.Dim(env, term.Truncate(state+" · "+kit.Clean(d.Profile.Path), max(w-2, 4))), ""}
	if d.Redacted {
		out = append(out, "  "+env.Theme.Render(theme.Warning, "env values are hidden on this connection"), "")
	}
	for _, l := range strings.Split(strings.TrimRight(d.Text, "\n"), "\n") {
		out = append(out, "  "+term.Truncate(term.Sanitize(l, term.Inline), max(w-2, 4)))
	}
	for _, g := range d.Diagnostics {
		tok := theme.Warning
		if g.Severity == "error" {
			tok = theme.Error
		}
		text := kit.Clean(g.Message)
		if g.Key != "" {
			text += " (" + kit.Clean(g.Key)
			if g.Line > 0 {
				text += fmt.Sprintf(", line %d", g.Line)
			}
			text += ")"
		}
		out = append(out, "")
		out = append(out, kit.Para(env, text, w, 2, tok)...)
	}
	return out
}

// settingsScope is one entry of settings.get scopes, as /status reads it.
type settingsScope struct {
	Scope        string `json:"scope"`
	Exists       bool   `json:"exists"`
	Loaded       bool   `json:"loaded"`
	Profile      string `json:"profile"`
	ProfileScope string `json:"profile_scope"`
}

// statusSettings is the part of settings.get that /status uses: the
// loaded scopes (Setting sources) and the active profile (Profile).
type statusSettings struct {
	Profile string          `json:"profile"`
	Scopes  []settingsScope `json:"scopes"`
	// ValidationErrors: the entries and files that were skipped.
	ValidationErrors []settingsProblem `json:"validation_errors"`
}

// skippedEntryFiles are the settings files with an entry that was
// skipped (a malformed permission rule), in the order of the list.
func (p statusSettings) skippedEntryFiles() []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range p.ValidationErrors {
		if e.Severity == "warning" && e.File != "" && !seen[e.File] {
			seen[e.File] = true
			out = append(out, e.File)
		}
	}
	return out
}

// missingProfile is the /status Profile row: set only when the active
// profile's file is gone (it applies nothing); a loaded profile is named
// among the setting sources.
func (p statusSettings) missingProfile() string {
	if p.Profile == "" {
		return ""
	}
	for _, s := range p.Scopes {
		if s.Scope == "profile" && s.Exists {
			return ""
		}
	}
	return kit.Clean(p.Profile) + " (missing: it applies nothing)"
}
