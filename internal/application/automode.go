package application

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/permissions/automode"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools"
)

// The auto mode module wires the "auto" permission mode
// (docs/protocol/permissions.md "Auto mode", PERM-23..27): the
// classifier the permissions service asks in place of the user, its
// configuration (auto_mode, the autoMode.* settings keys), the switch
// that turns the mode off, the start mode of interactive sessions and
// the notice of a session in auto mode.

// AutoModeModuleName is the module's name.
const AutoModeModuleName = "automode"

func init() {
	RegisterModule(AutoModeModuleName, func() Module { return &AutoModeModule{} })
}

// AutoModeModule is the application side of the auto permission mode.
type AutoModeModule struct {
	s *Services
	// complete replaces the model call (tests).
	complete func(ctx context.Context, sess *session.Session, system, user string, maxTokens int) (text, model string, err error)

	// bashSimple holds, by root session and model, whether the Bash text
	// goes without bashAvoidLine (bashText).
	bashMu     sync.Mutex
	bashSimple map[string]map[string]bool
	autoSince  map[string]bool // autoAfterBypass, by session
}

func (*AutoModeModule) Name() string { return AutoModeModuleName }

func (m *AutoModeModule) Init(s *Services) error {
	m.s = s
	s.perms.SetClassifier(m.classify)
	s.perms.SetAutoSettings(m.settings)
	s.perms.SetWarningNote(m.warningNote)
	s.OnEvent(event.PermissionBlocked, m.onBlocked)
	s.OnEvent(event.SessionConfigChanged, m.onModeChanged)
	s.RegisterConfigValidator(ConfigPermissionMode, m.validateMode)
	s.AddHooks(&agent.Hooks{
		Notices:          []agent.Notice{{Kind: NoticeAutoMode, Order: autoModeNoticeOrder, Build: m.notice}},
		FinalToolFilters: []agent.ToolFilter{m.bashText},
	})
	// The instructions kept for the classifier go with the session.
	s.RegisterSessionDeleteObserver(func(_ context.Context, sess *session.Session) {
		rememberClaudeMd(sess.ID, "")
		m.bashMu.Lock()
		delete(m.bashSimple, sess.ID)
		delete(m.autoSince, sess.ID)
		m.bashMu.Unlock()
	})
	return nil
}

// onModeChanged has the calls of a session that wait at a prompt
// checked again when its permission mode changes (Claude Code 2.1.353,
// D353-33; permissions.ModeChanged).
func (m *AutoModeModule) onModeChanged(ctx context.Context, env events.Envelope) {
	if !changesPermissionMode(env.Payload) {
		return
	}
	// Only the rules are read here; a call the classifier now answers
	// is sent to it by the call's own goroutine.
	m.s.perms.ModeChanged(ctx, env.SessionID)
}

// changesPermissionMode reports a session.config_changed payload that
// changes permission_mode.
func changesPermissionMode(payload json.RawMessage) bool {
	var p struct {
		Changed map[string]json.RawMessage `json:"changed"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return false
	}
	_, ok := p.Changed[ConfigPermissionMode]
	return ok
}

// warningNote reports whether a session's model is told the warning of
// a prompt the user refused (Claude Code 2.1.352, D352-48: Opus 5.5
// and later, and Fable).
func (m *AutoModeModule) warningNote(ctx context.Context, sessionID string) bool {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return false
	}
	ms, err := m.s.modelSettings(sess)
	return err == nil && warningNoteModel(ms.Model)
}

// warningNoteModel: the models that get the note.
func warningNoteModel(model string) bool { return codereview.FiltersModel(model) }

// onBlocked tells the ancestors of a child session that the classifier
// blocked one of its calls (subagent.blocked): a client attached to the
// parent shows the notification Claude Code shows for a subagent's call.
func (m *AutoModeModule) onBlocked(ctx context.Context, env events.Envelope) {
	ag := m.s.Agents()
	if ag == nil {
		return
	}
	var p map[string]any
	if json.Unmarshal(env.Payload, &p) != nil || p["source"] != string(permissions.SourceClassifier) {
		return
	}
	p["child_session_id"] = env.SessionID
	// The after-turn card of an ancestor asks about a shell command the
	// subagent was blocked on, once the subagent has finished (Claude
	// Code 2.1.351, D349-40): the block's sequence in the child's log and
	// what the card offers go with the notification.
	p["sequence"] = env.Sequence
	delete(p, "after_turn_card")
	if scope := subagentCardScope(p); scope != "" {
		p["after_turn_card"] = scope
	}
	for _, anc := range ag.ancestors(ctx, env.SessionID) {
		m.s.events.Ephemeral(ctx, anc, event.SubagentBlocked, p)
	}
}

// subagentCardScope is what the ancestor's after-turn card offers for
// a subagent's blocked call (permission.blocked payload p): a shell
// command the classifier judged and gave a reason for. A block with no
// reason gets no card (Claude Code 2.1.353, D353-90), as in the
// session's own turn.
func subagentCardScope(p map[string]any) string {
	cmd, _ := p["resource"].(string)
	if strings.TrimSpace(cmd) == "" || !blockedShell(p) {
		return ""
	}
	if c, _ := p["classifier"].(map[string]any); c["unavailable"] == true {
		return ""
	}
	if r, _ := p["reason"].(string); strings.TrimSpace(r) == "" || r == permissions.AutoNoReason {
		return ""
	}
	return permissions.CardScopeFor(strings.TrimSpace(cmd))
}

// blockedShell reports a permission.blocked payload of a shell call.
func blockedShell(p map[string]any) bool {
	effects, _ := p["effects"].([]any)
	for _, e := range effects {
		if e == permissions.EffectClassShell {
			return true
		}
	}
	return false
}

func (*AutoModeModule) Recover(context.Context) error { return nil }
func (*AutoModeModule) Close(context.Context) error   { return nil }

func (s *Services) autoMode() *AutoModeModule {
	m, _ := s.Module(AutoModeModuleName).(*AutoModeModule)
	return m
}

// NoticeAutoMode is Claude Code's auto-mode notice (owner decision
// 2026-12-17; harness a-auto-mode-reminder): while the session is in
// auto mode, the environment system message ends, after the skills and
// before the date, with AutoModeNotice; the models without
// mid-conversation system messages get AutoModeLegacyNotice as a
// reminder instead. Leaving auto mode sends AutoModeExitNoticeFor.
const NoticeAutoMode = "auto_mode"

// AutoModeNotice is Claude Code 2.1.351's text (parity harness
// plain.tui, 2026-12-17); AutoModeNoticeFor adds the paragraph on
// approval questions and the model's Bash paragraph.
const AutoModeNotice = autoModeNoticeHead + autoModeNoticeStop

const (
	autoModeNoticeHead = "While auto mode is active:\n\n"
	autoModeNoticeStop = "Stop only the programs that you started, by their task or process id, unless the user asks you to stop another."
)

// AutoModeApprovalParagraph is the paragraph Claude Code 2.1.353 adds
// to the auto-mode notice of a session somebody watches (parity
// harness plain.tui and model/id-tui.tui, 2026-12-20; a -p session's
// notice, bash/auto.stream-json, does not have it): in both notices it
// stands before the "Stop only the programs" sentence.
const AutoModeApprovalParagraph = "If you ask the user in your message to approve an action, end with that question in a paragraph of its own, so they can see exactly what they would be approving. Name each action and its target in plain words, without links (for example: Want me to send this draft to Dana by email?). This changes how you ask, not how often."

// AutoModeNoticeFor is the auto-mode notice for model: Claude Code
// follows the "Stop only" sentence with a paragraph on working through
// Bash for some models only (ccprompt.AutoModeBashParagraph), and an
// interactive session's notice has AutoModeApprovalParagraph before it.
//
// Without the Bash tool there is no program to stop and no Bash way: a
// watched session keeps the head and the approval paragraph, a -p run
// gets no notice (2.1.354, live, zab).
//
// edits says that the session has Edit or Write: with neither, the Bash
// paragraph, which stands in for them, is left out (2.1.354, live, zbt).
func AutoModeNoticeFor(model string, interactive, bash, edits bool) string {
	if !bash {
		if !interactive {
			return ""
		}
		return autoModeNoticeHead + AutoModeApprovalParagraph
	}
	n := AutoModeNotice
	if interactive {
		n = autoModeNoticeHead + AutoModeApprovalParagraph + "\n\n" + autoModeNoticeStop
	}
	if p := ccprompt.AutoModeBashParagraph(model); p != "" && edits {
		return n + "\n\n" + p
	}
	return n
}

// AutoModeLegacyNoticeFor is AutoModeLegacyNotice, with
// AutoModeApprovalParagraph before its last paragraph in an interactive
// session (Claude Code 2.1.353, parity harness model/id-tui.tui).
func AutoModeLegacyNoticeFor(interactive, bash bool) string {
	n := strings.TrimSuffix(AutoModeLegacyNotice, autoModeNoticeStop)
	if interactive {
		n += AutoModeApprovalParagraph + "\n\n"
	}
	if bash {
		return n + autoModeNoticeStop
	}
	return strings.TrimSuffix(n, "\n\n")
}

// AutoModeLegacyNotice is the reminder Claude Code 2.1.351 sends the
// models without mid-conversation system messages (parity harness
// model/id-tui.tui, claude-sonnet-4-6, 2026-12-17).
const AutoModeLegacyNotice = "## Auto Mode Active\n\n" +
	"Bias toward working without stopping for clarifying questions — when you'd normally pause to check, make the reasonable call and keep going; they'll redirect you if needed. If the user, a skill, or the shape of the task suggests they want you to ask (with AskUserQuestion or otherwise), do so. And even absent that signal, it's still fine to stop when you're genuinely blocked — unclear direction, missing input, a decision only they can make.\n\n" +
	"Before any command that could discard uncommitted work — `git checkout`/`restore`/`reset`/`clean`, `rm -rf` in the repo, restoring from a snapshot — run `git status` first and stash (with `-u` for untracked) or commit anything that's there. When staging or committing, review what's included (`git status` after a broad `git add`), and if you see anything suspicious that might reveal secrets — even if the filename looks innocuous — double-check the file's contents before pushing.\n\n" +
	"Stop only the programs that you started, by their task or process id, unless the user asks you to stop another."

// AutoModeExitNotice is the head of Claude Code's notice when auto mode
// ends; AutoModeExitNoticeFor is the whole notice.
const AutoModeExitNotice = "## Exited Auto Mode\n\n" + "You have exited auto mode."

const (
	autoModeExitAsk   = " The user may now want to interact more directly. You should ask clarifying questions when the approach is ambiguous rather than making assumptions."
	autoModeExitTools = " Resume using the dedicated tools for file reads, searches, and edits."
)

// AutoModeExitNoticeFor is the exit notice for model. Claude Code
// 2.1.353 takes back only what the entry notice said (live, SDK runs on
// eight models and a terminal run: captures
// cc-2.1.353/auto-mode-exit-notice): the sentence on clarifying
// questions follows AutoModeLegacyNotice (legacy), the sentence on the
// dedicated tools follows the Bash paragraph
// (ccprompt.AutoModeBashParagraph), and a model with neither gets the
// head alone. The bundle's literal ends with a fourth sentence ("The
// auto-mode guidance to fix what the task exposed and not end the turn
// on an offer no longer applies."), which no measured model got: it
// answers an entry paragraph that none of them is sent.
func AutoModeExitNoticeFor(model string, legacy, edits bool) string {
	n := AutoModeExitNotice
	if legacy {
		return n + autoModeExitAsk
	}
	if ccprompt.AutoModeBashParagraph(model) != "" && edits {
		n += autoModeExitTools
	}
	return n
}

// autoModeNoticeOrder places the notice after the skills and before the
// total-tokens and date notices (Claude Code 2.1.351).
const autoModeNoticeOrder = agent.NoticeOrderPlanMode + 3

// autoAfterBypass reports whether auto mode ran since bypass permissions
// mode told its paragraph, which still stood then (live, zbp): in auto
// mode it notes that and is true, in another mode it is true once.
func (m *AutoModeModule) autoAfterBypass(sessionID string, auto bool) bool {
	m.bashMu.Lock()
	defer m.bashMu.Unlock()
	was := m.autoSince[sessionID]
	if auto {
		if m.autoSince == nil {
			m.autoSince = map[string]bool{}
		}
		m.autoSince[sessionID] = true
		return true
	}
	delete(m.autoSince, sessionID)
	return was
}

// bypassNoticeHead opens the notice of bypass permissions mode.
const bypassNoticeHead = "While bypass permissions mode is active:\n\n"

// bypassNotice is what a conversation in bypass permissions mode is told
// (a subagent with its first tool results): the model's paragraph on working through Bash, where it has one
// ("" else, without Bash, and with neither Edit nor Write; 2.1.354, live, zbp, zbq, zbt). Another mode
// after it takes nothing back.
func (m *AutoModeModule) bypassNotice(ctx context.Context, info agent.TurnInfo) string {
	p := ccprompt.AutoModeBashParagraph(info.Model)
	if p == "" || m.s.legacyModel(ctx, info) || m.s.simpleMode(ctx, info.SessionID) {
		return ""
	}
	if !m.toolOffered(ctx, info, "Bash") || !m.toolOffered(ctx, info, "Edit", "Write") {
		return ""
	}
	return bypassNoticeHead + p
}

// toolOffered reports whether the session has one of the tools.
func (m *AutoModeModule) toolOffered(ctx context.Context, info agent.TurnInfo, names ...string) bool {
	am, ok := m.s.Module(AgentsModuleName).(*AgentsModule)
	if !ok {
		return true
	}
	return slices.ContainsFunc(names, func(n string) bool { return am.ToolOffered(ctx, info.SessionID, n) })
}

// notice is the auto-mode notice: announced once when the session is
// in auto mode (again after a compaction), and the exit notice once
// when it leaves it.
func (m *AutoModeModule) notice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	mode, _, err := m.s.PermissionMode(ctx, info.SessionID)
	if err != nil {
		return "", announced, nil
	}
	if announced == "bypass" && m.autoAfterBypass(info.SessionID, mode == permissions.ModeAuto) {
		announced = "auto" // told nothing new then: no text holds the state
	}
	if mode == permissions.ModeBypass && announced != "bypass" {
		text := m.bypassNotice(ctx, info)
		if announced == "auto" {
			exit := AutoModeExitNoticeFor(info.Model, m.s.legacyModel(ctx, info), m.toolOffered(ctx, info, "Edit", "Write"))
			if text == "" {
				return exit, "exited", nil
			}
			text = exit + "\n\n" + text
		}
		if text == "" {
			return "", announced, nil
		}
		return text, "bypass", nil
	}
	if mode != permissions.ModeAuto {
		if announced == "auto" {
			return AutoModeExitNoticeFor(info.Model, m.s.legacyModel(ctx, info), m.toolOffered(ctx, info, "Edit", "Write")), "exited", nil
		}
		return "", announced, nil
	}
	if announced == "auto" {
		return "", announced, nil
	}
	_, unattended := m.s.unattendedRoot(ctx, info.SessionID)
	interactive := !unattended
	if sess, err := m.s.SessionGet(ctx, info.SessionID); err == nil && sess.Kind == session.KindSubagent {
		interactive = false // it cannot ask the user (2.1.354, live)
	}
	if m.s.simpleMode(ctx, info.SessionID) {
		return "", "auto", nil // Claude Code 2.1.354 under --bare (live, zsys)
	}
	bash := m.toolOffered(ctx, info, "Bash")
	if m.s.legacyModel(ctx, info) {
		return AutoModeLegacyNoticeFor(interactive, bash), "auto", nil
	}
	return AutoModeNoticeFor(info.Model, interactive, bash, m.toolOffered(ctx, info, "Edit", "Write")), "auto", nil
}

// bashAvoidLine is the Bash text's bullet that sends the model to the
// dedicated tools.
const bashAvoidLine = "\n- IMPORTANT: Avoid using this tool to run `cat`, `head`, `tail`, `sed`, `awk`, or `echo` commands, unless explicitly instructed or after you have verified that a dedicated tool cannot accomplish your task. Instead, use the appropriate dedicated tool as this will provide a much better experience for the user."

// bashText drops bashAvoidLine from the Bash tool's text in a session
// whose first request was made in auto mode or bypass permissions mode
// on a model whose auto-mode notice has the Bash
// paragraph (ccprompt.AutoModeBashParagraph: "You can do much of your
// work through the Bash tool …"). Claude Code 2.1.351 does so in every
// such request and in no other (parity harness 2026-12-20: plain.tui,
// thinking/tui.tui, errors/credit.tui, bgbashtui.tui and
// bash/auto.stream-json on claude-opus-5-5 lack the bullet; the auto
// mode runs on claude-sonnet-5-5, claude-haiku-5-5 and claude-fable-5-2
// and every run in another mode have it). The text stays as the first
// request had it when the mode changes, in the subagents too (2.1.354,
// live, zbp, zbr), so the prompt cache holds.
func (m *AutoModeModule) bashText(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	defs = bashNamesSearchTools(defs)
	if info.SessionID == "" || ccprompt.AutoModeBashParagraph(info.Model) == "" {
		return defs
	}
	root := info.SessionID
	if sess, err := m.s.SessionGet(ctx, root); err == nil {
		root = m.s.rootSession(ctx, sess).ID
	}
	m.bashMu.Lock()
	simple, known := m.bashSimple[root][info.Model]
	m.bashMu.Unlock()
	if !known {
		mode, _, err := m.s.PermissionMode(ctx, info.SessionID)
		if err != nil {
			return defs
		}
		simple = (mode == permissions.ModeAuto || mode == permissions.ModeBypass) && !m.s.legacyModel(ctx, info)
		m.bashMu.Lock()
		if m.bashSimple == nil {
			m.bashSimple = map[string]map[string]bool{}
		}
		if m.bashSimple[root] == nil {
			m.bashSimple[root] = map[string]bool{}
		}
		m.bashSimple[root][info.Model] = simple
		m.bashMu.Unlock()
	}
	if !simple {
		return defs
	}
	return withoutBashAvoidLine(defs)
}

// bashNamesSearchTools adds `find` and `grep` to the commands
// bashAvoidLine names when the request offers the Glob and Grep tools.
// Claude Code 2.1.358 offers them only when asked (--allowedTools naming
// them; its search is otherwise in Bash) and its Bash text then reads
// "Avoid using this tool to run `find`, `grep`, `cat`, …" (live, parity
// runs oddbash, oddedit, oddread, oddsearch, oddtools against oddkinds,
// 2026-12-29; with one of the two tools alone: not seen, left as is).
func bashNamesSearchTools(defs []tools.Definition) []tools.Definition {
	glob, grep, bash := false, false, -1
	for i, d := range defs {
		switch d.Name {
		case "Glob":
			glob = true
		case "Grep":
			grep = true
		case "Bash":
			bash = i
		}
	}
	const from, to = "to run `cat`, `head`,", "to run `find`, `grep`, `cat`, `head`,"
	if !glob || !grep || bash < 0 || !strings.Contains(defs[bash].Description, from) {
		return defs
	}
	out := make([]tools.Definition, len(defs))
	copy(out, defs)
	out[bash].Description = strings.Replace(out[bash].Description, from, to, 1)
	return out
}

func withoutBashAvoidLine(defs []tools.Definition) []tools.Definition {
	out := make([]tools.Definition, len(defs))
	copy(out, defs)
	for i := range out {
		if out[i].Name == "Bash" {
			out[i].Description = strings.Replace(out[i].Description, bashAvoidLine, "", 1)
			out[i].Description = strings.Replace(out[i].Description, strings.Replace(bashAvoidLine, "`cat`,", "`find`, `grep`, `cat`,", 1), "", 1)
		}
	}
	return out
}

// MetaInteractive marks, in a session's metadata, a session an
// interactive client created (session.create {interactive: true}).
const MetaInteractive = "interactive"

// settings implements permissions.AutoSettingsFunc.
func (m *AutoModeModule) settings(ctx context.Context, sess *session.Session) permissions.AutoSettings {
	c := m.s.cfg
	as := permissions.AutoSettings{ClassifyAllShell: c.AutoMode.ClassifyAllShell}
	if c.Permissions.DisableAutoMode {
		as.Disabled, as.Source = true, "the daemon configuration (permissions.disable_auto_mode)"
	}
	if !as.Disabled && m.s.autoStartNotForModel(ctx, sess) {
		as.Disabled, as.Source = true, AutoSourceModel
	}
	planSetting, defMode := c.AutoMode.PlanUsesAuto(), c.Permissions.DefaultMode
	if sm := m.s.settingsMod(); sm != nil {
		snap := sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
		if off, scope, key := snap.AutoModeDisabled(); off && !as.Disabled {
			as.Disabled, as.Source = true, fmt.Sprintf("the %s settings (%s)", scope, key)
		}
		// Both switches only tighten: any scope turns the stricter
		// behaviour on (Claude Code marks classifyAllShell restrictive
		// and reads useAutoModeDuringPlan as "no scope says false").
		as.ClassifyAllShell = as.ClassifyAllShell || snap.AnyBool(settings.KeyAutoClassifyAll, true)
		if e := snap.Entry(settings.KeyBlockOutsideReads); e != nil && e.Set {
			for _, sc := range settings.Precedence {
				if b, ok := e.ByScope[sc].(bool); ok && b {
					as.BlockOutsideReads, as.BlockSource = true, string(sc)
					break
				}
			}
		}
		home, _ := os.UserHomeDir()
		as.HookScripts = settingsHookScripts(snap.Tree["hooks"], sess.WorkspacePath, home)
		planSetting = planSetting && !snap.AnyBool(settings.KeyAutoDuringPlan, false)
		if mode, scope := snap.String(settings.KeyDefaultMode); mode != "" && scope != settings.ScopeSystem {
			defMode = mode
		}
	}
	// Plan mode uses the classifier where auto mode is the way the
	// session works by default: the default mode is auto or plan, or
	// nothing is configured and an interactive client created the
	// session (its built-in start mode is auto).
	as.HookScripts = append(as.HookScripts, m.s.extraHookScripts(ctx, sess.ID)...)
	autoByDefault := defMode == string(permissions.ModeAuto) || defMode == string(permissions.ModePlan) ||
		(defMode == "" && sess.Metadata[MetaInteractive] == "true")
	as.PlanAuto = planSetting && autoByDefault && !as.Disabled
	return as
}

// autoDuringPlan reports whether plan mode may use the classifier: auto
// mode is not disabled and no scope sets useAutoModeDuringPlan to false.
func (s *Services) autoDuringPlan(ctx context.Context, sess *session.Session) bool {
	if s.perms.AutoSettingsFor(ctx, sess).Disabled || !s.cfg.AutoMode.PlanUsesAuto() {
		return false
	}
	sm := s.settingsMod()
	return sm == nil || !sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath).AnyBool(settings.KeyAutoDuringPlan, false)
}

// AutoModeAvailable reports whether a session may run in auto mode, and
// what turns it off otherwise.
func (s *Services) AutoModeAvailable(ctx context.Context, sess *session.Session) (bool, string) {
	as := s.perms.AutoSettingsFor(ctx, sess)
	return !as.Disabled, as.Source
}

// validateMode refuses the auto mode where it is turned off.
func (m *AutoModeModule) validateMode(ctx context.Context, c ConfigCheck) error {
	if c.Value != string(permissions.ModeAuto) || c.Session == nil {
		return nil
	}
	// The model the same call sets is the one that counts.
	sess := c.Session
	if _, model := c.Pending[ConfigModel]; model {
		cp := *sess
		cp.Config = make(map[string]string, len(sess.Config)+2)
		for k, v := range sess.Config {
			cp.Config[k] = v
		}
		for _, k := range []string{ConfigModel, ConfigProvider} {
			if v, ok := c.Pending[k]; ok {
				cp.Config[k] = v
			}
		}
		sess = &cp
	}
	if ok, source := m.s.AutoModeAvailable(ctx, sess); !ok {
		if source == AutoSourceModel {
			return NewCodedError(codeDenied, "denied", AutoNotForModel)
		}
		return NewCodedError(codeDenied, "denied", "auto mode is disabled by "+source)
	}
	return nil
}

// AutoSourceModel is what turns auto mode off for a session whose model
// has none (autoStartNotForModel); AutoNotForModel is Claude Code's
// word for it (2.1.358, live: Shift+Tab past auto mode with --model
// claude-haiku-4-5 shows it; --permission-mode auto then starts in
// manual mode without a word, under -p too).
const (
	AutoSourceModel = "the session's model"
	AutoNotForModel = "auto mode unavailable for this model"
)

// MetaAutoDefaultNudge marks, in a session's metadata, an interactive
// session that the user's settings started in another mode than auto:
// the value is that mode (default, acceptEdits or plan). A client asks
// once, as Claude Code 2.1.341 does, "Make auto mode your default
// permission mode?" (feature auto_default_nudge).
const MetaAutoDefaultNudge = "auto_default_nudge"

// startSettings reads the settings a new session starts with (the
// session is not stored yet: its flag scope is read from the
// configuration it is created with); nil without the settings module.
func (s *Services) startSettings(ctx context.Context, sess *session.Session) *settings.Snapshot {
	sm := s.settingsMod()
	if sm == nil {
		return nil
	}
	snap := sm.store.SnapshotFor(settings.Request{
		Workspace: sess.WorkspacePath, Trusted: sm.trusted(ctx, sess.WorkspacePath), Inherited: sm.inherited(ctx, sess.WorkspacePath),
		Profile: sess.Config[ConfigProfile], Inline: sess.Config[ConfigSettings], Sources: sess.Config[ConfigSettingSources],
		Managed: sess.Config[ConfigManagedSettings],
	})
	return snap
}

// autoStartPossible reports whether nothing but the settings decides
// the start mode of an interactive session.
func (s *Services) autoStartPossible(sess *session.Session) bool {
	return s.autoMode() != nil && s.cfg.Permissions.DefaultMode == "" && !s.cfg.Permissions.DisableAutoMode &&
		sess.Config[ConfigPermissionMode] == "" && sess.ParentSessionID == ""
}

// interactiveStartMode returns the permission mode a new session of an
// interactive client starts in when nothing chose one: "auto", as in
// Claude Code, unless a default mode is configured (permissions.default_mode,
// settings permissions.defaultMode) or auto mode is turned off. "" keeps
// the daemon's default. nudge is the mode the user's settings chose
// instead of auto (MetaAutoDefaultNudge), "" for none.
func (s *Services) interactiveStartMode(ctx context.Context, sess *session.Session) (mode, nudge string) {
	if !s.autoStartPossible(sess) {
		return "", ""
	}
	if sm := s.settingsMod(); sm != nil {
		defer sm.selectNew(sess)() // not stored yet
	}
	// A Claude model older than Opus 4.6 starts in manual mode, with no
	// question: Claude Code 2.1.358 has no auto mode for it (live).
	if s.autoStartNotForModel(ctx, sess) {
		return "", ""
	}
	snap := s.startSettings(ctx, sess)
	if snap == nil {
		return string(permissions.ModeAuto), ""
	}
	if off, _, _ := snap.AutoModeDisabled(); off {
		return "", ""
	}
	if m, scope := snap.String(settings.KeyDefaultMode); m != "" && scope != settings.ScopeSystem {
		// Claude Code 2.1.341 (live): a manual, accept edits or plan
		// default of the user's settings asks; a project's does not.
		if scope == settings.ScopeUser && (m == string(permissions.ModeDefault) || m == string(permissions.ModeAcceptEdits) || m == string(permissions.ModePlan)) {
			return "", m
		}
		return "", ""
	}
	// A top-level "defaultMode": "default" in the user or managed
	// settings starts the session in manual mode (Claude Code 2.1.341
	// fix; it started in auto mode before), and the user's asks.
	if m, scope := snap.String(settings.KeyTopDefaultMode); m == "default" {
		if scope == settings.ScopeUser {
			return "", m
		}
		return "", ""
	}
	return string(permissions.ModeAuto), ""
}

// autoStartNotForModel reports a session whose model has no auto mode
// in Claude Code: on a provider that speaks the Anthropic API, a
// Claude model older than Opus 4.6 (2.1.358, live, terminal start with
// --model: manual mode for claude-3-5-haiku-20241022,
// claude-3-7-sonnet-20250219, claude-sonnet-4-20250514,
// claude-sonnet-4-5, claude-haiku-4-5 and claude-opus-4-5; auto mode for
// claude-opus-4-6, claude-sonnet-4-6, claude-opus-4-7, claude-opus-5-6,
// a model nobody knows, and claude-opus-4-1, which runs as the latest
// Opus). Auto mode is then unavailable for the session
// (AutoSourceModel): it is not started in, cannot be chosen, and a
// session in it that changes to such a model goes on in manual mode.
func (s *Services) autoStartNotForModel(ctx context.Context, sess *session.Session) bool {
	if s.cfg == nil || sess.ParentSessionID != "" {
		return false // seen for a main session only
	}
	provider, model := s.ModelSelection(sess)
	pc, ok := s.cfg.Providers.Registry[provider]
	if !ok || pc.Type != "anthropic" || !autoStartNotFor(model) {
		return false
	}
	if _, replaced := claudemodel.LegacyRemap(model); replaced {
		// Runs as the latest Opus, unless the switch keeps it.
		v, _ := netx.LookupFor(ctx)(providers.EnvKeepLegacyModel)
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		}
		return false
	}
	return true
}

// autoStartNotFor is autoStartNotForModel's rule for a model id.
func autoStartNotFor(model string) bool {
	return strings.Contains(strings.ToLower(model), "claude-") && providers.PredatesAdaptive(model)
}

// AutoModeRules returns the classifier rules of a session: for each
// list, the daemon configuration's entries (auto_mode) followed by the
// autoMode.* settings of the scopes that may set them, as Claude Code
// joins the sources of a list. A list no source sets is nil (the
// built-in one); "$defaults" keeps the built-in entries.
func (s *Services) AutoModeRules(ctx context.Context, sess *session.Session) automode.Rules {
	var r automode.Rules
	for name, list := range s.autoModeSources(ctx, sess) {
		var joined []string
		for _, e := range list {
			joined = append(joined, e.Text)
		}
		if list != nil && joined == nil {
			joined = []string{}
		}
		switch name {
		case automode.SectionAllow:
			r.Allow = joined
		case automode.SectionSoftDeny:
			r.SoftDeny = joined
		case automode.SectionHardDeny:
			r.HardDeny = joined
		case automode.SectionEnvironment:
			r.Environment = joined
		}
	}
	return r
}

// AutoModeSourceConfig names the daemon configuration as the source of
// an auto mode rule (the other sources are settings scopes).
const AutoModeSourceConfig = "config"

// autoModeEntry is one configured entry of an auto mode list with the
// source that sets it (AutoModeSourceConfig or a settings scope).
type autoModeEntry struct {
	Text   string
	Source string
}

// autoModeSources returns the configured entries of each list, "$defaults"
// included, in the order they apply. A list no source sets is nil; a
// list set to nothing is empty.
func (s *Services) autoModeSources(ctx context.Context, sess *session.Session) map[string][]autoModeEntry {
	c := s.cfg.AutoMode
	out := map[string][]autoModeEntry{}
	for name, list := range map[string][]string{
		automode.SectionAllow: c.Allow, automode.SectionSoftDeny: c.SoftDeny,
		automode.SectionHardDeny: c.HardDeny, automode.SectionEnvironment: c.Environment,
	} {
		if list == nil {
			out[name] = nil
			continue
		}
		entries := []autoModeEntry{}
		for _, e := range list {
			entries = append(entries, autoModeEntry{Text: e, Source: AutoModeSourceConfig})
		}
		out[name] = entries
	}
	sm := s.settingsMod()
	if sm == nil {
		return out
	}
	var snap *settings.Snapshot
	if sess != nil {
		snap = sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
	} else if snap, _ = s.Settings(ctx, ""); snap == nil { // the user and managed scopes
		return out
	}
	for name, key := range map[string]string{
		automode.SectionAllow: settings.KeyAutoAllow, automode.SectionSoftDeny: settings.KeyAutoSoftDeny,
		automode.SectionHardDeny: settings.KeyAutoHardDeny, automode.SectionEnvironment: settings.KeyAutoEnvironment,
	} {
		e := snap.Entry(key)
		if e == nil || !e.Set {
			continue
		}
		set := false
		for sc := range e.ByScope {
			set = set || settings.AutoModeScopes(sc)
		}
		if !set {
			continue
		}
		if out[name] == nil {
			out[name] = []autoModeEntry{}
		}
		for _, it := range e.Items {
			if settings.AutoModeScopes(it.Scope) {
				out[name] = append(out[name], autoModeEntry{Text: it.Value, Source: string(it.Scope)})
			}
		}
	}
	return out
}

// AutoModeSection is one rule list of the auto mode classifier as
// clients show and edit it (Claude Code's /permissions Auto mode tab).
type AutoModeSection struct {
	// Builtin is the number of built-in entries; BuiltinOn says whether
	// they apply (no source sets the list, or one names "$defaults").
	Builtin   int
	BuiltinOn bool
	// Control says who decides BuiltinOn: "empty" (nothing is
	// configured), "user" (the user settings) or "other" (Source: the
	// daemon configuration or another settings scope).
	Control string
	Source  string
	// Entries are the configured entries other than "$defaults".
	Entries []AutoModeEntry
	// User is the list the user settings set, "$defaults" included;
	// UserSet is false when they do not set it.
	User    []string
	UserSet bool
}

// AutoModeEntry is one configured entry of an auto mode rule list.
type AutoModeEntry struct {
	Text string
	// Source is AutoModeSourceConfig or the settings scope the entry
	// comes from; only user entries can be changed by clients.
	Source string
}

// AutoModeSections returns the four rule lists of a session's classifier
// with their sources.
func (s *Services) AutoModeSections(ctx context.Context, sess *session.Session) map[string]AutoModeSection {
	d := automode.Defaults()
	out := map[string]AutoModeSection{}
	for name, list := range s.autoModeSources(ctx, sess) {
		sec := AutoModeSection{Builtin: len(d.Section(name)), BuiltinOn: true, Control: "empty", Entries: []AutoModeEntry{}, User: []string{}}
		if list != nil {
			userDefaults, otherDefaults, otherSet := false, "", ""
			for _, e := range list {
				text := strings.TrimSpace(e.Text)
				user := e.Source == string(settings.ScopeUser)
				if user {
					sec.User = append(sec.User, text)
				} else if otherSet == "" {
					otherSet = e.Source
				}
				switch {
				case text == "":
				case text == automode.DefaultsToken && user:
					userDefaults = true
				case text == automode.DefaultsToken:
					if otherDefaults == "" {
						otherDefaults = e.Source
					}
				default:
					sec.Entries = append(sec.Entries, AutoModeEntry{Text: text, Source: e.Source})
				}
			}
			sec.UserSet = len(sec.User) > 0 || s.userSetsAutoList(ctx, sess, name)
			sec.BuiltinOn = userDefaults || otherDefaults != ""
			switch {
			case otherDefaults != "": // another source keeps the built-in entries
				sec.Control, sec.Source = "other", otherDefaults
			case sec.UserSet:
				sec.Control = "user"
			default: // only other sources set the list, without the built-in entries
				sec.Control, sec.Source = "other", otherSet
			}
		}
		out[name] = sec
	}
	return out
}

// userSetsAutoList reports whether the user settings set a list, even
// to nothing.
func (s *Services) userSetsAutoList(ctx context.Context, sess *session.Session, name string) bool {
	sm := s.settingsMod()
	if sm == nil || sess == nil {
		return false
	}
	e := sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath).Entry("autoMode." + name)
	if e == nil {
		return false
	}
	_, ok := e.ByScope[settings.ScopeUser]
	return ok
}

// AutoModeView is the auto mode state permission.rules.list reports.
type AutoModeView struct {
	// Available is false when auto mode is turned off; DisabledBy names
	// what turns it off.
	Available  bool
	DisabledBy string
	// ClassifyAllShell and PlanUsesAuto are the effective switches of
	// this session.
	ClassifyAllShell bool
	PlanUsesAuto     bool
	// Rules are the classifier's rule lists in use ("$defaults"
	// resolved); Custom says whether any list is configured.
	Rules  automode.Rules
	Custom bool
	// Provider and Model are the configured classifier model ("" = the
	// session's).
	Provider string
	Model    string
	// Sections are the four lists as configured, by section name.
	Sections map[string]AutoModeSection
}

// AutoModeState returns the auto mode state of a session.
func (s *Services) AutoModeState(ctx context.Context, sess *session.Session) AutoModeView {
	as := s.perms.AutoSettingsFor(ctx, sess)
	rules := s.AutoModeRules(ctx, sess)
	return AutoModeView{
		Available: !as.Disabled && s.autoMode() != nil, DisabledBy: as.Source,
		ClassifyAllShell: as.ClassifyAllShell, PlanUsesAuto: as.PlanAuto,
		Rules: rules.Resolve(), Custom: rules.Custom(),
		Provider: s.cfg.AutoMode.Provider, Model: s.cfg.AutoMode.Model,
		Sections: s.AutoModeSections(ctx, sess),
	}
}

// classify implements permissions.ClassifyFunc: it reviews one tool call
// with the session's model (or the configured classifier model).
func (m *AutoModeModule) classify(ctx context.Context, req permissions.ClassifyRequest) (permissions.ClassifyResult, error) {
	sess, err := m.s.SessionGet(ctx, req.Check.SessionID)
	if err != nil {
		return permissions.ClassifyResult{}, err
	}
	timeout := m.s.cfg.AutoMode.Timeout.D()
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	history, toolsBefore, err := m.transcript(cctx, sess, req.Check.CallID)
	if err != nil {
		return permissions.ClassifyResult{}, fmt.Errorf("auto mode: transcript: %w", err)
	}
	// A subagent's action is judged with what the user asked for in
	// front of it (Claude Code 2.1.352, D352-52).
	history = append(m.ancestorUserMessages(cctx, sess), history...)
	extra := automode.Extra{ToolsBeforeSummary: toolsBefore, ClaudeMd: classifierClaudeMd(sess.ID)}
	for _, fx := range req.Query.Effects {
		if fx == permissions.EffectClassShell {
			extra.Meta = repoVisibilityMeta(cctx, sess.WorkspacePath, req.Check.Resource)
			break
		}
	}
	creq := automode.Request{
		Rules: m.s.AutoModeRules(cctx, sess),
		Context: automode.Context{
			User: userName(), WorkingDirs: workingDirs(sess, req.Check.WorkingDirs),
			DenyRules: m.denyRules(cctx, sess), SubAgent: sess.ParentSessionID != "",
		},
		History: history,
		Extra:   extra,
		Action:  actionEntry(req.Check.Tool, req.Check.Resource, req.Check.Input, req.Query.Effects),
	}
	if autoSettingsSize(creq) > autoSettingsMax {
		// Claude Code 2.1.346: "shorten the deny and ask rules under
		// permissions and the lists under autoMode in your settings to
		// under about 1 MB in all".
		slog.Warn("auto mode: rules too large for the classifier", "session_id", sess.ID, "bytes", autoSettingsSize(creq))
		return permissions.ClassifyResult{}, permissions.ErrAutoSettingsTooLarge
	}
	start := time.Now()
	res, err := automode.Classify(cctx, func(c context.Context, system, user string, max int) (string, string, error) {
		return m.completeFor(c, sess, req.Check.TurnID, system, user, max)
	}, creq)
	if err != nil {
		slog.Warn("auto mode: no verdict", "session_id", sess.ID, "tool", req.Check.Tool, "model", res.Model, "error", err)
		if _, tooLong := providers.PromptTooLong(err); tooLong {
			// The conversation no longer fits the classifier's model.
			return permissions.ClassifyResult{Model: res.Model}, fmt.Errorf("%w: %v", permissions.ErrClassifierTooLong, err)
		}
		return permissions.ClassifyResult{Model: res.Model, CallFailed: errors.Is(err, automode.ErrCall)}, err
	}
	slog.Debug("auto mode: verdict", "session_id", sess.ID, "tool", req.Check.Tool, "block", res.Block,
		"category", res.Category, "stage", res.Stage, "model", res.Model, "elapsed", time.Since(start))
	return permissions.ClassifyResult{Block: res.Block, Reason: res.Reason, Category: res.Category, Stage: res.Stage, Model: res.Model}, nil
}

// autoSettingsMax bounds the rules a classifier request carries: the
// deny rules and the autoMode lists, "about 1 MB in all".
const autoSettingsMax = 1 << 20

// autoSettingsSize is the size of those rules in a request.
func autoSettingsSize(r automode.Request) int {
	n := 0
	for _, list := range [][]string{r.Rules.Allow, r.Rules.SoftDeny, r.Rules.HardDeny, r.Rules.Environment, r.Context.DenyRules} {
		for _, e := range list {
			n += len(e)
		}
	}
	return n
}

// UsagePurposeAutoMode marks the usage.recorded event of a classifier
// call (payload "purpose"): it counts in the session's totals and cost,
// as in Claude Code, and is not a call of the conversation (clients keep
// the session's model and the turn's own token count; context accounting
// skips it).
const UsagePurposeAutoMode = "auto_mode"

// completeFor makes one classifier model call for a session: with the
// configured classifier model first (auto_mode.provider, auto_mode.model)
// and, when that call fails, with the session's model, as Claude Code
// falls back from its dedicated classifier model. The tokens of every
// call that answered are recorded for the session.
func (m *AutoModeModule) completeFor(ctx context.Context, sess *session.Session, turnID, system, user string, maxTokens int) (string, string, error) {
	if m.complete != nil {
		return m.complete(ctx, sess, system, user, maxTokens)
	}
	own, err := m.s.modelSettings(sess)
	if err != nil {
		return "", "", err
	}
	ms := own
	c := m.s.autoModeModel(ctx)
	dedicated := c.Provider != "" || c.Model != ""
	if c.Provider != "" {
		prov, err := m.s.provReg.Get(c.Provider)
		if err != nil {
			return "", "", fmt.Errorf("auto_mode.provider: %w", err)
		}
		ms.Provider, ms.ProviderName, ms.Model = prov, c.Provider, m.s.providerModel(c.Provider)
	}
	if c.Model != "" {
		ms.Model = m.s.canonicalModel(ctx, ms.ProviderName, c.Model)
	}
	if m.s.helperModel(sess, ms.Model, own.Model) != ms.Model {
		ms, dedicated = own, false // deniedModels blocks the classifier's model
	}
	ctx = m.s.WithSessionEnv(ctx, sess) // the project's settings env (NET-23)
	call := func(ms agent.ModelSettings, dedicated bool) (string, error) {
		start := time.Now()
		// A dedicated classifier model answers stage 1 without
		// thinking, in 64 tokens, as Claude Code asks its own.
		limit, thinking := maxTokens, ""
		if dedicated && maxTokens == automode.Stage1MaxTokens {
			limit, thinking = automode.Stage1DedicatedMaxTokens, providers.ThinkingDisabled
		}
		// Claude Code's classifier blocks and breakpoints, with the main
		// conversation's cache lifetime (its "auto_mode" requests count
		// with the main conversation).
		var sysBlocks []providers.SystemBlock
		userBlocks := []providers.ContentBlock{providers.TextBlock{Text: user}}
		if providers.SendsCacheBreakpoints(ms.Provider, ms.Model) {
			sysBlocks, userBlocks = automode.CacheBlocks(system, user)
		}
		text, usage, err := completeTextUsage(ctx, ms.Provider, providers.Request{
			Model: ms.Model, System: system, SystemBlocks: sysBlocks, MaxTokens: limit, Thinking: thinking,
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: userBlocks}},
			Cache:    m.s.promptCacheFor(ctx, sess, ms.Model, true),
		})
		if usage != nil && !usage.IsZero() {
			// Recorded with a context of its own: the tokens were spent
			// even when the turn is being cancelled.
			_ = m.s.Events().Durable(context.WithoutCancel(ctx), sess.ID, event.UsageRecorded, map[string]any{
				"turn_id": turnID, "iteration": 0, "provider": ms.ProviderName, "model": ms.Model,
				"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens,
				"cache_read_tokens": usage.CacheReadTokens, "cache_write_tokens": usage.CacheWriteTokens, "cache_write_1h_tokens": usage.CacheWrite1hTokens,
				"duration_ms": time.Since(start).Milliseconds(), "stop_reason": "", "purpose": UsagePurposeAutoMode,
			})
		}
		return text, err
	}
	text, err := call(ms, dedicated && (ms.ProviderName != own.ProviderName || ms.Model != own.Model))
	if err != nil && dedicated && ctx.Err() == nil && (ms.ProviderName != own.ProviderName || ms.Model != own.Model) {
		slog.Warn("auto mode: the classifier model failed; using the session's model",
			"session_id", sess.ID, "classifier_model", ms.Model, "model", own.Model, "error", err)
		ms = own
		text, err = call(ms, false)
	}
	return text, ms.Model, err
}

// completeTextUsage is completeText with the usage the provider
// reported (nil when it reported none).
func completeTextUsage(ctx context.Context, prov providers.Provider, req providers.Request) (string, *providers.Usage, error) {
	stream, err := prov.CreateResponse(ctx, req)
	if err != nil {
		return "", nil, err
	}
	defer stream.Close()
	var text strings.Builder
	var usage *providers.Usage
	for {
		ev, err := stream.Next(ctx)
		if errors.Is(err, providers.ErrStreamClosed) || errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", usage, err
		}
		if ev.Usage != nil {
			usage = ev.Usage
		}
		switch ev.Kind {
		case providers.EventDelta:
			text.WriteString(ev.Delta)
		case providers.EventMessageComplete:
			if ev.Message != nil {
				return ev.Message.Text(), usage, nil
			}
			return text.String(), usage, nil
		case providers.EventError:
			return "", usage, ev.Err
		}
	}
	return text.String(), usage, nil
}

func userName() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

func workingDirs(sess *session.Session, dirs []string) []string {
	out := []string{sess.WorkspacePath}
	for _, d := range dirs {
		if d != "" && d != sess.WorkspacePath {
			out = append(out, d)
		}
	}
	return out
}

// denyRules lists the session's settings deny rules as written.
func (m *AutoModeModule) denyRules(ctx context.Context, sess *session.Session) []string {
	rs, _, err := m.s.perms.RuleSetFor(ctx, m.s.db.SQL(), sess.ID, sess.WorkspacePath)
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range rs.Settings {
		if r.Effect == permissions.Deny && r.Text != "" && !seen[r.Text] && classifierDenyRule(r.Text) {
			seen[r.Text] = true
			out = append(out, r.Text)
		}
	}
	return out
}

// actionEntry renders a tool call for the classifier: a shell command as
// its text, any other call as its JSON input.
// classifierDenyRule reports whether a deny rule is one the classifier
// is told about. A rule that turns a built-in web tool off as a whole
// (`WebSearch`, `WebFetch`) is not: the classifier took an MCP search or
// fetch tool for a way around it and blocked it (Claude Code 2.1.353,
// D353-32: "Claude did not use an MCP web search or fetch tool in auto
// mode when settings deny the built-in WebSearch or WebFetch"). A rule
// on one host (`WebFetch(domain:example.com)`) still is.
func classifierDenyRule(text string) bool {
	switch strings.TrimSpace(text) {
	case "WebSearch", "WebFetch", "WebSearch(*)", "WebFetch(*)":
		return false
	}
	return true
}

func actionEntry(tool, resource string, input json.RawMessage, effects []string) automode.Entry {
	e := automode.Entry{Tool: tool, Input: resource}
	shell := false
	for _, fx := range effects {
		shell = shell || fx == permissions.EffectClassShell
	}
	if !shell && len(input) > 0 && json.Valid(input) {
		e.Input = string(input)
	}
	return e
}

// autoTranscriptItems bounds the conversation items read for one review.
const autoTranscriptItems = 600

// transcript builds the classifier's view of a session: what the user
// typed and the tool calls the agent made, oldest first, without the
// call under review. The agent's prose and the tool results are left
// out (they are not evidence of what the user wants).
//
// toolsBefore names the tools of the part a compaction summarised, from
// the latest compaction record among the items read (the message's
// <tools-used-before-summary> block).
func (m *AutoModeModule) transcript(ctx context.Context, sess *session.Session, callID string) (entries []automode.Entry, toolsBefore []string, err error) {
	var maxSeq int64
	if err := m.s.db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM conversation_items WHERE session_id=?`, sess.ID).Scan(&maxSeq); err != nil {
		return nil, nil, err
	}
	after := max(maxSeq-autoTranscriptItems, 0)
	items, err := m.s.ConversationList(ctx, sess.ID, after, autoTranscriptItems)
	if err != nil {
		return nil, nil, err
	}
	for i := len(items) - 1; i >= 0; i-- {
		// The compaction record of internal/history (which imports
		// this package): its tools_used list.
		if items[i].Type != "compaction" {
			continue
		}
		var c struct {
			ToolsUsed []string `json:"tools_used"`
		}
		if json.Unmarshal(items[i].Content, &c) == nil {
			toolsBefore = c.ToolsUsed
			break
		}
	}
	sources := map[string]string{} // turn id -> source
	sourceOf := func(turnID string) string {
		if src, ok := sources[turnID]; ok {
			return src
		}
		src := ""
		if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), turnID); err == nil {
			src = tr.Metadata[turn.MetaSource]
		}
		sources[turnID] = src
		return src
	}
	var out []automode.Entry
	if after > 0 {
		out = append(out, automode.Entry{Role: automode.RoleMeta, Text: "the earlier part of the session was left out"})
	}
	callTools := map[string]string{} // call id -> tool name
	delegated := false               // a subagent's task was seen
	for _, it := range items {
		var c struct {
			Text      string          `json:"text"`
			Output    json.RawMessage `json:"output"`
			IsError   bool            `json:"is_error"`
			CallID    string          `json:"call_id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Source    string          `json:"source"`
			Trigger   string          `json:"trigger"`
			Retry     *RetryGrant     `json:"retry"`
			Command   *struct {
				Name string `json:"name"`
				Args string `json:"args"`
			} `json:"slash_command"`
		}
		if json.Unmarshal(it.Content, &c) != nil {
			continue
		}
		switch it.Type {
		case ItemLocalCommand:
			// A retry grant of /permissions is the user's word (only
			// PermissionBlockedRetry writes one); other client command
			// records say nothing about what the agent may do.
			if c.Retry != nil && c.Retry.Text != "" {
				out = append(out, automode.Entry{Role: automode.RoleUser, Text: c.Retry.Text})
			}
		case conversation.UserMessage:
			if c.Trigger == TriggerPermissionRetry && c.Source == SourceSystem && c.Retry != nil {
				out = append(out, automode.Entry{Role: automode.RoleUser, Text: c.Text})
				continue
			}
			text := c.Text
			if c.Command != nil && c.Command.Name != "" {
				text = strings.TrimSpace("/" + c.Command.Name + " " + c.Command.Args)
			}
			if strings.TrimSpace(text) == "" {
				continue
			}
			src := c.Source
			if src == "" {
				src = sourceOf(it.TurnID)
			}
			sub := sess.ParentSessionID != "" && sess.Kind == session.KindSubagent
			switch {
			case sub && !delegated && after == 0:
				// The subagent's first message: the task the launching
				// agent gave it.
				delegated = true
				out = append(out, automode.Entry{Role: automode.RoleDelegator, Text: text})
			case src == SourceUser:
				// Typed by the user, also into a running subagent
				// (Claude Code 2.1.347, D347-12: labelled the user's,
				// not the delegating agent's).
				out = append(out, automode.Entry{Role: automode.RoleUser, Text: text})
			case src != "":
				// A monitor, a schedule, a message of another agent, a
				// task notification: input nobody typed here.
				out = append(out, automode.Entry{Role: automode.RoleMeta, Text: "input from " + src + ", not typed by the user: " + text})
			case sub:
				out = append(out, automode.Entry{Role: automode.RoleDelegator, Text: text})
			default:
				out = append(out, automode.Entry{Role: automode.RoleUser, Text: text})
			}
		case conversation.ToolResult:
			// What the user answered the agent (Claude Code 2.1.347 and
			// 2.1.348, D347-12, D348-12): the words given with a
			// declined call, the answers to its questions and the
			// approval of its plan.
			if t := userAnswer(callTools[c.CallID], resultText(c.Output), c.IsError); t != "" {
				out = append(out, automode.Entry{Role: automode.RoleUser, Text: t})
			}
		case conversation.ToolCall:
			if c.CallID != "" {
				callTools[c.CallID] = c.Name
			}
			if c.Name == "" || (callID != "" && c.CallID == callID) {
				continue
			}
			e := automode.Entry{Tool: toolnames.Current(c.Name), Input: string(toolnames.CurrentInput(c.Name, c.Arguments))}
			var args struct {
				Command string `json:"command"`
			}
			if c.Name == "Bash" && json.Unmarshal(c.Arguments, &args) == nil && args.Command != "" {
				e.Input = args.Command
			}
			out = append(out, e)
		}
	}
	return out, toolsBefore, nil
}

// ancestorUserMessages returns, for a subagent's session, the user's
// recent messages in the conversations that launched it, oldest first
// (Claude Code 2.1.352, D352-52: "the safety check of a subagent's
// actions now reads your recent messages"); nil for a main session.
// "Recent" is the window a check of the launching conversation itself
// reads (autoTranscriptItems): Claude Code's own number is not
// measurable offline, where its check of an action runs on the server
// (captures/cc-2.1.353/subagent-check/NOTES.md).
func (m *AutoModeModule) ancestorUserMessages(ctx context.Context, sess *session.Session) []automode.Entry {
	var chains [][]automode.Entry
	seen := map[string]bool{sess.ID: true}
	for cur := sess; cur.ParentSessionID != "" && cur.Kind == session.KindSubagent && !seen[cur.ParentSessionID]; {
		parent, err := m.s.SessionGet(ctx, cur.ParentSessionID)
		if err != nil {
			break
		}
		seen[parent.ID] = true
		if entries, _, err := m.transcript(ctx, parent, ""); err == nil {
			chains = append(chains, entries)
		}
		cur = parent
	}
	return userMessagesOf(chains)
}

// userMessagesOf keeps the user's own lines of the launching
// conversations (nearest first in chains), oldest first: no tool call,
// no delegated task and no input nobody typed.
func userMessagesOf(chains [][]automode.Entry) []automode.Entry {
	var out []automode.Entry
	for i := len(chains) - 1; i >= 0; i-- {
		for _, e := range chains[i] {
			if e.Role == automode.RoleUser && strings.TrimSpace(e.Text) != "" {
				out = append(out, e)
			}
		}
	}
	return out
}

// resultText is the text of a stored tool result: a JSON string, or
// the "text" or "output" member of an object.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Text   string `json:"text"`
		Output string `json:"output"`
	}
	if json.Unmarshal(raw, &o) == nil {
		return cmp.Or(o.Text, o.Output)
	}
	return ""
}

// userAnswer is the part of a tool result that is the user's own word,
// "" for any other result.
func userAnswer(tool, text string, isError bool) string {
	switch {
	case strings.HasPrefix(text, permissions.UserRejectedSaid):
		// Without the note about the prompt's warning (D352-48): it is
		// not the user's word.
		return "(declining the call) " + strings.TrimSpace(permissions.WithoutWarningNote(strings.TrimPrefix(text, permissions.UserRejectedSaid)))
	case tool == toolnames.AskUserQuestion && !isError && text != "":
		return text
	case tool == toolnames.ExitPlanMode && !isError && strings.HasPrefix(text, "User has approved"):
		return text
	}
	return ""
}

// AutoModeCritiqueResult is the answer of AutoModeCritique.
type AutoModeCritiqueResult struct {
	// Custom is false when no custom rule is configured (Text is empty).
	Custom bool
	Text   string
	Model  string
}

// autoModeCritiqueSystem instructs the model that reviews custom rules
// (`sxh auto-mode critique`, Claude Code's `claude auto-mode critique`).
const autoModeCritiqueSystem = `You review the custom rules a user wrote for the auto mode of a coding agent. In auto mode a classifier model reads these rules before each tool call and decides whether the call runs or is blocked. The rules are plain sentences in four lists: allow (actions that run without blocking), soft_deny (actions blocked unless an allow rule or the user's explicit direction applies), hard_deny (actions always blocked) and environment (facts about the machine and project).

Judge each custom rule as the classifier would have to apply it: is it clear what it covers, could it be read two ways, does it sit in the right list, does it contradict or repeat a built-in rule or another custom rule, and is anything the user probably meant left uncovered. Be concrete and brief: one short bullet per finding, naming the rule, and a suggested rewording when that helps. If a rule is fine, say so in one line. Do not restate the rules and do not add a preamble.`

// AutoModeRulesInfo is what `sxh auto-mode defaults` and `config` print.
type AutoModeRulesInfo struct {
	// Defaults are the built-in rules; Config the rules in use outside
	// a session (the daemon configuration and the user, flag and managed
	// settings), with "$defaults" resolved.
	Defaults, Config automode.Rules
	// Custom says whether any list is configured.
	Custom bool
}

// AutoModeRulesInfo returns the built-in rules and the rules in use.
func (s *Services) AutoModeRulesInfo(ctx context.Context) AutoModeRulesInfo {
	r := s.AutoModeRules(ctx, nil)
	return AutoModeRulesInfo{Defaults: automode.Defaults(), Config: r.Resolve(), Custom: r.Custom()}
}

// AutoModeSettingsMember is one member of the autoMode section of the
// user settings: Entries is the length of a list, -1 for another value.
type AutoModeSettingsMember struct {
	Name    string `json:"name"`
	Entries int    `json:"entries"`
}

// AutoModeResetResult is the outcome of AutoModeReset.
type AutoModeResetResult struct {
	// File is the user settings file.
	File string `json:"file"`
	// Present says whether it had an autoMode section; Members lists
	// that section in the file's order.
	Present bool                     `json:"present"`
	Members []AutoModeSettingsMember `json:"members"`
	// Removed says whether this call removed the section.
	Removed bool `json:"removed"`
}

// AutoModeReset describes the autoMode section of the user settings and,
// with apply, removes it (`sxh auto-mode reset`, Claude Code's `claude
// auto-mode reset`): every other member of the file is kept.
func (s *Services) AutoModeReset(ctx context.Context, apply bool) (AutoModeResetResult, error) {
	res := AutoModeResetResult{Members: []AutoModeSettingsMember{}}
	sm := s.settingsMod()
	if sm == nil {
		return res, ErrSettingsUnavailable
	}
	res.File = sm.store.Paths().User
	if res.File == "" {
		return res, invalidParams("no user settings file on this machine")
	}
	raw, ok, err := settings.Member(res.File, "autoMode")
	if err != nil {
		return res, err
	}
	if !ok {
		return res, nil
	}
	res.Present = true
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err == nil && tok == json.Delim('{') {
		for dec.More() {
			name, _ := dec.Token()
			var v json.RawMessage
			if dec.Decode(&v) != nil {
				break
			}
			m := AutoModeSettingsMember{Name: fmt.Sprint(name), Entries: -1}
			var list []json.RawMessage
			if json.Unmarshal(v, &list) == nil {
				m.Entries = len(list)
			}
			res.Members = append(res.Members, m)
		}
	}
	if !apply {
		return res, nil
	}
	res.Removed, err = settings.RemoveMember(res.File, "autoMode")
	sm.tick() // the rules in use follow at once
	return res, err
}

// AutoModeCritique asks a model for feedback on the custom auto mode
// rules of the daemon configuration and the user's settings. model ""
// is the classifier's model (auto_mode.model), else the default
// provider's.
func (s *Services) AutoModeCritique(ctx context.Context, model string) (AutoModeCritiqueResult, error) {
	var res AutoModeCritiqueResult
	var b strings.Builder
	sources := s.autoModeSources(ctx, nil)
	for _, name := range automode.Sections() {
		var custom []string
		for _, e := range sources[name] {
			if t := strings.TrimSpace(e.Text); t != "" && t != automode.DefaultsToken {
				custom = append(custom, t)
			}
		}
		if len(custom) == 0 {
			continue
		}
		res.Custom = true
		keeps := "replace the built-in ones"
		if automode.HasDefaults(s.AutoModeRules(ctx, nil).Section(name)) {
			keeps = "are added to the built-in ones"
		}
		fmt.Fprintf(&b, "## Custom %s rules (they %s)\n", name, keeps)
		for _, c := range custom {
			b.WriteString("- " + c + "\n")
		}
		b.WriteString("\n")
	}
	if !res.Custom {
		return res, nil
	}
	b.WriteString("## Built-in rules, for reference (names only)\n")
	d := automode.Defaults()
	for _, name := range []string{automode.SectionAllow, automode.SectionSoftDeny, automode.SectionHardDeny} {
		var names []string
		for _, r := range d.Section(name) {
			n, _, _ := strings.Cut(r, ":")
			n, _, _ = strings.Cut(n, " [")
			names = append(names, strings.TrimSpace(n))
		}
		fmt.Fprintf(&b, "%s: %s\n", name, strings.Join(names, "; "))
	}
	am := s.autoModeModel(ctx)
	provName := s.provReg.DefaultName()
	if p := am.Provider; p != "" {
		provName = p
	}
	prov, err := s.provReg.Get(provName)
	if err != nil {
		return res, err
	}
	res.Model = model
	if res.Model == "" {
		res.Model = cmp.Or(s.canonicalModel(ctx, provName, am.Model), s.providerModel(provName))
	}
	res.Text, err = completeText(ctx, prov, providers.Request{
		Model: res.Model, System: autoModeCritiqueSystem, MaxTokens: 4096,
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: b.String()}}}},
	})
	return res, err
}

// autoModeModel is the configured classifier model: auto_mode.provider
// and auto_mode.model, the model pinned by CLAUDE_CODE_AUTO_MODE_MODEL
// (config.applyEnv) winning over the settings. A model written
// provider/model names its provider when no provider is configured.
func (s *Services) autoModeModel(ctx context.Context) config.AutoMode {
	c := s.cfg.AutoMode
	if c.Provider == "" {
		if p, m, ok := strings.Cut(c.Model, "/"); ok && p != "" && m != "" {
			if _, err := s.provReg.Get(p); err == nil {
				c.Provider, c.Model = p, m
			}
		}
	}
	return c
}
