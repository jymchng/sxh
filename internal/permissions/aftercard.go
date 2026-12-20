package permissions

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// The after-turn card (Claude Code 2.1.351, signed in,
// docs/cc-parity/captures/cc-2.1.351/signedin): when a turn ends on a
// shell command the auto mode classifier blocked, a terminal client asks
// the user to allow it (ctrl+x o once, ctrl+x y for the session or
// always). The daemon decides at the block whether the card will ask:
// the permission.blocked event carries after_turn_card, and the model's
// denial tells it to end its turn on that call
// (tools.AutoDenialCardMessage). A command already answered on a card
// in the session gets the usual denial and no second card, as in Claude
// Code (the retry it allowed once was checked and blocked again, and no
// card followed).

// cardScope returns what the after-turn card will offer for a blocked
// call ("" when no card asks): a call of a main session where a person
// can be asked, not answered on a card before. A single shell command
// is offered "always" (a rule for the exact command); a compound one (a
// pipe, &&, ;, or anything no rule is offered for) "session", as in
// Claude Code 2.1.351 (D348-56). Any other tool's call gets the card
// with no answer ("review": one row that names /permissions; a blocked
// Write, capture 19). A call that starts a subagent gets no card
// (captures 09, 10), and neither does a subagent's own call: its
// ancestors are told (subagent.blocked) and their card asks once the
// subagent has finished (D349-40, capture 14).
func (s *Service) cardScope(ctx context.Context, req tools.CheckRequest, q Query) string {
	cmd := strings.TrimSpace(req.Resource)
	if req.SessionID == "" || req.Tool == SubagentTool || q.Subagent || q.PrintMode ||
		q.DenyInsteadOfPrompting || withoutPrompt(ctx) {
		return ""
	}
	if !isShellTool(q.Effects) {
		return tools.CardReview
	}
	if cmd == "" {
		return ""
	}
	s.mu.Lock()
	answered := s.cardAnswered[req.SessionID][cmd]
	s.mu.Unlock()
	if answered {
		return ""
	}
	return CardScopeFor(cmd)
}

// CardScopeFor is the card's lasting answer for a command: "always" for
// a single simple command, "session" otherwise.
func CardScopeFor(cmd string) string {
	if parts, ok := splitCommands(cmd); ok && len(parts) == 1 {
		return tools.CardAlways
	}
	return tools.CardSession
}

// MarkCardAnswered records that the user answered the card about a
// command of a session: a later block of the same command gets no card.
func (s *Service) MarkCardAnswered(sessionID, command string) {
	command = strings.TrimSpace(command)
	if sessionID == "" || command == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cardAnswered == nil {
		s.cardAnswered = map[string]map[string]bool{}
	}
	if s.cardAnswered[sessionID] == nil {
		s.cardAnswered[sessionID] = map[string]bool{}
	}
	s.cardAnswered[sessionID][command] = true
}
