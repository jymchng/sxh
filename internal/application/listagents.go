package application

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/teams"
)

// listAgentsText is the ListAgents listing in Claude Code 2.1.354's form
// (capture cc-2.1.354/subagent-results/list-agents.txt):
//
//	This session is w-45 [7079c8] — the name other sessions use to …
//
//	Subagents (2):
//	  looker [81fe66]  ·  general-purpose  ·  running  ·  started 21s ago
//
//	Peer sessions (1):
//	  other-one [57eac7]  ·  interactive  ·  idle  ·  started 34s ago
//
// A team's members are listed under "Teammates (N):" between the two, by
// the name SendMessage takes, as Claude Code 2.1.337 does (`ye`: name,
// agent type, `idle` or the run's status, `started … ago`; at most 100
// rows, then `(… N more not shown)`), not under Subagents:
//
//	Teammates (1):
//	  mate  ·  general-purpose  ·  idle  ·  started 21s ago
//
// A teammate's own listing ends that section with its lead, the team
// file's row (`Q`: backend "roster", `joined … ago` from joinedAt):
//
//	team-lead  ·  team-lead  ·  roster  ·  joined 5m ago
//
// The peer sessions are every other session of the daemon the caller can
// message: its parent and the rest of its tree first (their relation in
// place of "interactive"), since an sxh subagent is a session. listed
// are the sessions of earlier pages (paged: there was one); next issues
// the cursor of the page after the shown sessions.
func listAgentsText(p *Peers, listed map[string]bool, paged bool, next func(shown []Peer) string, now time.Time) string {
	name := func(e Peer) string {
		n := e.Handle
		if n == "" {
			n = messaging.CleanLabel(e.Name)
		}
		if n == "" {
			return e.SessionID
		}
		return n + " [" + messaging.Ref(e.SessionID) + "]"
	}
	row := func(e Peer, kind, status string) string {
		out := "  " + name(e) + "  ·  " + kind + "  ·  " + status
		if !e.CreatedAt.IsZero() {
			out += "  ·  started " + startedAgo(now.Sub(e.CreatedAt)) + " ago"
		}
		return out
	}
	sections := []string{"This session is " + name(p.Self) + " — the name other sessions use to message it (it is not listed below; a message to it would be a message to yourself)."}
	var rows []string
	children := append([]Peer(nil), p.Children...)
	sort.SliceStable(children, func(i, j int) bool { return children[i].CreatedAt.Before(children[j].CreatedAt) })
	var mates []Peer
	for _, e := range children { // in the order they were started
		if e.Teammate {
			mates = append(mates, e)
			continue
		}
		kind := e.SubagentType
		if kind == "" {
			kind = agents.GeneralPurpose
		}
		rows = append(rows, row(e, kind, e.Status))
	}
	if len(rows) > 0 {
		sections = append(sections, fmt.Sprintf("Subagents (%d):\n%s", len(rows), strings.Join(rows, "\n")))
	}
	var all, others, lead []Peer
	if p.Parent != nil {
		all = append(all, *p.Parent)
	}
	all = append(append(all, p.Tree...), p.Peers...)
	seen := map[string]bool{p.Self.SessionID: true}
	for _, e := range p.Children {
		seen[e.SessionID] = true
	}
	for _, e := range all {
		switch {
		case seen[e.SessionID]:
		case e.Teammate && e.Relation == messaging.RelationTree:
			mates = append(mates, e) // the caller's fellow teammates
		case e.TeamLead:
			lead = append(lead, e) // the caller's lead, after them
		case !listed[e.SessionID]:
			others = append(others, e)
		}
		seen[e.SessionID] = true
	}
	mates = append(mates, lead...)
	if len(mates) > 0 {
		rows = nil
		for i, e := range mates {
			if i == listAgentsTeammatesMax {
				rows = append(rows, fmt.Sprintf("  (… %d more not shown)", len(mates)-i))
				break
			}
			if e.TeamLead {
				// The team file's row (`ye`: name, agent type, the
				// backend "roster" in place of a status, `joined … ago`).
				parts := []string{orStr(e.TeammateName, teams.LeadName), teams.AgentTypeLead, "roster"}
				if e.JoinedAt != nil && !e.JoinedAt.After(now) && now.Sub(*e.JoinedAt) <= rosterAgeMax {
					parts = append(parts, "joined "+startedAgo(now.Sub(*e.JoinedAt))+" ago")
				}
				rows = append(rows, "  "+strings.Join(parts, "  ·  "))
				continue
			}
			parts := []string{orStr(e.TeammateName, "(unnamed)")}
			if e.SubagentType != "" {
				parts = append(parts, e.SubagentType)
			}
			parts = append(parts, e.Status)
			if !e.CreatedAt.IsZero() {
				parts = append(parts, "started "+startedAgo(now.Sub(e.CreatedAt))+" ago")
			}
			rows = append(rows, "  "+strings.Join(parts, "  ·  "))
		}
		sections = append(sections, fmt.Sprintf("Teammates (%d):\n%s", len(mates), strings.Join(rows, "\n")))
	}
	rows = nil
	more := ""
	for i, e := range others {
		if i == listAgentsOthersMax {
			more = fmt.Sprintf("\n\n(… %d more not shown — call again with cursor=%q for the next page)", len(others)-i, next(others[:i]))
			break
		}
		kind := "interactive"
		if e.Relation != "" && e.Relation != messaging.RelationOther {
			kind = e.Relation
		}
		status := e.Status
		switch status {
		case "completed", "failed", "cancelled", "interrupted":
			status = "idle" // a session between turns
		case "":
			status = "unknown"
		}
		rows = append(rows, row(e, kind, status))
	}
	switch {
	case len(rows) > 0:
		sections = append(sections, fmt.Sprintf("Peer sessions (%d):\n%s", len(others), strings.Join(rows, "\n"))+more)
	case paged:
		sections = append(sections, "(nothing more to list: every agent this call found is on an earlier page — call again with no cursor to list them from the start)")
	case len(p.Children) == 0 && len(mates) == 0:
		sections = append(sections, "No reachable agents — no other sxh session is running on this machine right now (peer messaging itself is available; a session appears here once it is started).")
	}
	return strings.Join(sections, "\n\n")
}

// rosterAgeMax is the oldest joinedAt Claude Code prints (`ge`:
// 315360000000 ms, ten years).
const rosterAgeMax = 315360000000 * time.Millisecond

// listAgentsTeammatesMax is how many teammates ListAgents prints
// (Claude Code: 100).
const listAgentsTeammatesMax = 100

// startedAgo is an age in its largest unit ("21s", "5m", "2h", "3d").
func startedAgo(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d/time.Second), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}
