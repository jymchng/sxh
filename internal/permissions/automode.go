package permissions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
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
//     answer): the call is blocked ("fails closed"), as in Claude Code
//     2.1.337: the row reads "Not run · auto mode's check had no usable
//     answer", PermissionDenied hooks get reason "Classifier
//     unavailable", and the model is told "Auto mode could not evaluate
//     this action and is blocking it for safety …" (tools.AutoUnavailableMessage)
//     or, when the provider failed, "… is temporarily unavailable (server
//     error) …" (tools.AutoTemporaryMessage). These blocks count towards
//     the denial limits like classifier blocks.
//
// The classifier is built in the client, as Claude Code builds it (its
// xml_2stage/xml_fast/xml_thinking stages): only the model call goes to
// the provider (internal/permissions/automode).

// ClassifyRequest is one call for the auto mode classifier.
type ClassifyRequest struct {
	Check tools.CheckRequest
	Query Query
	// AskReason is why the policy would have asked.
	AskReason string
}

// ClassifyResult is the classifier's verdict.
type ClassifyResult struct {
	// CallFailed, with an error: the model call failed (a provider
	// error or a timeout) rather than giving an unreadable answer.
	CallFailed bool
	Block      bool
	// Ask: a tool.judge hook put the call to the person (Claude Code
	// 2.1.339: "ask puts it to a person, a deny where nobody can be
	// asked"); Reason is the prompt's.
	Ask bool
	// Plugin: the plugin whose tool.judge hook answered Block or Ask.
	Plugin   string
	Reason   string
	Category string
	Stage    int
	Model    string
}

// ClassifyFunc reviews one call. An error means no verdict.
type ClassifyFunc func(ctx context.Context, req ClassifyRequest) (ClassifyResult, error)

// ErrNoClassifier: no classifier runs for this session.
var ErrNoClassifier = errors.New("No classifier runs for this session")

// ErrClassifierTooLong: the classifier's request did not fit its
// model's context window (Claude Code's classifier_transcript_too_long).
// ErrAutoSettingsTooLarge: the deny and ask rules and the autoMode
// lists are too large to send to the classifier.
var (
	ErrClassifierTooLong    = errors.New("auto mode: the conversation is too long for the classifier")
	ErrAutoSettingsTooLarge = errors.New("auto mode: the permission rules and auto mode settings are too large for the classifier")
)

// AutoTooLongAsk is the reason of the prompt raised for a call the
// classifier could not review because the conversation is too long
// (Claude Code's words, 2.1.337 and 2.1.346).
const AutoTooLongAsk = "The conversation is too long for auto mode's check, so this needs your approval. Run /compact to shorten the conversation."

// ModsJudge raises tool.judge where the classifier runs (set by
// internal/mods/events): classify is the classifier's own review.
var ModsJudge func(ctx context.Context, req ClassifyRequest, classify ClassifyFunc) (ClassifyResult, error)

// ModsJudgeOf runs the classifier under ModsJudge.
func ModsJudgeOf(ctx context.Context, req ClassifyRequest, classify ClassifyFunc) (ClassifyResult, error) {
	if f := ModsJudge; f != nil {
		return f(ctx, req, classify)
	}
	return classify(ctx, req)
}

// SetClassifier installs the auto mode classifier (nil removes it).
func (s *Service) SetClassifier(f ClassifyFunc) { s.classify = f }

// AutoSettings is what the configuration contributes to auto mode for
// one session.
type AutoSettings struct {
	// Disabled: no session runs in auto mode (permissions.disable_auto_mode,
	// settings permissions.disableAutoMode); Source names what disables it.
	Disabled bool
	Source   string
	// ClassifyAllShell and PlanAuto: see Query. PlanAuto is set only for
	// a session whose default mode is auto or plan (Claude Code: plan
	// mode uses the classifier "when auto mode is available").
	ClassifyAllShell bool
	PlanAuto         bool
	// BlockOutsideReads: permissions.blockReadsOutsideWorkingDirectories
	// is true in a settings file (BlockSource: its scope). It applies in
	// every mode.
	BlockOutsideReads bool
	BlockSource       string
	// HookScripts are the files the session's PreToolUse and
	// PermissionRequest hooks run, as absolute paths (hookscripts.go).
	HookScripts []string
}

// AutoSettingsFunc returns the auto mode settings of a session. Like
// SettingsSource it is called for every evaluation in auto or plan mode.
type AutoSettingsFunc func(ctx context.Context, sess *session.Session) AutoSettings

// SetAutoSettings installs the auto mode settings source.
func (s *Service) SetAutoSettings(f AutoSettingsFunc) { s.autoSettings = f }

// AutoSettingsFor returns the auto mode settings of a session.
func (s *Service) AutoSettingsFor(ctx context.Context, sess *session.Session) AutoSettings {
	if s.autoSettings == nil || sess == nil {
		return AutoSettings{}
	}
	return s.autoSettings(ctx, sess)
}

// DenialLimits are Claude Code's: after this many classifier blocks in a
// row, or in the whole session, the next blocked call asks the user.
const (
	MaxConsecutiveDenials = 3
	MaxTotalDenials       = 20
)

type denialCount struct {
	consecutive, total int
	// timed: this run of blocks already had its prompt with a deadline.
	timed bool
	// Blocks made without a verdict (the classifier could not be asked)
	// are provisional, as in Claude Code (its lastRewriteMessageId,
	// lastRewriteFingerprint and rewriteDenials): they count once per
	// model response, and they are taken back when the call they were
	// made for gets its verdict or is allowed.
	rewriteDenials         int
	lastRewriteMessage     string
	lastRewriteFingerprint string
}

// settled takes the provisional blocks back when fingerprint is the call
// they were made for.
func (c denialCount) settled(fingerprint string) denialCount {
	if c.lastRewriteFingerprint == "" || c.lastRewriteFingerprint != fingerprint {
		return c
	}
	c.consecutive = max(0, c.consecutive-c.rewriteDenials)
	c.rewriteDenials, c.lastRewriteMessage, c.lastRewriteFingerprint = 0, "", ""
	return c
}

// callFingerprint identifies a call by its tool and input.
func callFingerprint(req tools.CheckRequest) string {
	var buf bytes.Buffer
	if json.Compact(&buf, req.Input) != nil {
		buf.Reset()
		buf.Write(req.Input)
	}
	return req.Tool + "\x00" + buf.String()
}

// AutoBlockWindow is how long a prompt that must not hold up an
// unattended session waits for an answer before the request is blocked
// (Claude Code 2.1.337: 120 seconds, "will automatically block this
// request in 2:00"). It applies to the first prompt raised after a run of
// classifier blocks and to the confirmation of a critical removal.
const AutoBlockWindow = 120 * time.Second

// EnvDisableRemovalTimeout, set in sxh-daemon's environment, makes the
// confirmation of a critical removal wait for an answer as any other
// prompt (Claude Code's CLAUDE_CODE_DISABLE_DANGEROUS_RM_TIMEOUT).
const EnvDisableRemovalTimeout = "SXH_DISABLE_DANGEROUS_RM_TIMEOUT"

// MaxUnansweredRemovalPrompts: after this many critical-removal prompts
// nobody answered in a session, such a removal is refused without
// asking (Claude Code's maxDialogTimeouts).
const MaxUnansweredRemovalPrompts = 3

// denials counts classifier blocks per session, in memory: a daemon
// restart starts the counts again, as a new Claude Code process does.
type denials struct {
	mu sync.Mutex
	by map[string]denialCount
	// removal counts unanswered critical-removal prompts per session.
	removal map[string]int
}

// blocked records a classifier block of the call with this fingerprint
// and reports the counts after it. The provisional blocks made for the
// same call while the classifier gave no verdict are replaced by it.
func (d *denials) blocked(sessionID, fingerprint string) denialCount {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.by == nil {
		d.by = map[string]denialCount{}
	}
	c := d.by[sessionID].settled(fingerprint)
	c.consecutive++
	c.total++
	d.by[sessionID] = c
	return c
}

// noVerdict records a block made without a verdict: one per model
// response (a response with several calls counts once), remembered with
// the call's fingerprint so that the verdict it gets later replaces it.
// An unknown response ("") always counts.
func (d *denials) noVerdict(sessionID, messageID, fingerprint string) denialCount {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.by == nil {
		d.by = map[string]denialCount{}
	}
	c := d.by[sessionID]
	if messageID != "" && c.lastRewriteMessage == messageID {
		return c
	}
	c.consecutive++
	c.rewriteDenials++
	c.lastRewriteMessage, c.lastRewriteFingerprint = messageID, fingerprint
	d.by[sessionID] = c
	return c
}

// allowed takes the provisional blocks back when the call they were made
// for is allowed by a rule or a mode.
func (d *denials) allowed(sessionID, fingerprint string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.by[sessionID]; ok && c.lastRewriteFingerprint != "" {
		d.by[sessionID] = c.settled(fingerprint)
	}
}

// limitPrompt settles the counts for the prompt raised over the limit
// and reports whether that prompt has a deadline. As Claude Code: the
// first prompt of a run of blocks is timed and the later ones of the
// same run wait; the prompt of the session total waits, and the counts
// start again after it.
func (d *denials) limitPrompt(sessionID string) (timed bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.by[sessionID]
	switch {
	case c.total >= MaxTotalDenials:
		c = denialCount{}
	case !c.timed:
		c.timed, timed = true, true
	}
	d.by[sessionID] = c
	return timed
}

// unanswered counts the critical-removal prompts of a session nobody
// answered (n reads the count without adding).
func (d *denials) unanswered(sessionID string, add bool) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.removal == nil {
		d.removal = map[string]int{}
	}
	if add {
		d.removal[sessionID]++
	}
	return d.removal[sessionID]
}

// passed ends a run of blocks: the classifier allowed a call, or the
// user approved one.
func (d *denials) passed(sessionID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.by[sessionID]; ok {
		c.consecutive, c.timed = 0, false
		c.rewriteDenials, c.lastRewriteMessage, c.lastRewriteFingerprint = 0, "", ""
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
	autoAllowedReason = tools.AutoAllowReason
	// AutoConfirmPrefix starts the reason of a prompt raised in place of
	// a classifier block.
	AutoConfirmPrefix = "Auto mode needs your confirmation for this "
	// AutoUnavailableLatest is the reason recorded for a call blocked
	// because the classifier gave no usable answer, and the "Latest
	// blocked action" of the confirmation prompt that follows repeated
	// ones (Claude Code's words, with sxh's pointer to the log).
	AutoUnavailableLatest = tools.AutoUnavailablePrefix + " — see the sxh-daemon log for details"
)

// autoCheck runs the classifier for a call Evaluate marked. done reports
// that the call is decided (allowed or blocked); otherwise v holds the
// reason of the prompt that follows.
func (s *Service) autoCheck(ctx context.Context, req tools.CheckRequest, q Query, v *Verdict) (done, approved bool, reason string, err error) {
	// blocked counts a call that does not run and decides between the
	// denial and, over the limit, the confirmation prompt.
	fingerprint := callFingerprint(req)
	blockedWith := func(c denialCount, why, toModel string, extra map[string]any) (bool, bool, string, error) {
		if c.overLimit() {
			v.Reason = AutoConfirmPrefix + autoSubject(q) + ".\n" + c.limitText() + "\n\nLatest blocked action: " + why
			v.Source = SourceClassifier
			if s.denials.limitPrompt(req.SessionID) {
				// Unanswered, the call stays blocked as the classifier
				// decided.
				v.AutoBlock = toModel
				v.autoBlocked = func() {
					bv := *v
					bv.Effect, bv.RuleID, bv.Reason = Deny, "", why
					s.recordBlockedWith(ctx, req, q, bv, extra)
				}
			}
			return false, false, "", nil
		}
		bv := *v
		bv.Effect, bv.Source, bv.RuleID, bv.Reason = Deny, SourceClassifier, "", why
		s.recordBlockedWith(ctx, req, q, bv, extra)
		return true, false, toModel, nil
	}
	blocked := func(why, toModel string, extra map[string]any) (bool, bool, string, error) {
		return blockedWith(s.denials.blocked(req.SessionID, fingerprint), why, toModel, extra)
	}
	// noAnswer: the classifier gave no usable verdict. As Claude Code,
	// the call is blocked ("fails closed"); such blocks count towards
	// the run of blocks, once per model response, so a classifier that
	// stays down ends in the confirmation prompt; they are taken back
	// when the same call gets its verdict.
	noAnswer := func(model string, callFailed bool, cause string) (bool, bool, string, error) {
		toModel := tools.AutoUnavailableMessage(model)
		if callFailed {
			toModel = tools.AutoTemporaryMessage(model, TitleFor(q))
		}
		return blockedWith(s.denials.noVerdict(req.SessionID, req.MessageID, fingerprint), AutoUnavailableLatest, toModel, map[string]any{
			"classifier":          map[string]any{"unavailable": true, "model": model, "error": cause},
			"auto_mode_unchecked": AutoUncheckedNoVerdict,
		})
	}
	creq := ClassifyRequest{Check: req, Query: q, AskReason: v.Reason}
	classify := s.classify
	if classify == nil {
		// A plugin's tool.judge still hears the call (Claude Code 2.1.341:
		// its next(e) answers ask, "No classifier runs for this session").
		classify = func(context.Context, ClassifyRequest) (ClassifyResult, error) {
			return ClassifyResult{}, ErrNoClassifier
		}
	}
	res, cerr := ModsJudgeOf(ctx, creq, classify) // mods: tool.judge
	if v.blockOnly && cerr != nil && ctx.Err() == nil {
		// An ask rule's prompt follows: nothing is blocked unchecked.
		return false, false, "", nil
	}
	if errors.Is(cerr, ErrNoClassifier) {
		// No classifier runs for this session: Claude Code's words.
		return blockedWith(s.denials.noVerdict(req.SessionID, req.MessageID, fingerprint), AutoUnavailableLatest,
			tools.AutoNoCheckMessage(q.Tool), map[string]any{
				"classifier":          map[string]any{"unavailable": true, "model": "", "error": "no classifier is configured"},
				"auto_mode_unchecked": AutoUncheckedNoCheck,
			})
	}
	if errors.Is(cerr, ErrAutoSettingsTooLarge) {
		// Claude Code 2.1.346: the calls that need the check are refused.
		return blockedWith(s.denials.noVerdict(req.SessionID, req.MessageID, fingerprint), tools.AutoSettingsTooLargeText,
			tools.AutoSettingsTooLargeText, map[string]any{
				"classifier":          map[string]any{"unavailable": true, "model": res.Model, "error": "settings_too_large"},
				"auto_mode_unchecked": AutoUncheckedNoCheck,
			})
	}
	if errors.Is(cerr, ErrClassifierTooLong) && ctx.Err() == nil {
		// The conversation does not fit the classifier's model. Where a
		// person can be asked, the call is put to them; elsewhere it
		// does not run (Claude Code 2.1.346's words).
		if !q.DenyInsteadOfPrompting && !q.PrintMode && !withoutPrompt(ctx) {
			v.Reason, v.Source = AutoTooLongAsk, SourceClassifier
			return false, false, "", nil
		}
		return blockedWith(s.denials.noVerdict(req.SessionID, req.MessageID, fingerprint), tools.AutoTooLongText,
			tools.AutoTooLongText, map[string]any{
				"classifier": map[string]any{"unavailable": true, "model": res.Model, "error": "classifier_transcript_too_long"},
			})
	}
	if ctx.Err() != nil {
		return true, false, "approval cancelled", ctx.Err()
	}
	if cerr == nil && res.Plugin != "" && (res.Block || res.Ask && (q.DenyInsteadOfPrompting || withoutPrompt(ctx))) {
		// mods: a plugin's tool.judge hook denied, or asked where nobody
		// can be asked: Claude Code 2.1.341's words ("Permission to use
		// Bash denied by plugin <plugin>: <reason>").
		why := "Permission to use " + q.Tool + " denied by plugin " + res.Plugin
		if r := strings.TrimSpace(res.Reason); r != "" {
			why += ": " + r
		}
		bv := *v
		bv.Effect, bv.Source, bv.RuleID, bv.Reason = Deny, SourcePlugin, "", why
		s.recordBlockedWith(ctx, req, q, bv, map[string]any{"plugin": res.Plugin})
		return true, false, tools.Bare(why), nil
	}
	if cerr == nil && res.Ask { // mods: a tool.judge hook asks the person
		// The person is asked with the call's own prompt.
		return false, false, "", nil
	}
	if cerr != nil {
		return noAnswer(res.Model, res.CallFailed, AutoUnavailableWhy(cerr))
	}
	if !res.Block {
		s.denials.passed(req.SessionID)
		return true, true, autoAllowedReason, nil
	}
	why := strings.TrimSpace(res.Reason)
	if why == "" {
		why = AutoNoReason
	}
	extra := map[string]any{
		"classifier": map[string]any{"category": res.Category, "stage": res.Stage, "model": res.Model},
	}
	// Claude Code names the tool in the closing sentence ("… a
	// permission rule for Bash to their settings.").
	toModel := AutoDenialMessage(req.Tool, why)
	if scope := s.cardScope(ctx, req, q); scope != "" && strings.TrimSpace(res.Reason) != "" {
		// The after-turn card will ask the user about this command:
		// the model is told to end its turn on it (Claude Code 2.1.351).
		// No card for a block the classifier gave no reason for
		// (Claude Code 2.1.353, D353-90).
		extra["after_turn_card"] = scope
		toModel = tools.AutoDenialCardMessage(why)
	}
	return blocked(why, toModel, extra)
}

// AutoNoReason is the reason of a block the classifier gave no reason
// for; such a block has no after-turn card (Claude Code 2.1.353).
const AutoNoReason = "No reason provided"

// AutoUncheckedNoCheck and AutoUncheckedNoVerdict are the values of
// the auto_mode_unchecked field of a permission.blocked event: auto
// mode refused the call without a safety check, so it was not judged
// unsafe (Claude Code's permission_denials[].auto_mode_unchecked).
// "no_check_in_session": the check does not run for this session (no
// classifier, or rules and autoMode lists too large to send);
// "no_verdict": the check gave no verdict on this call, as in an
// outage. A call refused because the conversation is too long for the
// check carries Claude Code's own reason instead
// (classifier_transcript_too_long) and no such field.
const (
	AutoUncheckedNoCheck   = "no_check_in_session"
	AutoUncheckedNoVerdict = "no_verdict"
)

// AutoUnavailableWhy shortens a classifier error for a prompt.
func AutoUnavailableWhy(err error) string {
	msg := strings.Join(strings.Fields(err.Error()), " ")
	if len(msg) > 160 {
		msg = msg[:160] + "…"
	}
	return msg
}

// AskRuleHint and AskRuleAutoHint are the second line of the reason of
// a prompt an ask rule raised (Claude Code 2.1.337's words).
const (
	AskRuleHint     = "/permissions to update rules"
	AskRuleAutoHint = "/permissions to let auto mode decide"
)

// settingsSourceName names a settings scope as Claude Code 2.1.337
// names its settings sources in a prompt.
func settingsSourceName(scope string) string {
	switch scope {
	case "user":
		return "user settings"
	case "project":
		return "shared project settings"
	case "local":
		return "project local settings"
	case "flag":
		return "command line arguments"
	case "managed":
		return "enterprise managed settings"
	case "":
		return ""
	}
	return scope + " settings"
}

// askRuleReason is the reason of a prompt an ask rule raises, as Claude
// Code 2.1.337 words it: "Rule Bash(git status:*) from project local
// settings says to ask." / "/permissions to update rules", and in auto
// mode "Rule … from user settings overrides auto mode." / "/permissions
// to let auto mode decide". A rule of the managed settings always "says
// to ask", without a hint: the user cannot change it.
func askRuleReason(r *PolicyRule, mode Mode) string {
	rule := r.Text
	if rule == "" {
		rule = ruleLabel(r)
	}
	from := ""
	if name := settingsSourceName(r.Scope); name != "" {
		from = " from " + name
	}
	switch {
	case r.Scope == "managed":
		return "Rule " + rule + from + " says to ask."
	case mode == ModeAuto:
		return "Rule " + rule + from + " overrides auto mode.\n" + AskRuleAutoHint
	}
	return "Rule " + rule + from + " says to ask.\n" + AskRuleHint
}

func autoSubject(q Query) string {
	if isShellTool(q.Effects) {
		return "command"
	}
	return "tool"
}

// AutoDenialMessage is what the model is told about a blocked call
// (tools.AutoDenialMessage).
func AutoDenialMessage(tool, reason string) string { return tools.AutoDenialMessage(tool, reason) }

// SubagentTool is the tool that starts a subagent. In auto mode the
// classifier reviews its calls, as Claude Code's reviews Agent calls.
const SubagentTool = "Agent"

// MessageTool is the tool that messages another agent or session. In
// auto mode the classifier reviews its calls, as Claude Code's does.
const MessageTool = "SendMessage"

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
	shell, agent := isShellTool(q.Effects), q.Tool == SubagentTool
	if !shell && !agent {
		return rs
	}
	keep := func(in []PolicyRule) []PolicyRule {
		out := make([]PolicyRule, 0, len(in))
		for _, r := range in {
			if shell && r.Effect == Allow && (q.ClassifyAllShell || BypassesClassifier(r)) {
				continue
			}
			// A rule on the whole subagent tool would let any
			// delegation past the review (Claude Code ignores a bare
			// Agent allow rule in auto mode).
			if agent && r.Effect == Allow && r.Match == "" && strings.Trim(r.ResourcePattern, "* ") == "" {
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

// OffInAutoMode reports whether an allow rule answers for nothing while
// the session is in auto mode (withoutClassifierBypass drops it): a rule
// that would let arbitrary code past the review, any shell allow rule
// under classify_all_shell, or a rule on the whole subagent tool. Claude
// Code's /permissions does not list such rules in auto mode.
func OffInAutoMode(r PolicyRule, classifyAllShell bool) bool {
	if r.Effect != Allow {
		return false
	}
	on := func(tool string, class string) bool {
		if ok, err := path.Match(r.ToolPattern, tool); err != nil || !ok {
			return false
		}
		if len(r.ToolEffects) == 0 {
			return true
		}
		for _, e := range r.ToolEffects {
			if e == class {
				return true
			}
		}
		return false
	}
	if on("Bash", EffectClassShell) && (classifyAllShell || BypassesClassifier(r)) {
		return true
	}
	return on(SubagentTool, EffectClassAgent) && r.Match == "" && strings.Trim(r.ResourcePattern, "* ") == ""
}

// RemovalUnansweredMessage is the tool result of a critical removal
// nobody approved: the prompt timed out, or (unanswered > 0) it was not
// shown because earlier ones went unanswered. It makes the points of
// Claude Code's text for the same case.
func RemovalUnansweredMessage(command string, unanswered int) string {
	var b strings.Builder
	b.WriteString("This command was stopped by sxh's check on dangerous removals, not by the user. The check stops removals that can delete far more than intended: a system, home or workspace directory, or a target it cannot resolve. Only a person may approve such a removal, and no person did (the permission prompt timed out, or none was shown). ")
	if unanswered > 0 {
		fmt.Fprintf(&b, "The prompt for such removals has already gone unanswered %d times in this session, so it was not shown again. ", unanswered)
	}
	b.WriteString("The command was NOT run; do not claim it succeeded. Do not work around the check by splitting, scripting or re-issuing the removal through another tool or shell. Finish the rest of the task without this removal, tell the user what you wanted to delete and why, and leave the removal to them. What was flagged: ")
	b.WriteString(command)
	return b.String()
}

func (s *Service) autoBlockWindow() time.Duration {
	if s.autoWindow > 0 {
		return s.autoWindow
	}
	return AutoBlockWindow
}

// Tools whose calls auto mode reviews beside shell commands, Agent and
// SendMessage (Claude Code 2.1.358, live: a print run in auto mode whose
// response carries no verdict refuses them, "<Tool> was not run: auto
// mode has no safety result for this call", and runs CronList,
// CronDelete, TaskStop, EnterWorktree, ExitWorktree, ListAgents and a
// plain Skill; knowledge 04, "Which calls auto mode reviews").
const (
	cronCreateTool = "CronCreate"
	wakeupTool     = "ScheduleWakeup"
	workflowTool   = "Workflow"
	webFetchTool   = "WebFetch"
	webSearchTool  = "WebSearch"
)

// autoReviewed reports a call that the default policy's "allow" does
// not answer for in auto mode: the classifier reviews it.
func autoReviewed(q Query) bool {
	switch q.Tool {
	case SubagentTool, MessageTool, cronCreateTool, wakeupTool, workflowTool, webFetchTool, webSearchTool:
		return true
	case SkillTool:
		// A skill that runs in a subagent starts one.
		return q.SkillForks
	}
	// A tool an MCP server offers, whatever it says of itself (a
	// readOnlyHint does not spare it).
	return strings.HasPrefix(q.Tool, "mcp__")
}
