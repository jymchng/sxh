package app

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /feedback and /bug (alias /share), as Claude Code 2.1.337's report in
// bundle mode (the mode of a gateway or a third-party provider, sxh's
// case; module @64918000): "Submit feedback / bug report" asks to
// describe the issue, how much session history to include, and for
// consent, then saves a local archive (a zip with feedback.json: the
// description, the environment, git metadata, the transcripts and recent
// errors, secrets redacted) under ~/.sxh/feedback-bundles. Nothing is
// sent anywhere. Esc records "Feedback cancelled" (system); a saved
// bundle records "Feedback bundle saved to `<path>`" (system).
//
// Claude Code's /bug offers a queue of drafted reports and /share uploads
// a conversation (Anthropic services): n/a in sxh, so /bug runs the same
// report.

// issuesURL is where sxh issues are filed (the repository in README.md).
const issuesURL = "https://github.com/jymchng/sxh/issues"

const feedbackID = "feedback"

// Claude Code 2.1.337's texts.
const (
	feedbackCancelled = "Feedback cancelled"
	feedbackTitle     = "Submit feedback / bug report"
	feedbackFooter    = "Nothing leaves this machine until you send the bundle file. Secrets (API keys, tokens, credentials) are redacted before writing."
	// feedbackSend adapts "Send this file to your Anthropic account
	// representative or attach it to your support request." (no
	// Anthropic account in sxh).
	feedbackSend = "Attach this file to your issue at " + issuesURL + "."
)

// feedbackOffVars turn /feedback and /bug off, in the order Claude
// Code names them.
var feedbackOffVars = []string{"DISABLE_FEEDBACK_COMMAND", "DISABLE_BUG_COMMAND", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"}

// feedbackScopes are the history choices (Claude Code's Kt and Ee).
var feedbackScopes = []struct{ value, label, consent string }{
	{"session", "This session only", "this session only"},
	{"day", "This session + the last 24 hours", "this session + this project’s other sessions from the last 24 hours"},
	{"week", "This session + the last 7 days", "this session + this project’s other sessions from the last 7 days"},
}

func init() {
	for _, c := range []struct{ name, desc string }{
		{"feedback", "Submit feedback about sxh"},
		{"bug", "Report a bug or share your session"},
	} {
		c := c
		cmd := &commands.Command{
			Name: c.name, ArgHint: "[report]", Description: c.desc,
			Run: func(h commands.Host, args string) tea.Cmd {
				m := modelOf(h)
				if m == nil {
					return nil
				}
				// Claude Code 2.1.339: "/feedback has been disabled via
				// the DISABLE_FEEDBACK_COMMAND environment variable"
				// (the command stays listed; /bug the same, and
				// DISABLE_BUG_COMMAND too). 2.1.351 (live, 2026-12-20,
				// captures/cc-2.1.351/close351): then
				// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC, the first
				// that is set being the one named.
				for _, n := range feedbackOffVars {
					if m.ccEnvTrue(n) {
						text := "/" + c.name + " has been disabled via the " + n + " environment variable"
						return m.record(c.name, args, text, recUser, toastFallback(text, 6*time.Second))
					}
				}
				m.openedBy(feedbackID, c.name, args)
				return m.Push(m.newFeedback(c.name, strings.TrimSpace(args)))
			},
		}
		if c.name == "bug" {
			cmd.Aliases = []string{"share"}
		}
		commands.Register(cmd)
	}
	recordOnClose(feedbackID, func(_ *Model, _ *dialogOpener, toast string) (string, recOpts, bool) {
		if toast == "" {
			return "", 0, false
		}
		return toast, recSystem, true
	})
	keymap.RegisterContext(feedbackContext, keymap.Global)
	for _, b := range []struct {
		keys string
		a    keymap.Action
	}{
		{"up", keymap.SelectPrev}, {"down", keymap.SelectNext},
		{"enter", keymap.SelectAccept}, {"esc", keymap.SelectCancel},
	} {
		keymap.RegisterBinding(keymap.Binding{Context: feedbackContext, Keys: b.keys, Action: b.a})
	}
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(feedbackSaved); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(feedbackSaved)
				if d, ok := m.dlg.Get(feedbackID).(*feedbackDialog); ok && d == r.d {
					d.saved(r)
				}
				return nil
			}
		}
		return nil
	})
}

const feedbackContext keymap.Context = "feedback"

// feedback stages.
const (
	fbInput = iota
	fbScope
	fbConsent
	fbSaving
	fbDone
)

// feedbackDialog is the report.
type feedbackDialog struct {
	m       *Model
	command string
	stage   int
	text    string
	err     string
	scope   int
	consent int // 0 edit, 1 save
	git     string
	path    string
	refID   string
	problem string
}

func (m *Model) newFeedback(command, initial string) *feedbackDialog {
	d := &feedbackDialog{m: m, command: command, text: initial, consent: 0}
	d.git = gitMetadata(m.s.Info().WorkspacePath)
	return d
}

func (d *feedbackDialog) ID() string                   { return feedbackID }
func (d *feedbackDialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *feedbackDialog) Modal() bool                  { return true }
func (d *feedbackDialog) Contexts() []keymap.Context   { return []keymap.Context{feedbackContext} }
func (d *feedbackDialog) Sync(dialogs.Env, state.Change) tea.Cmd {
	return nil
}

func (d *feedbackDialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.SelectCancel || a == keymap.AppEscape {
		if d.stage == fbDone {
			return true, d.closeDone()
		}
		return true, dialogs.Close(feedbackID, feedbackCancelled)
	}
	switch d.stage {
	case fbInput:
		if a == keymap.SelectAccept {
			if strings.TrimSpace(d.text) == "" {
				d.err = "Describe the issue first."
				return true, nil
			}
			d.err = ""
			d.stage = fbScope
		}
	case fbScope:
		switch a {
		case keymap.SelectPrev:
			d.scope = max(d.scope-1, 0)
		case keymap.SelectNext:
			d.scope = min(d.scope+1, len(feedbackScopes)-1)
		case keymap.SelectAccept:
			d.stage = fbConsent
		}
	case fbConsent:
		switch a {
		case keymap.SelectPrev:
			d.consent = 0
		case keymap.SelectNext:
			d.consent = 1
		case keymap.SelectAccept:
			if d.consent == 0 {
				d.stage = fbInput
				return true, nil
			}
			d.stage = fbSaving
			return true, d.m.saveFeedbackBundle(d)
		}
	case fbDone:
		if a == keymap.SelectAccept {
			return true, d.closeDone()
		}
	}
	return true, nil
}

func (d *feedbackDialog) closeDone() tea.Cmd {
	text := "Feedback bundle saved to `" + d.path + "`"
	if d.problem != "" {
		text += ". " + d.problem
	}
	return dialogs.Close(feedbackID, text)
}

func (d *feedbackDialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	switch d.stage {
	case fbInput:
		switch {
		case msg.Code == tea.KeyBackspace:
			if r := []rune(d.text); len(r) > 0 {
				d.text = string(r[:len(r)-1])
			}
		case msg.Code == tea.KeyEnter || (msg.Code == 'j' && msg.Mod&tea.ModCtrl != 0):
			d.text += "\n" // Shift+Enter or Ctrl+J: a new line
		case msg.Code == tea.KeySpace:
			d.text += " "
		case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
			d.text += term.Sanitize(msg.Text, term.Inline)
		default:
			return true, nil
		}
		if d.err == "Describe the issue first." {
			d.err = ""
		}
	case fbConsent:
		if msg.Code == tea.KeyLeft {
			d.stage = fbScope
		}
	case fbDone:
		// Typing over the result closes it (Claude Code's onTypedOver).
		if msg.Text != "" {
			return true, d.closeDone()
		}
	}
	return true, nil
}

// Paste types into the description.
func (d *feedbackDialog) Paste(text string) bool {
	if d.stage == fbInput {
		d.text += term.Sanitize(text, term.ToolOutput)
	}
	return true
}

// feedbackSaved is the outcome of writing the bundle.
type feedbackSaved struct {
	d       *feedbackDialog
	path    string
	refID   string
	problem string
	err     error
}

func (d *feedbackDialog) saved(r feedbackSaved) {
	if r.err != nil {
		d.stage = fbInput
		d.err = "Couldn't save the feedback bundle to disk: " + r.err.Error()
		return
	}
	d.stage, d.path, d.refID, d.problem = fbDone, r.path, r.refID, r.problem
}

func (d *feedbackDialog) hint() string {
	switch d.stage {
	case fbInput:
		return "enter to continue · esc to cancel"
	case fbConsent:
		return "← to go back · esc to cancel"
	case fbDone:
		return "esc to close"
	}
	return "esc to cancel"
}

func (d *feedbackDialog) lines(env dialogs.Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	out := []string{kit.Title(env, feedbackTitle), ""}
	switch d.stage {
	case fbInput:
		out = append(out, "  Describe the issue")
		for _, l := range strings.Split(d.text+"▏", "\n") {
			out = append(out, "  "+th.Render(theme.Suggestion, "│ ")+term.Truncate(l, max(w-6, 4)))
		}
		if d.err != "" {
			out = append(out, kit.Para(env, d.err, w, 2, theme.Error)...)
			if d.err != "Describe the issue first." {
				out = append(out, kit.Para(env, "Edit and press Enter to retry, or Esc to cancel", w, 2, theme.Subtle)...)
			}
		}
	case fbScope:
		out = append(out, "  How much session history should we include?", "")
		for i, s := range feedbackScopes {
			row := strconv.Itoa(i+1) + ". " + s.label
			if i == d.scope {
				out = append(out, "  "+th.Render(theme.Suggestion, g.Prompt+" "+row))
			} else {
				out = append(out, "    "+row)
			}
		}
	case fbConsent:
		out = append(out, "  An archive will be saved to disk containing:")
		desc := strings.Join(strings.Fields(d.text), " ")
		item := func(label, value string) {
			lines := term.Wrap(label+value, max(w-8, 10))
			for i, l := range lines {
				if i == 0 {
					out = append(out, "    "+l)
				} else {
					out = append(out, "      "+l)
				}
			}
		}
		item("- Your feedback / bug description: ", term.Truncate(desc, max(2*(w-8)-36, 8)))
		item("- Environment info: ", runtime.GOOS+", "+feedbackTerminal(d.m.o.Term)+", v"+d.m.o.Version)
		if d.git != "" {
			item("- Git repo metadata: ", d.git)
		}
		item("- Session transcript: ", feedbackScopes[d.scope].consent)
		item("- Recent error messages: ", "up to the last 100 since you launched sxh (may include file paths)")
		out = append(out, "")
		out = append(out, kit.Para(env, feedbackFooter, w, 2, theme.Subtle)...)
		out = append(out, "")
		for i, l := range []string{"No, edit the report", "Yes, save it"} {
			if i == d.consent {
				out = append(out, "  "+th.Render(theme.Suggestion, g.Prompt+" "+l))
			} else {
				out = append(out, "    "+l)
			}
		}
	case fbSaving:
		out = append(out, "  Saving bundle"+g.Ellipsis)
	case fbDone:
		out = append(out, "  "+th.Render(theme.Success, g.Check+" Feedback bundle saved"), "")
		out = append(out, "  Bundle: "+kit.Dim(env, d.path), "  Reference ID: "+kit.Dim(env, d.refID))
		if d.problem != "" {
			out = append(out, "")
			out = append(out, kit.Para(env, d.problem, w, 2, theme.Text)...)
		}
		out = append(out, "")
		out = append(out, kit.Para(env, feedbackSend, w, 2, theme.Text)...)
		out = append(out, "", "  "+th.Render(theme.Suggestion, g.Prompt+" Close"))
	}
	return out
}

func (d *feedbackDialog) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: d.hint()}.Height(len(d.lines(env, w)))
}

func (d *feedbackDialog) View(env dialogs.Env, w, h int) []string {
	return dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: d.hint()}.Render(env, d.lines(env, w), w, h)
}

// feedbackTerminal is Claude Code's env.terminal: the terminal program.
func feedbackTerminal(t term.Caps) string {
	env := t.Env
	if env == nil {
		env = os.LookupEnv
	}
	for _, k := range []string{"TERM_PROGRAM", "TERMINAL_EMULATOR", "TERM"} {
		if v, ok := env(k); ok && v != "" {
			return v
		}
	}
	return "unknown"
}

// gitRun runs git in dir (tests replace it).
var gitRun = func(dir string, args ...string) (string, error) {
	if dir == "" {
		return "", errors.New("no workspace")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "git", args...) //nolint:gosec // fixed git arguments
	c.Dir = dir
	out, err := c.Output()
	return strings.TrimSpace(string(out)), err
}

// gitMetadata is Claude Code's "Git repo metadata" line: the branch, the
// short commit, the remote, ", not synced" and ", has local changes"
// ("" outside a repository).
func gitMetadata(dir string) string {
	branch, err := gitRun(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || branch == "" {
		return ""
	}
	s := branch
	if h, err := gitRun(dir, "rev-parse", "HEAD"); err == nil && len(h) >= 7 {
		s += ", " + h[:7]
	}
	if r, err := gitRun(dir, "remote", "get-url", "origin"); err == nil && r != "" {
		s += " @ " + redactSecrets(r)
	}
	if on, err := gitRun(dir, "branch", "-r", "--contains", "HEAD"); err != nil || on == "" {
		s += ", not synced"
	}
	if st, err := gitRun(dir, "status", "--porcelain"); err == nil && st != "" {
		s += ", has local changes"
	}
	return s
}

// feedbackHome is the directory of the bundles: ~/.sxh/feedback-bundles
// (Claude Code's ~/.claude/feedback-bundles), next to the state files.
func (m *Model) feedbackHome() string {
	if m.o.HistoryPath != "" {
		return filepath.Join(filepath.Dir(m.o.HistoryPath), sxhhome.FeedbackDir)
	}
	if l := sxhhome.Default(); l.Valid() {
		return filepath.Join(l.Root, sxhhome.FeedbackDir)
	}
	return ""
}

// saveFeedbackBundle gathers the report (the conversation of this
// session and, by scope, of the project's other recent sessions) and
// writes the archive.
func (m *Model) saveFeedbackBundle(d *feedbackDialog) tea.Cmd {
	if m.s.HasOlder() {
		// The errors of every turn of the session: the older turns are
		// read first (PERF-HIST-06).
		return m.whenHistory(func(m *Model) tea.Cmd { return m.saveFeedbackBundle(d) })
	}
	dir := m.feedbackHome()
	scope := feedbackScopes[d.scope].value
	payload := map[string]any{
		"description": d.text, "surface": "cli", "scope": scope,
		"platform": runtime.GOOS, "terminal": feedbackTerminal(m.o.Term), "version": m.o.Version,
		"daemon_version": m.o.Caps.Version, "session_id": m.sid(), "model": m.s.Model(), "provider": m.s.Provider(),
		"git": d.git, "errors": m.feedbackErrors(),
	}
	link, ctx, sid, ws, now := m.o.Link, m.ctx, m.sid(), m.s.Info().WorkspacePath, m.now
	return func() tea.Msg {
		problem := ""
		items, err := feedbackTranscript(ctx, link, sid)
		if err != nil {
			problem = "The session transcript couldn't be read in full, so the bundle is missing some or all of it."
		}
		payload["transcript"] = items
		if scope != "session" {
			since := now.Add(-24 * time.Hour)
			if scope == "week" {
				since = now.Add(-7 * 24 * time.Hour)
			}
			payload["recent_session_transcripts"] = feedbackRecent(ctx, link, sid, ws, since)
		}
		if dir == "" {
			return feedbackSaved{d: d, err: errors.New("no state directory")}
		}
		path, ref, err := writeFeedbackZip(dir, now, payload)
		return feedbackSaved{d: d, path: path, refID: ref, problem: problem, err: err}
	}
}

// feedbackErrors are the recent error messages: the errors of this
// session's turns, up to the last 100.
func (m *Model) feedbackErrors() []string {
	var out []string
	for _, t := range m.s.Turns() {
		if t.Error != "" {
			out = append(out, redactSecrets(t.Error))
		}
	}
	if len(out) > 100 {
		out = out[len(out)-100:]
	}
	return out
}

type feedbackLink interface {
	Call(ctx context.Context, method string, params, result any) error
}

// feedbackTranscript reads a session's conversation, redacted.
func feedbackTranscript(ctx context.Context, link feedbackLink, sid string) ([]any, error) {
	var out []any
	after := int64(0)
	for {
		var page struct {
			Items []json.RawMessage `json:"items"`
		}
		err := link.Call(ctx, "conversation.list", map[string]any{"session_id": sid, "after_seq": after, "limit": 500}, &page)
		if err != nil {
			return out, err
		}
		for _, raw := range page.Items {
			var v any
			if json.Unmarshal(raw, &v) == nil {
				out = append(out, redactValue(v))
			}
			var it struct {
				Seq int64 `json:"seq"`
			}
			if json.Unmarshal(raw, &it) == nil && it.Seq > after {
				after = it.Seq
			}
		}
		if len(page.Items) < 500 {
			return out, nil
		}
	}
}

// feedbackRecent reads the project's other sessions updated since.
func feedbackRecent(ctx context.Context, link feedbackLink, sid, ws string, since time.Time) map[string][]any {
	var r struct {
		Sessions []state.SessionInfo `json:"sessions"`
	}
	out := map[string][]any{}
	if link.Call(ctx, "session.list", map[string]any{"limit": 500}, &r) != nil {
		return out
	}
	for _, s := range r.Sessions {
		if s.ID == sid || s.WorkspacePath != ws || s.UpdatedAt.Before(since) {
			continue
		}
		if items, err := feedbackTranscript(ctx, link, s.ID); err == nil {
			out[s.ID] = items
		}
	}
	return out
}

// writeFeedbackZip writes <dir>/sxh-<YYYYMMDD-HHMMSS>-<6 hex>.zip with
// feedback.json ({"content": "<the report as JSON>"}), as Claude Code's
// cc-… bundle; the reference ID is the file's base name.
func writeFeedbackZip(dir string, now time.Time, payload map[string]any) (string, string, error) {
	var b [3]byte
	_, _ = rand.Read(b[:])
	ref := "sxh-" + now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
	path := filepath.Join(dir, ref+".zip")
	content, err := json.Marshal(payload)
	if err != nil {
		return "", "", err
	}
	doc, _ := json.Marshal(map[string]string{"content": string(content)})
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", "", err
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("feedback.json")
	if err == nil {
		_, err = w.Write(doc)
	}
	err = errors.Join(err, zw.Close(), f.Close())
	if err != nil {
		_ = os.Remove(path)
		return "", "", err
	}
	return path, ref, nil
}

// Secret redaction (Claude Code's redactTokens and credential keys): a
// credential-looking key's value, and token-shaped strings, become
// "[REDACTED]".
var (
	secretKey      = regexp.MustCompile(`(?i)(api[_-]?key|secret|token|password|passwd|credential|authorization|private[_-]?key|access[_-]?key|cookie)`)
	secretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
		regexp.MustCompile(`\b(sk|rk|pk)-[A-Za-z0-9_-]{16,}`),
		regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),
		regexp.MustCompile(`\bA(KIA|SIA)[A-Z0-9]{16}\b`),
		regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{30,}`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
		regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{12,}`),
		regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`),
		regexp.MustCompile(`(?i)\b([A-Z0-9_]*(API_KEY|SECRET|TOKEN|PASSWORD)[A-Z0-9_]*)\s*[=:]\s*["']?[^\s"']{6,}`),
	}
)

func redactSecrets(s string) string {
	for _, re := range secretPatterns {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			if strings.HasPrefix(m, "://") {
				return "://[REDACTED]@"
			}
			if i := strings.IndexAny(m, "=:"); i > 0 && re == secretPatterns[len(secretPatterns)-1] {
				return m[:i+1] + "[REDACTED]"
			}
			return "[REDACTED]"
		})
	}
	return s
}

func redactValue(v any) any {
	switch x := v.(type) {
	case string:
		return redactSecrets(x)
	case []any:
		for i := range x {
			x[i] = redactValue(x[i])
		}
		return x
	case map[string]any:
		for k, val := range x {
			if _, isObj := val.(map[string]any); !isObj && secretKey.MatchString(k) && k != "tokens" && !strings.HasSuffix(k, "_tokens") {
				if s, ok := val.(string); ok && s != "" {
					x[k] = "[REDACTED]"
					continue
				}
			}
			x[k] = redactValue(val)
		}
		return x
	}
	return v
}
