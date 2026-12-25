package dialogs

import (
	"fmt"
	"strings"
	"time"
)

// The /list-agents (/peers) listing (MSG-10, CMD-24; BE-E2 messaging.md
// session.peers): the sessions this session can message, as Claude Code
// 2.1.337 prints it.

// Peer is one session.peers entry.
type Peer struct {
	SessionID      string    `json:"session_id"`
	Name           string    `json:"name"`
	Addr           string    `json:"handle"` // the daemon's messaging handle (MSG-09)
	Ref            string    `json:"ref"`    // short ref when the handle collides
	Workspace      string    `json:"workspace"`
	Relation       string    `json:"relation"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status"`
	QueuedMessages int       `json:"queued_messages"`
	LastActivityAt time.Time `json:"last_activity_at"`
	CreatedAt      time.Time `json:"created_at"`
	SubagentType   string    `json:"subagent_type"`
	// Teammate marks an agent-teams member and TeammateName is its name
	// on the team (feature peers_teammate).
	Teammate     bool   `json:"teammate"`
	TeammateName string `json:"teammate_name"`
	// TeamLead marks the lead in a teammate's own listing and JoinedAt
	// is when it joined the team (feature peers_team_lead).
	TeamLead bool      `json:"team_lead"`
	JoinedAt time.Time `json:"joined_at"`
}

// Handle is how /msg addresses the peer: its daemon handle, else its
// name, else its id. A handle shared with another session (Ref set) is
// not an address: the id is used.
func (p Peer) Handle() string {
	if p.Ref != "" {
		return p.SessionID
	}
	if p.Addr != "" {
		return p.Addr
	}
	if p.Name != "" && !strings.ContainsAny(p.Name, " \t") {
		return p.Name
	}
	return p.SessionID
}

// PeersResult is the session.peers result.
type PeersResult struct {
	Self     *Peer  `json:"self"`
	Parent   *Peer  `json:"parent"`
	Children []Peer `json:"children"`
	Tree     []Peer `json:"tree"`
	Peers    []Peer `json:"peers"`
}

// PrefillIntent puts text in the composer.
type PrefillIntent struct{ Text string }

// token is the name other sessions use for the peer (Claude Code's
// `name [ref]`).
func (p Peer) token() string {
	n := p.Addr
	if n == "" {
		n = p.Name
	}
	if n == "" {
		n = p.SessionID
	}
	if p.Ref != "" {
		n += " [" + p.Ref + "]"
	}
	return n
}

// startedAgo is Claude Code's "started 5m ago" with the largest unit only.
func startedAgo(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return "started " + mostSignificant(max(now.Sub(t), 0)) + " ago"
}

// teammatesMax is how many teammates /list-agents prints (Claude Code:
// 100, then `(… N more not shown)`).
const teammatesMax = 100

// teamLead is the lead's name and agent type in a team file, and
// rosterAgeMax the oldest joinedAt Claude Code prints (`ge`, ten years).
const (
	teamLead     = "team-lead"
	rosterAgeMax = 315360000000 * time.Millisecond
)

// ptrPeers is p as a list (empty when nil).
func ptrPeers(p *Peer) []Peer {
	if p == nil {
		return nil
	}
	return []Peer{*p}
}

// ListAgentsText is Claude Code 2.1.337's /list-agents output for a
// session.peers result (r nil: the list could not be read; listErr then
// explains). Subagents are the session's children that are not on its
// team; the team's members are under "Teammates" (`_na`, `Pe`: `
// [idle]  ·  mate  ·  general-purpose  ·  started 5m ago`, by the name
// SendMessage takes), a teammate's lead last, as the team file's row
// (`  [roster]  ·  team-lead  ·  team-lead  ·  joined 5m ago`); every
// other session (parent, tree, the rest of the daemon) is under "Other
// sxh sessions".
func ListAgentsText(r *PeersResult, now time.Time) string {
	const sep = "  \u00b7  "
	var sections []string
	var self string
	if r == nil {
		sections = append(sections, "(the session list on this machine could not be read just now \u2014 other local sessions may be missing from this listing; try /list-agents again shortly)")
	} else {
		if r.Self != nil {
			self = "This session: " + r.Self.token() + " (the name other sessions use to message it)"
		}
		var subs []string
		var mates []Peer
		for _, c := range r.Children {
			if c.Teammate {
				mates = append(mates, c)
				continue
			}
			typ := c.SubagentType
			if typ == "" {
				typ = "general-purpose"
			}
			row := "  [" + c.Status + "]" + sep + c.token() + sep + typ
			if a := startedAgo(now, c.CreatedAt); a != "" {
				row += sep + a
			}
			subs = append(subs, row)
		}
		if len(subs) > 0 {
			sections = append(sections, fmt.Sprintf("Subagents (%d):\n%s", len(subs), strings.Join(subs, "\n")))
		}
		var others []string
		seen := map[string]bool{}
		for _, c := range r.Children {
			seen[c.SessionID] = true
		}
		for _, p := range r.Tree {
			// A teammate's fellow teammates.
			if p.Teammate && !seen[p.SessionID] && (r.Self == nil || p.SessionID != r.Self.SessionID) {
				seen[p.SessionID] = true
				mates = append(mates, p)
			}
		}
		// A teammate's lead: the team file's row, after the teammates
		// (Claude Code `Q`: backend "roster", `joined … ago`).
		for _, p := range append(append([]Peer(nil), ptrPeers(r.Parent)...), r.Tree...) {
			if p.TeamLead && !seen[p.SessionID] {
				seen[p.SessionID] = true
				mates = append(mates, p)
			}
		}
		if len(mates) > 0 {
			var rows []string
			for i, c := range mates {
				if i == teammatesMax {
					rows = append(rows, fmt.Sprintf("  (\u2026 %d more not shown)", len(mates)-i))
					break
				}
				if c.TeamLead {
					name := c.TeammateName
					if name == "" {
						name = teamLead
					}
					row := "  [roster]" + sep + name + sep + teamLead
					if !c.JoinedAt.IsZero() && !c.JoinedAt.After(now) && now.Sub(c.JoinedAt) <= rosterAgeMax {
						row += sep + "joined " + mostSignificant(now.Sub(c.JoinedAt)) + " ago"
					}
					rows = append(rows, row)
					continue
				}
				status := c.Status
				if status == "" {
					status = "in-process" // Claude Code: the backend, without a status
				}
				name := c.TeammateName
				if name == "" {
					name = "(unnamed)"
				}
				row := "  [" + status + "]" + sep + name
				if c.SubagentType != "" {
					row += sep + c.SubagentType
				}
				if a := startedAgo(now, c.CreatedAt); a != "" {
					row += sep + a
				}
				rows = append(rows, row)
			}
			sections = append(sections, fmt.Sprintf("Teammates (%d):\n%s", len(mates), strings.Join(rows, "\n")))
		}
		var all []Peer
		if r.Parent != nil {
			all = append(all, *r.Parent)
		}
		all = append(append(all, r.Tree...), r.Peers...)
		for _, p := range all {
			if seen[p.SessionID] || (r.Self != nil && p.SessionID == r.Self.SessionID) {
				continue
			}
			seen[p.SessionID] = true
			status := p.Status
			switch status {
			case "":
				status = "unknown"
			case "completed", "failed", "cancelled", "interrupted":
				// A session between turns is idle (Claude Code 2.1.341
				// words its other sessions so; a subagent keeps its
				// outcome).
				status = "idle"
			}
			cwd := p.Workspace
			if cwd == "" {
				cwd = "(unknown directory)"
			}
			tok := p.token()
			if p.Kind == "fork" {
				tok += " \u2442" // ⑂: a /fork copy (Claude Code: "mybranch ⑂")
			}
			row := "  [" + status + "]" + sep + tok + sep + cwd
			if a := startedAgo(now, p.CreatedAt); a != "" {
				row += sep + a
			}
			others = append(others, row)
		}
		if len(others) > 0 {
			sections = append(sections, fmt.Sprintf("Other sxh sessions (%d):\n%s", len(others), strings.Join(others, "\n")))
		}
	}
	if len(sections) == 0 {
		if self != "" {
			return self + "\n\nNo subagents, teammates or other sxh sessions \u2014 no other session is running on this machine right now; peer messaging itself is available."
		}
		return "No subagents, teammates or other sxh sessions."
	}
	if self != "" {
		return self + "\n\n" + strings.Join(sections, "\n\n")
	}
	return strings.Join(sections, "\n\n")
}
