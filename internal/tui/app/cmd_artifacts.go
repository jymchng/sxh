package app

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/term"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /artifacts (ART-11): the pages the Artifact tool published, from
// page.list. `/artifacts` lists them with their links; `open [n]` opens
// one in the browser and `copy [n]` copies its link (n from the
// listing, or an id; by default the most recent page of this session,
// Claude Code's picker; ctrl+] opens this session's most recent one, as
// Claude Code's app:openArtifact; while the keyboard cursor is shown,
// ctrl+] opens the link under it instead, the Selection context's
// binding).

type artifactPage struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Version   int    `json:"version"`
	UpdatedAt string `json:"updated_at"`
	SessionID string `json:"session_id"`
}

// extArtifactsAvailable holds page.list's "available" for the session.
const extArtifactsAvailable = "artifacts.available"

func artifactsAvailable(m *Model) bool {
	v, _ := m.s.Ext(extArtifactsAvailable).(bool)
	return v
}

// checkArtifactsAvailable reads whether the daemon can serve this
// session's pages.
func (m *Model) checkArtifactsAvailable() tea.Cmd {
	m.s.SetExt(extArtifactsAvailable, nil)
	if m.o.Link == nil || m.sid() == "" || !m.gate(string(daemonlink.GateArtifactPages)) {
		return nil
	}
	return call(m, "page.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
		Available bool `json:"available"`
	}, err error) tea.Cmd {
		if err == nil {
			m.s.SetExt(extArtifactsAvailable, r.Available)
		}
		return nil
	})
}

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.checkArtifactsAvailable() })
	// ctrl+] (Claude Code's app:openArtifact): the most recent artifact
	// from this session, in the browser.
	RegisterActionHandler(keymap.AppOpenArtifact, func(m *Model, _ string) tea.Cmd {
		if m.o.Link == nil || !m.gate(string(daemonlink.GateArtifactPages)) {
			return m.unavailable("artifacts", string(daemonlink.GateArtifactPages))
		}
		return call(m, "page.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
			Pages []artifactPage `json:"pages"`
		}, err error) tea.Cmd {
			if err != nil {
				return m.failed("page.list", err)
			}
			for _, p := range r.Pages {
				if p.SessionID == m.sid() && p.URL != "" {
					target := p.URL
					return func() tea.Msg { return openedMsg{target: target, err: openTarget(target)} }
				}
			}
			m.toasts.Show("No artifact from this session yet", m.now, 3*time.Second)
			return nil
		})
	})
	commands.Register(&commands.Command{
		Name: "artifacts", ArgHint: "[open|copy] [n]",
		Description: "List the artifacts the model published, open one or copy its link",
		Gate:        string(daemonlink.GateArtifactPages),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return call(m, "page.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
				Pages []artifactPage `json:"pages"`
			}, err error) tea.Cmd {
				if err != nil {
					return m.recordFailed("artifacts", args, "page.list", err)
				}
				return m.artifactsRun(args, r.Pages)
			})
		},
	})
}

func (m *Model) artifactsRun(args string, pages []artifactPage) tea.Cmd {
	f := strings.Fields(args)
	verb := ""
	if len(f) > 0 {
		verb = f[0]
	}
	switch verb {
	case "":
		if len(pages) == 0 {
			text := "No artifacts yet. Ask the model to make one."
			return m.record("artifacts", args, text, recUser, noticeLines(theme.Subtle, text))
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Artifacts (%s):", kit.Plural(len(pages), "artifact"))
		for i, p := range pages {
			when := p.UpdatedAt
			if t, err := time.Parse(time.RFC3339, p.UpdatedAt); err == nil {
				when = t.Local().Format("2006-01-02 15:04")
			}
			mine := ""
			if p.SessionID == m.sid() {
				mine = " · this session"
			}
			fmt.Fprintf(&b, "\n%d. %s · v%d · %s%s\n   %s", i+1, kit.Clean(p.Title), p.Version, when, mine, kit.Clean(p.URL))
		}
		b.WriteString("\n/artifacts open [n] opens one · /artifacts copy [n] copies its link")
		text := b.String()
		return m.record("artifacts", args, text, recUser, noticeLines(theme.Text, strings.Split(text, "\n")...))
	case "open", "copy":
		p, ok := pickArtifact(pages, f[1:], m.sid())
		if !ok {
			text := "No such artifact. Run /artifacts to list them."
			return m.record("artifacts", args, text, recUser, toastFallback(text, 4*time.Second))
		}
		if p.URL == "" {
			text := "This artifact has no link: the daemon's HTTP server is off and no artifacts.publishDir is set."
			return m.record("artifacts", args, text, recUser, toastFallback(text, 5*time.Second))
		}
		if verb == "copy" {
			url := p.URL
			return m.clipboard(url, nil, func(m *Model, _ term.CopyMethod, _ any) tea.Cmd {
				return m.record("artifacts", args, "Copied "+url, recUser, nil)
			})
		}
		target := p.URL
		return tea.Batch(func() tea.Msg { return openedMsg{target: target, err: openTarget(target)} },
			m.record("artifacts", args, "Opened "+target, recUser, nil))
	}
	text := "Usage: /artifacts [open|copy] [n]"
	return m.record("artifacts", args, text, recUser, toastFallback(text, 4*time.Second))
}

// pickArtifact picks by listing number or id; with none, the most
// recent page of this session, else the most recent page.
func pickArtifact(pages []artifactPage, rest []string, sid string) (artifactPage, bool) {
	if len(pages) == 0 {
		return artifactPage{}, false
	}
	if len(rest) == 0 {
		for _, p := range pages {
			if p.SessionID == sid {
				return p, true
			}
		}
		return pages[0], true
	}
	if n, err := strconv.Atoi(rest[0]); err == nil {
		if n >= 1 && n <= len(pages) {
			return pages[n-1], true
		}
		return artifactPage{}, false
	}
	for _, p := range pages {
		if p.ID == rest[0] || p.URL == rest[0] {
			return p, true
		}
	}
	return artifactPage{}, false
}
