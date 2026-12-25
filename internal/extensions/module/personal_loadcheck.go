package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/settings"
)

// The load check of the person's own settings under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (Claude Code 2.1.337 `xQs`,
// `fcd`, `PHe`, near byte 143625977). In such a session the person's
// own hooks and permission rules are the person's guard: where the user
// settings file did not load what could block or ask, the session stops
// (every prompt and every tool call is refused, with what to fix), and
// where its hooks are only switched off it says so once.
//
// Built from what sxh's settings loader reports (settings.Diagnostic of
// the user scope, hooks.LoadSettingsFile). Not built, for want of the
// state in sxh: Claude Code's check of a project "disableAllHooks"
// while a managed settings source cannot be read (`Ixn`), its cowork
// settings file (`z1r`), and "restricted mode" as the reason user
// settings are left out.

const (
	loadClear  = ""
	loadStop   = "stop"
	loadNotice = "notice"
)

type loadCheck struct {
	kind string
	text string
	// forModel is a note for the model that goes with a notice
	// (CLAUDE_CODE_PERSONAL_HOOKS_OFF).
	forModel string
	// stands: the notice is about hooks that are switched off; "mode"
	// when a mode of the session does it.
	stands string
}

// personalFix is CLAUDE_CODE_PERSONAL_CONFIG_FIX (`d6t`): what the
// program that started the session tells the person to do, at most 300
// characters and no control characters; "" when unset or unusable.
func personalFix(lookup func(string) (string, bool)) string {
	v, _ := lookup("CLAUDE_CODE_PERSONAL_CONFIG_FIX")
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 300 {
		return ""
	}
	for _, r := range v {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return ""
		}
	}
	return v
}

// personalHooksOff is CLAUDE_CODE_PERSONAL_HOOKS_OFF (`Z6d`): "" when
// unset or a "no" value, else "retry", "fix", "launch" or "host".
func personalHooksOff(lookup func(string) (string, bool)) string {
	v, _ := lookup("CLAUDE_CODE_PERSONAL_HOOKS_OFF")
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "", "none", "0", "false", "no", "off":
		return ""
	case "retry", "fix", "launch":
		return v
	}
	return "host"
}

var (
	hooksOffText = map[string]string{
		"retry": "Your own Claude Code hooks aren't running in this session: setting them up did not finish. Start a new session to try again.",
		"host":  "Your own Claude Code hooks aren't running in this session: the program that started Claude Code kept them out. If a new session doesn't bring them back, ask whoever runs these sessions.",
	}
	hooksOffForModel = map[string]string{
		"retry": "Claude Code adds this note, not the user: the user's own Claude Code hooks are not running in this session, because setting them up did not finish. Tell the user this in one short sentence in your next reply, and that starting a new session tries again.",
		"fix":   "Claude Code adds this note, not the user: the user's own Claude Code hooks are not running in this session, because something in their own files needs a change. Tell the user this in one short sentence in your next reply, and that the notice from the program that started this session says what to change.",
		"host":  "Claude Code adds this note, not the user: the user's own Claude Code hooks are not running in this session, because the program that started Claude Code kept them out. Tell the user this in one short sentence in your next reply, and that a new session may bring them back.",
	}
)

// loadProblem is one line of a stop or a notice.
type loadProblem struct{ path, message string }

// loadProblems is Claude Code's `w_t`: at most ten lines.
func loadProblems(ps []loadProblem) string {
	var lines []string
	for i, p := range ps {
		if i == 10 {
			lines = append(lines, fmt.Sprintf("- and %d more problems in the file", len(ps)-10))
			break
		}
		path := p.path
		if path == "" {
			path = "(whole file)"
		}
		lines = append(lines, "- "+path+": "+validEventsCut(p.message))
	}
	return strings.Join(lines, "\n")
}

// validEventsCut drops the list of valid events or types that ends a
// message (`j1r`).
func validEventsCut(msg string) string {
	for _, mark := range []string{" Valid events: ", " Valid types: "} {
		if i := strings.Index(msg, mark); i >= 0 {
			return msg[:i]
		}
	}
	return msg
}

// loadStopText is `RHe`.
func loadStopText(because string, ps []loadProblem, fix string) string {
	list := "."
	if len(ps) > 0 {
		list = ":\n" + loadProblems(ps)
	}
	return "Claude Code is blocking every prompt and tool call in this session because " + because + list + "\n" + fix +
		" (This check is on because the session was started with CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG set.)"
}

// blockingHookEvents is Claude Code's `VJ`: the events whose hooks can
// block or ask.
var blockingHookEvents = map[string]bool{
	hooks.PreToolUse: true, hooks.PermissionRequest: true, hooks.PreSkillShellCommand: true,
	hooks.PreModelSwitch: true, hooks.UserPromptSubmit: true, hooks.UserPromptExpansion: true,
	hooks.ConfigChange: true, hooks.Elicitation: true, hooks.ElicitationResult: true,
	hooks.PostToolBatch: true, hooks.TaskCreated: true, hooks.PreCompact: true,
}

// mustSucceedEvents are the events of `ULe` in Claude Code's order.
var mustSucceedEvents = []string{hooks.PreToolUse, hooks.PermissionRequest, hooks.PreModelSwitch, hooks.UserPromptSubmit, hooks.UserPromptExpansion, hooks.PreSkillShellCommand}

func hooksKey(key string) bool { return key == "hooks" || strings.HasPrefix(key, "hooks.") }

// blockingHooksKey reports a diagnostic path of a hook of a blocking
// event (`U1r`): "hooks.<Event>" or "hooks.<Event>.<n>...".
func blockingHooksKey(key string) bool {
	rest, ok := strings.CutPrefix(key, "hooks.")
	if !ok {
		return false
	}
	for ev := range blockingHookEvents {
		if strings.EqualFold(rest, ev) {
			return true
		}
		if tail, ok := strings.CutPrefix(rest, ev+"."); ok && tail != "" && tail[0] >= '0' && tail[0] <= '9' {
			return true
		}
	}
	return false
}

// userFileHooks reads the hooks object of the user settings file as it
// is written: whether it has any hook, whether the file sets
// disableAllHooks, and the hooks of the must-succeed events that are
// neither command nor http hooks (`G1r`).
func userFileHooks(raw []byte) (has, disableAll bool, wrongType []loadProblem) {
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type string `json:"type"`
			} `json:"hooks"`
		} `json:"hooks"`
		DisableAllHooks bool `json:"disableAllHooks"`
	}
	// A value of another shape fails the whole decode: the loader's
	// diagnostics report it.
	_ = json.Unmarshal(raw, &doc)
	for _, groups := range doc.Hooks {
		for _, g := range groups {
			has = has || len(g.Hooks) > 0
		}
	}
	for _, ev := range mustSucceedEvents {
		for i, g := range doc.Hooks[ev] {
			for j, h := range g.Hooks {
				if h.Type != "command" && h.Type != "http" && h.Type != "" {
					wrongType = append(wrongType, loadProblem{fmt.Sprintf("hooks.%s.%d.hooks.%d", ev, i, j), "is a " + h.Type + " hook"})
				}
			}
		}
	}
	return has, doc.DisableAllHooks, wrongType
}

// hooksOffReason is why the hooks of the user's file do not run in the
// session, with the way to turn them back on when the person has one
// (`q1r`); ok false when they run.
func (m *Module) hooksOffReason(ctx context.Context, sessionID string, sel mcpSel, fileDisables bool) (why, fix, stands string, ok bool) {
	s := m.sessionSettings(ctx, sessionID)
	managed := func(key string) bool {
		if s == nil {
			return false
		}
		e := s.Entry(key)
		return e != nil && e.ByScope[settings.ScopeManaged] == true
	}
	switch {
	case managed(keyDisableAllHooks):
		return `your organization's managed settings set "disableAllHooks"`, "", "true", true
	case managed(keyAllowManagedHooksOnly):
		return "your organization's managed settings allow only managed hooks", "", "true", true
	case s.StrictPluginOnly(settings.StrictHooks):
		return "your organization's managed settings allow hooks only from plugins", "", "true", true
	case sel.reduced == application.ReducedBare:
		return "this session runs in bare mode", "restart without --bare", "mode", true
	case sel.reduced == application.ReducedSafe:
		return "this session runs in safe mode", "restart without --safe-mode", "mode", true
	}
	if s != nil && hooksOffBy(s) == "settings" {
		if fileDisables {
			return `this file sets "disableAllHooks"`, "remove it from the file and start a new session", "true", true
		}
		if e := s.Entry(keyDisableAllHooks); e != nil && e.ByScope[settings.ScopeFlag] == true {
			return `the settings file Claude Code was started with (--settings) sets "disableAllHooks"`, "", "true", true
		}
		return "another settings file turns all hooks off", "", "true", true
	}
	return "", "", "", false
}

// hooksOffNotice is `AHe`: nothing to say when the file has no hooks.
func hooksOffNotice(file string, hasHooks bool, why, fix, stands string) loadCheck {
	if !hasHooks {
		return loadCheck{}
	}
	text := "The hooks in " + file + " aren't running in this session because " + why + "."
	if fix != "" {
		text += " To run them, " + fix + "."
	}
	return loadCheck{kind: loadNotice, text: text, stands: stands}
}

// personalLoadCheck is the check for a session ("" kind: nothing to
// say). lookup reads the session's environment.
func (m *Module) personalLoadCheck(ctx context.Context, sessionID string, lookup func(string) (string, bool)) loadCheck {
	if !m.restrictPersonal(ctx, sessionID) {
		return loadCheck{}
	}
	file := settings.ResolvePaths().User
	if file == "" {
		return loadCheck{}
	}
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return loadCheck{}
	}
	sel, _ := selOf(sess.Config)
	raw, readErr := os.ReadFile(file)
	hasHooks, fileDisables, wrongType := userFileHooks(raw)
	base := m.loadCheckOf(ctx, sessionID, sel, file, raw, readErr, hasHooks, fileDisables, wrongType, personalFix(lookup))
	// CLAUDE_CODE_PERSONAL_HOOKS_OFF (`fcd`): the program that started
	// the session says the person's hooks are out, and why.
	off := personalHooksOff(lookup)
	if base.kind == loadStop || off == "" {
		return base
	}
	if off == "launch" && base.stands == "mode" {
		return loadCheck{kind: loadNotice, text: base.text}
	}
	text := hooksOffText[off]
	if off == "launch" {
		fix := "Start a new session without that mode to use them."
		switch sel.reduced {
		case application.ReducedBare:
			fix = "To use them, restart without --bare."
		case application.ReducedSafe:
			fix = "To use them, restart without --safe-mode."
		}
		text = "Your own Claude Code hooks aren't running in this session: it was started in a mode that leaves out your own settings and hooks. " + fix
	}
	if base.stands != "" {
		if text == "" {
			text = base.text
		} else {
			text += "\n" + base.text
		}
	}
	out := loadCheck{kind: loadNotice, text: text}
	if off != "launch" {
		out.forModel = hooksOffForModel[off]
	}
	return out
}

func (m *Module) loadCheckOf(ctx context.Context, sessionID string, sel mcpSel, file string, raw []byte, readErr error, hasHooks, fileDisables bool, wrongType []loadProblem, fix string) loadCheck {
	const fixFile = "Fix the file, then start a new session."
	orFix := func(s string) string {
		if fix != "" {
			return fix
		}
		return s
	}
	if sel.noUserSettings {
		return hooksOffNotice(file, hasHooks, "this session's settings sources leave out user settings", "", "mode")
	}
	if os.IsNotExist(readErr) {
		return loadCheck{}
	}
	var diags []settings.Diagnostic
	if s := m.sessionSettings(ctx, sessionID); s != nil {
		for _, d := range s.Diagnostics {
			if d.Scope == settings.ScopeUser && d.Kind == settings.KindValidation && d.File == file {
				diags = append(diags, d)
			}
		}
	}
	// The whole file did not load.
	var whole []loadProblem
	if readErr != nil {
		whole = append(whole, loadProblem{"", readErr.Error()})
	} else if !json.Valid(raw) && len(strings.TrimSpace(string(raw))) > 0 {
		msg := "is not valid JSON"
		for _, d := range diags {
			if d.Key == "" && d.Severity == settings.SeverityError {
				msg = d.Message
				break
			}
		}
		whole = append(whole, loadProblem{"", msg})
	}
	if len(whole) > 0 {
		return loadCheck{kind: loadStop, text: loadStopText("your user settings file "+file+" has errors, so none of its hooks or permission rules are in effect", whole, fixFile)}
	}
	// Rules and hooks that could block or ask, and did not load.
	var rules, guards, others []loadProblem
	seen := map[string]bool{}
	add := func(list *[]loadProblem, p loadProblem) {
		if k := p.path + "\x00" + p.message; !seen[k] {
			seen[k] = true
			*list = append(*list, p)
		}
	}
	for _, d := range diags {
		switch {
		case (d.Key == "permissions.deny" || d.Key == "permissions.ask" || strings.HasPrefix(d.Key, "permissions.deny.") || strings.HasPrefix(d.Key, "permissions.ask.")) && !m.managedRulesOnly(ctx, sessionID):
			add(&rules, loadProblem{d.Key, d.Message})
		case blockingHooksKey(d.Key):
			add(&guards, loadProblem{d.Key, d.Message})
		case hooksKey(d.Key):
			add(&others, loadProblem{d.Key, d.Message})
		}
	}
	why, offFix, stands, off := m.hooksOffReason(ctx, sessionID, sel, fileDisables)
	if !off {
		// The hook loader's own word: an entry of a guard event that
		// does not fit is an error for the file's hooks, the others are
		// warnings.
		_, warnings, err := hooks.LoadSettingsFile(file, "user")
		if err != nil && len(guards) == 0 {
			add(&guards, loadProblem{"hooks", strings.TrimPrefix(err.Error(), file+": ")})
		}
		if len(guards) == 0 && len(others) == 0 {
			for _, w := range warnings {
				add(&others, loadProblem{"hooks", w})
			}
		}
	} else {
		guards, others = nil, nil
	}
	if len(rules) > 0 || len(guards) > 0 {
		what := "rules and hooks"
		switch {
		case len(guards) == 0:
			what = "rules"
		case len(rules) == 0:
			what = "hooks"
		}
		return loadCheck{kind: loadStop, text: loadStopText("these "+what+" in "+file+" have errors and did not load, so they can't block or ask about anything", append(rules, guards...), orFix(fixFile))}
	}
	if off {
		return hooksOffNotice(file, hasHooks, why, offFix, stands)
	}
	if len(wrongType) > 0 {
		events := strings.Join(mustSucceedEvents[:len(mustSucceedEvents)-1], ", ") + " or " + mustSucceedEvents[len(mustSucceedEvents)-1]
		end := "Change them to command or http hooks or move them to another event, then start a new session."
		if fix != "" {
			end = "Change them to command or http hooks or move them to another event. " + fix
		}
		return loadCheck{kind: loadStop, text: loadStopText("these hooks in "+file+" are on "+events+", where only command and http hooks are allowed in this session", wrongType, end)}
	}
	if len(others) > 0 {
		text := "Some hooks in " + file + " have errors and won't run in this session. Your other hooks and settings still apply. To use them, fix these and start a new session:\n" + loadProblems(others)
		if fix != "" {
			text = "Some hooks in " + file + " have errors and won't run in this session. Your other hooks and settings still apply. The hooks with errors:\n" + loadProblems(others) + "\n" + fix
		}
		return loadCheck{kind: loadNotice, text: text}
	}
	return loadCheck{}
}

// sessionLookup reads the two variables that go with the restriction
// for a session: the session's own keys (which the client sets from the
// environment it was started in; a subagent reads its root session's),
// then the daemon's environment.
func (m *Module) sessionLookup(ctx context.Context, sessionID string) func(string) (string, bool) {
	keys := map[string]string{
		"CLAUDE_CODE_PERSONAL_CONFIG_FIX": application.ConfigPersonalConfigFix,
		"CLAUDE_CODE_PERSONAL_HOOKS_OFF":  application.ConfigPersonalHooksOff,
	}
	cfg := map[string]string{}
	for id, depth := sessionID, 0; id != "" && depth < 16; depth++ {
		sess, err := m.app.SessionGet(ctx, id)
		if err != nil {
			break
		}
		for _, k := range keys {
			if cfg[k] == "" {
				cfg[k] = sess.Config[k]
			}
		}
		id = sess.ParentSessionID
	}
	return func(name string) (string, bool) {
		if k, ok := keys[name]; ok && cfg[k] != "" {
			return cfg[k], true
		}
		return envx.Lookup(name)
	}
}

// personalStop is the refusal of a prompt or a tool call while the load
// check stops the session ("" when it does not).
func (m *Module) personalStop(ctx context.Context, sessionID string) string {
	if c := m.personalLoadCheck(ctx, sessionID, m.sessionLookup(ctx, sessionID)); c.kind == loadStop {
		return c.text
	}
	return ""
}

// personalStopReason is the decision reason of a refused tool call
// (`PHe`).
const personalStopReason = "A problem with your own settings or hooks is blocking tool calls"

// loadCheckTurn applies the check to a prompt: a stop refuses it; a
// notice is shown once in the session, as a hook's message from
// "Claude Code" on UserPromptSubmit, and its note for the model goes
// with the prompt.
func (m *Module) loadCheckTurn(ctx context.Context, t application.TurnStart) (dec application.TurnStartDecision, stop bool) {
	if t.Source != application.SourceUser && t.Source != "" {
		return dec, false
	}
	c := m.personalLoadCheck(ctx, t.SessionID, m.sessionLookup(ctx, t.SessionID))
	switch c.kind {
	case loadStop:
		return application.TurnStartDecision{Block: true, Reason: c.text}, true
	case loadNotice:
		m.mu.Lock()
		if m.loadNoticed == nil {
			m.loadNoticed = map[string]bool{}
		}
		seen := m.loadNoticed[t.SessionID]
		m.loadNoticed[t.SessionID] = true
		m.mu.Unlock()
		if seen {
			return dec, false
		}
		if c.text != "" {
			m.hookRow(ctx, hookRun{log: t.SessionID, turnID: t.TurnID}, map[string]any{
				"subtype": RowHookSystemMessage, "hook_name": "Claude Code", "hook_event": hooks.UserPromptSubmit,
				"text": "Claude Code says: " + c.text, "content": c.text,
			})
		}
		dec.AdditionalContext = c.forModel
	}
	return dec, false
}
