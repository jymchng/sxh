package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/permissions/automode"
	"github.com/sxh-io/sxh/internal/settings"
)

// The auto mode rules reminder (Claude Code 2.1.353, D353-97; live
// captures docs/cc-parity/captures/cc-2.1.353/auto-mode-rules/). While
// a session is in auto mode its model is shown the block rules of the
// settings, whatever the provider: a <system-reminder> block
// (ccprompt.AutoModeRules) that opens the user message of a prompt,
// before every other block of that message:
//
//   - with the first prompt of an auto mode session, a subagent's first
//     prompt included, or with the next prompt after auto mode is
//     entered;
//   - again with the next prompt after the lists changed (the whole
//     block), and with the first prompt after a compaction;
//   - not again otherwise: not after leaving auto mode and coming back
//     with the same lists;
//   - never in another mode, and never when the three lists are empty.
//
// The lists: autoMode.hard_deny and autoMode.soft_deny as the
// classifier reads them (the user, flag and managed settings, not the
// project's files; "$defaults" is not listed), and the permissions.deny
// rules of every settings file (autoModeDenyShown).
//
// The block is stored with the prompt (item field "lead_reminders"), so
// later requests repeat it where it was sent and a resumed session
// knows what its model was told.

// autoModeRulesText is the reminder a session's model would be shown
// now ("" in another mode or with no rule), as a whole block.
func (s *Services) autoModeRulesText(ctx context.Context, sess *session.Session) string {
	if sess == nil {
		return ""
	}
	mode, _, err := s.PermissionMode(ctx, sess.ID)
	if err != nil || mode != permissions.ModeAuto {
		return ""
	}
	rules := s.AutoModeRules(ctx, sess)
	var deny []string
	if rs, _, err := s.perms.RuleSetFor(ctx, s.db.SQL(), sess.ID, sess.WorkspacePath); err == nil {
		deny = autoModeDenyShown(rs.Settings)
	}
	text := ccprompt.AutoModeRules(withoutDefaults(rules.HardDeny), deny, withoutDefaults(rules.SoftDeny))
	if text == "" {
		return ""
	}
	return ccprompt.Reminder(text)
}

// withoutDefaults drops the "$defaults" entry of an auto mode list: the
// built-in rules are not quoted.
func withoutDefaults(list []string) []string {
	var out []string
	for _, e := range list {
		if strings.TrimSpace(e) != automode.DefaultsToken && strings.TrimSpace(e) != "" {
			out = append(out, e)
		}
	}
	return out
}

// autoModeDenyShown lists the settings deny rules the reminder quotes,
// as Claude Code 2.1.353 does (live, 2026-12-21):
//
//   - in the order of the sources: user, project, local, flag, managed;
//   - each rule once, written `Tool` or `Tool(pattern)`: `Bash(*)` is
//     `Bash`, and `Task(Plan)` is `Agent(Plan)`;
//   - a rule on the whole of WebSearch or WebFetch is left out
//     (classifierDenyRule), and so is a rule on a whole tool that comes
//     from the flag settings (`--settings`) or the command line
//     (`--disallowedTools`; 2.1.354, live, zsys and zdis).
func autoModeDenyShown(rules []permissions.PolicyRule) []string {
	type shown struct {
		text  string
		whole bool
		scope settings.Scope
	}
	var list []shown
	for _, r := range rules {
		if r.Effect != permissions.Deny || r.NotInEffect {
			continue
		}
		if text, whole := autoModeDenyText(r.Text); text != "" {
			list = append(list, shown{text, whole, settings.Scope(r.Scope)})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return denyScopeRank(list[i].scope) < denyScopeRank(list[j].scope) })
	seen := map[string]bool{}
	kept := list[:0]
	for _, e := range list {
		if seen[e.text] {
			continue
		}
		seen[e.text] = true
		if e.whole && (!classifierDenyRule(e.text) || !fromSettingsFile(e.scope)) {
			continue
		}
		kept = append(kept, e)
	}
	list = kept
	out := make([]string, 0, len(list))
	for _, e := range list {
		out = append(out, e.text)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// fromSettingsFile reports a scope that is a settings file of the user,
// the project or the organization.
func fromSettingsFile(sc settings.Scope) bool {
	switch sc {
	case settings.ScopeUser, settings.ScopeProject, settings.ScopeLocal, settings.ScopeManaged:
		return true
	}
	return false
}

// denyScopeRank orders the settings sources as Claude Code lists them.
func denyScopeRank(sc settings.Scope) int {
	switch sc {
	case settings.ScopeUser:
		return 0
	case settings.ScopeProject:
		return 1
	case settings.ScopeLocal:
		return 2
	case settings.ScopeFlag, settings.ScopeProfile:
		return 3
	case settings.ScopeManaged:
		return 4
	}
	return 5
}

// autoModeDenyText writes a deny rule as the reminder shows it; whole
// reports a rule on a whole tool.
func autoModeDenyText(rule string) (text string, whole bool) {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return "", false
	}
	tool, pattern := rule, ""
	if i := strings.Index(rule, "("); i > 0 && strings.HasSuffix(rule, ")") {
		tool, pattern = rule[:i], rule[i+1:len(rule)-1]
	}
	if tool == "Task" {
		tool = "Agent" // the tool's earlier name
	}
	if pattern == "" || pattern == "*" {
		return tool, true
	}
	return tool + "(" + pattern + ")", false
}

// autoModeRulesAttachment opens a starting prompt's user message with
// the auto mode rules reminder when the session's model has not been
// shown the current lists (see the notes at the top of this file). The
// block ends in a newline when the prompt's text follows it directly,
// as in Claude Code's requests.
func (s *Services) autoModeRulesAttachment(ctx context.Context, sess *session.Session, tr *turn.Turn, read *mentionRead) *mentionRead {
	if sess == nil || tr == nil {
		return read
	}
	block := s.autoModeRulesText(ctx, sess)
	if block == "" || block == s.autoModeRulesSent(ctx, sess.ID) {
		return read
	}
	if read == nil {
		read = &mentionRead{}
	}
	if len(read.lead) == 0 && len(read.texts) == 0 && len(read.images) == 0 {
		block += "\n"
	}
	read.lead = append([]string{block}, read.lead...)
	return read
}

// autoModeRulesSent returns the rules reminder the session's
// conversation holds: the newest one that no rewind took away and no
// later compaction summarized ("" when there is none).
func (s *Services) autoModeRulesSent(ctx context.Context, sessionID string) string {
	db := s.db.SQL()
	var seq int64
	var raw string
	err := db.QueryRowContext(ctx, `SELECT seq, content FROM conversation_items
		WHERE session_id = ? AND type = ? AND rewound_at IS NULL AND instr(content, ?) > 0
		ORDER BY seq DESC LIMIT 1`, sessionID, string(conversation.UserMessage), ccprompt.AutoModeRulesHeading).Scan(&seq, &raw)
	if err != nil {
		return ""
	}
	if autoModeRulesCovered(ctx, db, sessionID, seq) {
		return ""
	}
	var c struct {
		Lead []string `json:"lead_reminders"`
	}
	if json.Unmarshal([]byte(raw), &c) != nil {
		return ""
	}
	for _, l := range c.Lead {
		if strings.HasPrefix(l, ccprompt.AutoModeRulesOpen) {
			return strings.TrimSuffix(l, "\n")
		}
	}
	return ""
}

// autoModeRulesCovered reports whether a later compaction summarized
// the part of the conversation that holds the item at seq.
func autoModeRulesCovered(ctx context.Context, db *sql.DB, sessionID string, seq int64) bool {
	var over int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversation_items
		WHERE session_id = ?1 AND type = ?3 AND rewound_at IS NULL AND seq > ?2
		  AND COALESCE(json_extract(content, '$.from_seq'), 0) <= ?2 AND json_extract(content, '$.through_seq') >= ?2`,
		sessionID, seq, string(conversation.Compaction)).Scan(&over)
	return err != nil || over > 0
}
