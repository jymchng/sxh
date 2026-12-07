package permissions

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/tools"
)

// Auto mode (ModeAuto): the policy side. The classifier itself is the
// automode package; the application layer installs it with SetClassifier.
//
// Evaluate marks the calls the classifier answers (Verdict.Classify);
// Service.Check runs the classifier for them:
//
//   - allowed: the call runs, no prompt, no event;
//   - blocked: the call is denied, a permission.blocked event with source
//     "classifier" records the reason, and the model is told why;
//   - after DenialLimits (3 blocks in a row or 20 in the session) the
//     next blocked call asks the user instead of being denied, with the
//     classifier's reason;
//   - no verdict (no classifier, the model call failed, an unreadable
//     answer): the call asks the user, as it would in default mode.
//     Claude Code denies here ("fail closed") and tells the model to
//     retry; asking is as safe and does not stall an attended session.

// ClassifyRequest is one call for the auto mode classifier.
type ClassifyRequest struct {
	Check tools.CheckRequest
	Query Query
	// AskReason is why the policy would have asked.
	AskReason string
}

// ClassifyResult is the classifier's verdict.
type ClassifyResult struct {
	Block    bool
	Reason   string
	Category string
	Stage    int
	Model    string
}

// ClassifyFunc reviews one call. An error means no verdict.
type ClassifyFunc func(ctx context.Context, req ClassifyRequest) (ClassifyResult, error)

// SetClassifier installs the auto mode classifier (nil removes it).
func (s *Service) SetClassifier(f ClassifyFunc) { s.classify = f }

// AutoSettings is what the configuration contributes to auto mode for
// one session.
type AutoSettings struct {
	// Disabled: no session runs in auto mode (permissions.disable_auto_mode,
	// settings permissions.disableAutoMode); Source names what disables it.
	Disabled bool
	Source   string
	// ClassifyAllShell and PlanAuto: see Query.
	ClassifyAllShell bool
	PlanAuto         bool
}

// AutoSettingsFunc returns the auto mode settings of a session's
// workspace. Like SettingsSource it is called for every evaluation.
type AutoSettingsFunc func(ctx context.Context, sessionID, workspacePath string) AutoSettings

// SetAutoSettings installs the auto mode settings source.
func (s *Service) SetAutoSettings(f AutoSettingsFunc) { s.autoSettings = f }

// AutoSettingsFor returns the auto mode settings of a session.
func (s *Service) AutoSettingsFor(ctx context.Context, sessionID, workspacePath string) AutoSettings {
	if s.autoSettings == nil {
		return AutoSettings{}
	}
	return s.autoSettings(ctx, sessionID, workspacePath)
}

// DenialLimits are Claude Code's: after this many classifier blocks in a
// row, or in the whole session, the next blocked call asks the user.
const (
	MaxConsecutiveDenials = 3
	MaxTotalDenials       = 20
)

type denialCount struct{ consecutive, total int }

// denials counts classifier blocks per session, in memory: a daemon
// restart starts the counts again, as a new Claude Code process does.
type denials struct {
	mu sync.Mutex
	by map[string]denialCount
}

// blocked records a block and reports the counts after it.
func (d *denials) blocked(sessionID string) denialCount {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.by == nil {
		d.by = map[string]denialCount{}
	}
	c := d.by[sessionID]
	c.consecutive++
	c.total++
	d.by[sessionID] = c
	return c
}

// passed ends a run of blocks: the classifier allowed a call, or the
// user approved one.
func (d *denials) passed(sessionID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.by[sessionID]; ok {
		c.consecutive = 0
		d.by[sessionID] = c
	}
}

func (c denialCount) overLimit() bool {
	return c.consecutive >= MaxConsecutiveDenials || c.total >= MaxTotalDenials
}

// limitText is the first line of the fallback prompt's reason (Claude
// Code's words).
func (c denialCount) limitText() string {
	if c.total >= MaxTotalDenials {
		return fmt.Sprintf("%d actions were blocked this session. Please review the transcript before continuing.", c.total)
	}
	return fmt.Sprintf("%d consecutive actions were blocked. Please review the transcript before continuing.", c.consecutive)
}

// Texts of auto mode. The prompt reasons are Claude Code 2.1.337's words
// (docs/cc-parity/permission-modes.md).
const (
	autoAllowedReason = "auto mode: allowed by the classifier"
	// AutoConfirmPrefix starts the reason of a prompt raised in place of
	// a classifier block.
	AutoConfirmPrefix = "Auto mode needs your confirmation for this "
	// AutoUnavailablePrefix starts the reason of a prompt raised because
	// the classifier gave no verdict.
	AutoUnavailablePrefix = "Auto mode could not check this action"
)

// autoCheck runs the classifier for a call Evaluate marked. done reports
// that the call is decided (allowed or blocked); otherwise v holds the
// reason of the prompt that follows.
func (s *Service) autoCheck(ctx context.Context, req tools.CheckRequest, q Query, v *Verdict) (done, approved bool, reason string, err error) {
	unavailable := func(why string) {
		v.Reason = AutoUnavailablePrefix + " (" + why + "), so it asks you instead.\n" + v.Reason
		v.Source = SourceClassifier
	}
	if s.classify == nil {
		unavailable("no classifier is configured")
		return false, false, "", nil
	}
	res, cerr := s.classify(ctx, ClassifyRequest{Check: req, Query: q, AskReason: v.Reason})
	if ctx.Err() != nil {
		return true, false, "approval cancelled", ctx.Err()
	}
	if cerr != nil {
		unavailable(AutoUnavailableWhy(cerr))
		return false, false, "", nil
	}
	if !res.Block {
		s.denials.passed(req.SessionID)
		return true, true, autoAllowedReason, nil
	}
	why := strings.TrimSpace(res.Reason)
	if why == "" {
		why = "No reason provided"
	}
	if c := s.denials.blocked(req.SessionID); c.overLimit() {
		v.Reason = AutoConfirmPrefix + autoSubject(q) + ".\n" + c.limitText() + "\n\nLatest blocked action: " + why
		v.Source = SourceClassifier
		return false, false, "", nil
	}
	bv := *v
	bv.Effect, bv.Source, bv.RuleID, bv.Reason = Deny, SourceClassifier, "", why
	s.recordBlockedWith(ctx, req, q, bv, map[string]any{
		"classifier": map[string]any{"category": res.Category, "stage": res.Stage, "model": res.Model},
	})
	return true, false, AutoDenialMessage(TitleFor(q), why), nil
}

// AutoUnavailableWhy shortens a classifier error for a prompt.
func AutoUnavailableWhy(err error) string {
	msg := strings.Join(strings.Fields(err.Error()), " ")
	if len(msg) > 160 {
		msg = msg[:160] + "…"
	}
	return msg
}

// autoOverrideReason is the reason of a prompt an ask rule raises in
// auto mode (Claude Code: "Rule Bash(git status:*) from user settings
// overrides auto mode. /permissions to let auto mode decide").
func autoOverrideReason(r *PolicyRule) string {
	rule := r.Text
	if rule == "" {
		rule = ruleLabel(r)
	}
	from := ""
	if r.Scope != "" {
		from = " from " + r.Scope + " settings"
	}
	return "Rule " + rule + from + " overrides auto mode.\n/permissions to let auto mode decide"
}

func autoSubject(q Query) string {
	if isShellTool(q.Effects) {
		return "command"
	}
	return "tool"
}

// AutoDenialMessage is what the model is told about a blocked call. It
// follows Claude Code's denial text: the reason, what to do next, and
// that working around the block is not acceptable.
func AutoDenialMessage(tool, reason string) string {
	return tools.AutoDenialPrefix + " Reason: " + strings.TrimRight(reason, ". ") + ". " +
		"If you have other tasks that do not depend on this action, continue with those. " +
		"You may try to reach the goal with another tool that would naturally be used for it, but do not work around this denial in ways that defeat its intent, for example by hiding the same action in a script or a test. " +
		"If this action is essential to the user's request, first try a safer way. Finish as much of the rest of the task as you can, then stop and tell the user what you were trying to do and why you need this permission, and let the user decide. " +
		"To allow this kind of action in the future, the user can add a permission rule for " + tool + "."
}

// interpreters are the commands whose wildcard allow rules auto mode
// ignores: such a rule would let arbitrary code past the classifier
// (Claude Code's list of classifier-bypassing Bash allow rules).
var interpreters = []string{
	"python", "python3", "python2", "node", "deno", "tsx", "ruby", "perl", "php", "lua",
	"npx", "bunx", "pnpx", "npm run", "yarn run", "pnpm run", "bun run", "npm exec", "npm x",
	"pnpm exec", "pnpm dlx", "yarn exec", "yarn dlx", "bun exec", "bun x", "bash", "sh", "ssh",
	"zsh", "fish", "eval", "exec", "env", "xargs", "sudo",
}

// BypassesClassifier reports whether an allow rule on a shell tool would
// let arbitrary code run without review in auto mode: a rule on the
// whole tool, or a wildcard rule on an interpreter or command runner
// ("python3 *", "npm run *", "bash:*", "pyth*", "npm *"). A rule naming
// one exact command is kept.
func BypassesClassifier(r PolicyRule) bool {
	if r.Effect != Allow || r.Match != "" {
		return false
	}
	pat := strings.TrimSpace(r.ResourcePattern)
	i := strings.IndexAny(pat, "*?")
	if pat == "" || i == 0 {
		return true // the whole tool, or any command
	}
	if i < 0 {
		return false
	}
	raw := strings.ToLower(pat[:i])
	head := strings.TrimRight(raw, " :\t")
	if head == "" {
		return true
	}
	// attached: the wildcard continues the last word ("pyth*").
	attached := raw == head
	for _, in := range interpreters {
		switch {
		case head == in, strings.HasPrefix(head, in+" "):
			return true
		case attached && strings.HasPrefix(in, head):
			return true
		case !attached && strings.HasPrefix(in, head+" "):
			return true // "npm *" covers "npm run"
		}
	}
	return false
}

// withoutClassifierBypass drops, for a shell call in auto mode, the allow
// rules that would answer for the classifier (every shell allow rule
// with ClassifyAllShell).
func withoutClassifierBypass(rs RuleSet, q Query) RuleSet {
	if !isShellTool(q.Effects) {
		return rs
	}
	keep := func(in []PolicyRule) []PolicyRule {
		out := make([]PolicyRule, 0, len(in))
		for _, r := range in {
			if r.Effect == Allow && (q.ClassifyAllShell || BypassesClassifier(r)) {
				continue
			}
			out = append(out, r)
		}
		return out
	}
	rs.Session, rs.Workspace, rs.Settings, rs.Config = keep(rs.Session), keep(rs.Workspace), keep(rs.Settings), keep(rs.Config)
	return rs
}

// explicitAsk reports an ask rule somebody wrote for these calls: a
// grant, a settings rule, or a configuration rule that names resources.
// It prompts in auto mode too. The broad configuration rules (the shipped
// "shell, writes and network ask") and the default effect are what the
// classifier replaces.
func explicitAsk(r *PolicyRule) bool {
	if r == nil || r.Effect != Ask {
		return false
	}
	if r.Source != SourceConfig {
		return true
	}
	return r.ResourcePattern != "" && r.ResourcePattern != "*"
}
