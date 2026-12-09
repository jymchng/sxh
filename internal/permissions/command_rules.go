package permissions

import "context"

// Command permissions (Claude Code 2.1.337's command allowedTools): a
// turn that runs a command carrying allowedTools rules (turn metadata
// turn.MetaCommandAllowedTools, e.g. /statusline's "Read(~/**)") allows
// the calls they match while it runs, and so do the subagents it starts,
// whose sessions point at it with ParentTurnID. The rules are session
// rules of that evaluation only; nothing is stored as a grant.

// maxCommandRuleDepth bounds the walk up the subagent chain.
const maxCommandRuleDepth = 8

// commandRules returns the allow rules of the command turns governing a
// call: the call's own turn, then each ancestor turn that started the
// subagent session making it.
func (s *Service) commandRules(ctx context.Context, sessionID, turnID, workspace string) []PolicyRule {
	var out []PolicyRule
	rc := RuleContext{WorkspaceRoot: workspace, Home: s.home}
	for depth := 0; depth < maxCommandRuleDepth && turnID != "" && sessionID != ""; depth++ {
		if t, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID); err == nil && t.SessionID == sessionID && !t.Status.Terminal() {
			for _, text := range t.CommandAllowedTools() {
				rules, err := ParseRule(text, Allow, rc)
				if err != nil {
					continue
				}
				for _, r := range rules {
					r.Source, r.ID = SourceSession, "command:"+t.ID
					out = append(out, r)
				}
			}
		}
		out = append(out, s.skillRules(ctx, sessionID, turnID, rc)...)
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
		if err != nil {
			break
		}
		sessionID, turnID = sess.ParentSessionID, sess.ParentTurnID
	}
	return out
}
