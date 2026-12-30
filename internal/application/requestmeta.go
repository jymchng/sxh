package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// What Claude Code adds to a Messages request about the installation
// and the session, filled here for every model call:
//
//   - Request.Metadata (OWN-031, D346-03): the members of
//     metadata.user_id. The Anthropic adapter sends them through an LLM
//     gateway only, never to api.anthropic.com (owner decision
//     2026-12-10).
//   - Request.Safeguards (OWN-030): in auto mode, the classifier context
//     of the "safeguards" field that goes with the afk-mode beta.

// RequestMetaModuleName is the module's name.
const RequestMetaModuleName = "request_metadata"

func init() {
	RegisterModule(RequestMetaModuleName, func() Module { return &requestMetaModule{} })
}

type requestMetaModule struct {
	s *Services

	mu       sync.Mutex
	deviceID string
}

func (*requestMetaModule) Name() string                  { return RequestMetaModuleName }
func (*requestMetaModule) Recover(context.Context) error { return nil }
func (*requestMetaModule) Close(context.Context) error   { return nil }

func (m *requestMetaModule) Init(s *Services) error {
	m.s = s
	s.AddHooks(&agent.Hooks{BeforeModelCall: []func(context.Context, *agent.CallState) error{m.beforeCall}})
	return nil
}

func (s *Services) requestMeta() *requestMetaModule {
	m, _ := s.Module(RequestMetaModuleName).(*requestMetaModule)
	return m
}

func (m *requestMetaModule) beforeCall(ctx context.Context, cs *agent.CallState) error {
	sess, err := m.s.SessionGet(ctx, cs.SessionID)
	if err != nil {
		return nil
	}
	if cs.Request.Metadata == nil {
		cs.Request.Metadata = m.metadata(sess)
	}
	if cs.Request.AutoMode && !cs.Request.Subagent && len(cs.Request.Tools) > 0 && cs.Request.Safeguards == nil {
		cs.Request.Safeguards = m.classifierContext(ctx, sess, cs.Request.Messages, false)
	}
	return nil
}

// ShapeSideRequest gives a side question's request (/btw, a fork of the
// conversation that does not go through the agent loop) what the
// conversation's own requests get from this module: metadata.user_id
// and, in auto mode, the auto-mode switch and the safeguards context
// (Claude Code 2.1.353's /btw request carries both; capture
// docs/cc-parity/captures/cc-2.1.353/btw/cc-btw-request.json).
func (s *Services) ShapeSideRequest(ctx context.Context, sessionID string, req *providers.Request) {
	m := s.requestMeta()
	sess, err := s.SessionGet(ctx, sessionID)
	if m == nil || err != nil {
		return
	}
	if req.Metadata == nil {
		req.Metadata = m.metadata(sess)
	}
	req.AutoMode = s.classifierMode(ctx, sess) != ""
	if req.AutoMode && !req.Subagent && len(req.Tools) > 0 && req.Safeguards == nil {
		req.Safeguards = m.classifierContext(ctx, sess, req.Messages, req.Compaction)
	}
}

// RequestMetadata returns the metadata.user_id members of a session's
// requests (nil without the module), for the helper requests that do
// not go through the agent loop.
func (s *Services) RequestMetadata(sess *session.Session) *providers.Metadata {
	if m := s.requestMeta(); m != nil && sess != nil {
		return m.metadata(sess)
	}
	return nil
}

func (m *requestMetaModule) metadata(sess *session.Session) *providers.Metadata {
	entry := EntrypointInteractive
	if sess.Config[ConfigEntrypoint] == EntrypointHeadless {
		entry = EntrypointHeadless
	}
	md := &providers.Metadata{DeviceID: m.device(), SessionID: sess.ID, Entrypoint: entry}
	if sess.Kind == session.KindSubagent {
		// Claude Code runs subagents and teammates in the main
		// conversation's process: their requests carry its session id,
		// and a teammate's the lead's as parent_session_id (2.1.351,
		// parity harness agent.stream-json and teams.tui).
		root := m.s.rootSession(context.Background(), sess)
		md.SessionID = root.ID
		if sess.Config[ConfigTeammate] != "" {
			md.ParentSessionID = root.ID
		}
		if root.Config[ConfigEntrypoint] == EntrypointHeadless {
			md.Entrypoint = EntrypointHeadless
		} else {
			md.Entrypoint = EntrypointInteractive
		}
	}
	return md
}

// device returns the installation id: the "userID" of the global file
// (64 hexadecimal digits, as Claude Code writes it), created on first
// use. Without a writable home the id lasts as long as the daemon.
func (m *requestMetaModule) device() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deviceID != "" {
		return m.deviceID
	}
	home := sxhhome.For(m.s.cfg.DataDir)
	if home.Valid() {
		if g, err := home.ReadGlobal(); err == nil && g != nil {
			if v := installationID(g); v != "" {
				m.deviceID = v
				return m.deviceID
			}
		}
	}
	id := randomHex(32)
	if home.Valid() {
		_ = home.UpdateGlobal(func(g *sxhhome.Global) error {
			if v := installationID(g); v != "" {
				id = v
				return nil
			}
			b, err := json.Marshal(id)
			if err != nil {
				return err
			}
			g.SetRaw("userID", b)
			return nil
		})
	}
	m.deviceID = id
	return id
}

// installationID reads the top-level "userID" key alone: the account
// storage stays unwired (STORE-13, sxhhome TestAccountStorageIsUnwired).
func installationID(g *sxhhome.Global) string {
	var v string
	if raw := g.Raw("userID"); raw != nil && json.Unmarshal(raw, &v) == nil {
		return v
	}
	return ""
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- auto mode classifier context ----

// classifierContext is the classifier_context of the safeguards field,
// with Claude Code 2.1.346's members in its order (probe of 2026-12-13,
// 2.1.337 `Ur`, `PUd`, `mxn`, `qJs`).
type classifierContext struct {
	V                       int               `json:"v"`
	PermissionMode          string            `json:"permission_mode"`
	Platform                string            `json:"platform"`
	LiveCwd                 string            `json:"live_cwd"`
	HomeDir                 string            `json:"home_dir,omitempty"`
	RuleRoots               ruleRoots         `json:"rule_roots"`
	TrustedDirectories      trustedDirs       `json:"trusted_directories"`
	Rules                   contextRules      `json:"rules"`
	AutoMode                contextAutoMode   `json:"auto_mode"`
	ArtifactConsentHoldback bool              `json:"artifact_consent_holdback"`
	CaseInsensitivePaths    bool              `json:"case_insensitive_paths"`
	Restricted              bool              `json:"restricted"`
	IsRemoteMode            bool              `json:"is_remote_mode"`
	ClassifyAllShell        bool              `json:"classify_all_shell"`
	UserIdentity            *string           `json:"user_identity"`
	Truncated               bool              `json:"truncated,omitempty"`
	GitState                json.RawMessage   `json:"git_state"`
	SystemReminders         []reminderSource  `json:"system_reminders,omitempty"`
	ClassifierFacts         map[string]string `json:"classifier_facts"`
	TextProvenance          textProvenance    `json:"text_provenance"`
	RefusedCalls            []string          `json:"refused_calls"`
}

// reminderSource says why a reminder of the conversation is there.
type reminderSource struct {
	ID         string `json:"id"`
	Provenance string `json:"provenance"`
}

type ruleRoots struct {
	UserSettings    string `json:"userSettings"`
	ProjectSettings string `json:"projectSettings"`
	LocalSettings   string `json:"localSettings"`
	FlagSettings    string `json:"flagSettings"`
	PolicySettings  string `json:"policySettings"`
	CLIArg          string `json:"cliArg"`
	Command         string `json:"command"`
	Session         string `json:"session"`
	ToolsNarrowing  string `json:"toolsNarrowing"`
	MCPServerPolicy string `json:"mcpServerPolicy"`
	HostCredential  string `json:"hostCredential"`
}

type trustedDir struct {
	Path     string   `json:"path"`
	Resolved []string `json:"resolved"`
	Source   string   `json:"source,omitempty"`
}

type trustedDirs struct {
	Primary    trustedDir   `json:"primary"`
	Additional []trustedDir `json:"additional"`
	Network    []string     `json:"network"`
	BlockReads bool         `json:"block_reads_outside_working_directories"`
}

type contextRule struct {
	Rule   string `json:"rule"`
	Source string `json:"source"`
}

type contextRules struct {
	Allow []contextRule `json:"allow"`
	Deny  []contextRule `json:"deny"`
	Ask   []contextRule `json:"ask"`
}

type contextAutoMode struct {
	Allow       []string `json:"allow"`
	SoftDeny    []string `json:"soft_deny"`
	HardDeny    []string `json:"hard_deny"`
	Environment []string `json:"environment"`
}

// textAuthor is the author of a text of the conversation, or of the part
// of it between two offsets (UTF-16 units, as JavaScript counts).
type textAuthor struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	From   int    `json:"from,omitempty"`
	To     int    `json:"to,omitempty"`
}

// textProvenance is Claude Code 2.1.351's text_provenance: under -p
// {unknown: "headless", instructions: [], authors: []}; interactively
// the typed author's id under typed, no unknown, and the authors.
type textProvenance struct {
	Unknown      string       `json:"unknown,omitempty"`
	Typed        []string     `json:"typed,omitempty"`
	Instructions []string     `json:"instructions"`
	Authors      []textAuthor `json:"authors"`
}

// provenance is the text_provenance of a session's classifier context
// (Claude Code 2.1.354, live): each prompt the user typed has an id of
// its own, and a prompt sent while the model works names the app as the
// author of the words around it. The CLAUDE.md text is listed under
// instructions, under -p too. A local command record adds the authors
// "app" and "other" before the typed ones (after /model, parity
// model/switch.tui).
//
// summary is a compaction's summary request: its own prompt is not the
// user's, and it names no authors (Claude Code 2.1.358, live, parity run
// autocompact/failed-tui: typed holds the conversation's prompts, authors
// is []). The request says so, not its texts: a text that only opens
// like that prompt changes nothing.
func (m *requestMetaModule) provenance(sess *session.Session, msgs []providers.Message, summary bool) textProvenance {
	p := textProvenance{Instructions: []string{}, Authors: []textAuthor{}}
	headless := sess.Config[ConfigEntrypoint] == EntrypointHeadless
	if hasLocalCommandRecord(msgs) {
		p.Authors = append(p.Authors, textAuthor{ID: textID("app"), Author: "app"}, textAuthor{ID: textID("other"), Author: "other"})
	}
	seen := map[string]bool{}
	for _, msg := range msgs {
		if msg.Role != providers.RoleUser && msg.Role != providers.RoleTool {
			continue
		}
		for _, b := range msg.Blocks {
			tb, ok := b.(providers.TextBlock)
			if !ok {
				continue
			}
			if strings.HasPrefix(tb.Text, instructionsHead) {
				if id := textID(tb.Text); !seen[id] {
					seen[id] = true
					p.Instructions = append(p.Instructions, id)
				}
				continue
			}
			if summary && strings.HasPrefix(tb.Text, summaryPromptHead) {
				continue
			}
			text, from, to, typed := typedText(tb.Text, msg.Role)
			if !typed {
				continue
			}
			id := textID(text)
			if seen[id] {
				continue
			}
			seen[id] = true
			p.Typed = append(p.Typed, id)
			if to == 0 {
				p.Authors = append(p.Authors, textAuthor{ID: id, Author: "typed"})
				continue
			}
			p.Authors = append(p.Authors, textAuthor{ID: id, Author: "app", To: from},
				textAuthor{ID: id, Author: "typed", From: from, To: to}, textAuthor{ID: id, Author: "app", From: to})
		}
	}
	if headless {
		return textProvenance{Unknown: "headless", Instructions: p.Instructions, Authors: []textAuthor{}}
	}
	if summary {
		p.Authors = []textAuthor{}
	}
	return p
}

// summaryPromptHead opens the prompt of a compaction's summary request
// (history.ForkSummaryMarker).
const summaryPromptHead = "CRITICAL: Respond with TEXT ONLY. Do NOT call any tools."

// humanReplies are the notes that a prompt answers an answer of the
// model, one for each user message whose prompt the user typed after a
// turn that ended, in order (Claude Code 2.1.354, live, yinstr.tui; not
// after a turn that was stopped). The summary request of a compaction
// has none.
//
// Claude Code 2.1.358 (live, 2026-12-30, the terminal in auto mode):
// five prompts gave lists of 0, 1, 2, 3 and 4 notes, the earlier ids
// unchanged; with the third turn stopped before its answer, the message
// of the third and fourth prompt has one note, of another id than the
// third prompt's alone; the summary requests of parity run
// autocompact/turns-tui have no list.
func humanReplies(msgs []providers.Message, summary bool) []reminderSource {
	if summary {
		return nil
	}
	var out []reminderSource
	ended := false
	for _, m := range msgs {
		if m.Role == providers.RoleAssistant {
			ended = len(m.ToolUses()) == 0
			continue
		}
		if m.Role != providers.RoleUser {
			continue
		}
		reply, texts := false, []string{}
		for _, b := range m.Blocks {
			tb, ok := b.(providers.TextBlock)
			if !ok {
				continue
			}
			if strings.HasPrefix(tb.Text, "[Request interrupted") {
				ended = false
			}
			text, _, to, typed := typedText(tb.Text, m.Role)
			if !typed || to != 0 {
				continue
			}
			texts = append(texts, text)
			reply = reply || ended
			ended = false
		}
		if reply {
			out = append(out, reminderSource{ID: textID("human_reply\n" + strings.Join(texts, "\n")), Provenance: "human_reply"})
		}
	}
	return out
}

// instructionsHead opens the user context's CLAUDE.md block.
const instructionsHead = "<system-reminder>\nCodebase and user instructions are shown below."

// typedText reports whether a text block of the conversation holds what
// the user typed. For a prompt sent while the model works it returns the
// text as it is sent and the offsets of the user's words in it.
func typedText(text string, role providers.Role) (sent string, from, to int, typed bool) {
	open, end := agent.MidTurnParts()
	if strings.HasPrefix(text, open) && strings.HasSuffix(text, end) && len(text) >= len(open)+len(end) {
		const tag = "<system-reminder>\n"
		words := text[len(open) : len(text)-len(end)]
		from = utf16Len(open) - len(tag)
		return strings.TrimSuffix(strings.TrimPrefix(text, tag), "\n</system-reminder>"), from, from + utf16Len(words), true
	}
	if role != providers.RoleUser || strings.TrimSpace(text) == "" || appText.MatchString(text) {
		return "", 0, 0, false
	}
	return text, 0, 0, true
}

// appText matches the texts of a user message that sxh wrote.
var appText = regexp.MustCompile(`^(<(system-reminder|local-command-|command-|bash-|task-notification)|\[(Request interrupted|Image[ :]|SYSTEM NOTIFICATION))`)

// textID names a text: the same text has the same id in every request.
func textID(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

// hasLocalCommandRecord reports whether a user message holds a local
// command record (its caveat).
func hasLocalCommandRecord(msgs []providers.Message) bool {
	for _, msg := range msgs {
		if msg.Role != providers.RoleUser {
			continue
		}
		for _, b := range msg.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && strings.HasPrefix(tb.Text, "<local-command-caveat>") {
				return true
			}
		}
	}
	return false
}

// Claude Code's limits (2.1.337 `uyo`, `Et`, `bt`, `cyo`).
const (
	contextPathMax     = 1024
	contextIdentityMax = 200
	contextAllowRule   = 200
	contextListMax     = 16
	contextAllowRules  = 64
)

func (m *requestMetaModule) classifierContext(ctx context.Context, sess *session.Session, msgs []providers.Message, summary bool) json.RawMessage {
	truncated := false
	clampPath := func(p string) string {
		if len(p) > contextPathMax {
			truncated = true
			return p[:contextPathMax]
		}
		return p
	}
	ws := clampPath(sess.WorkspacePath)
	c := classifierContext{
		V: 1, PermissionMode: string(m.s.classifierMode(ctx, sess)), Platform: contextPlatform(), LiveCwd: ws,
		RuleRoots: ruleRoots{
			UserSettings: clampPath(sxhhome.Dir()), ProjectSettings: ws, LocalSettings: ws, FlagSettings: ws, PolicySettings: ws,
			CLIArg: ws, Command: ws, Session: ws, ToolsNarrowing: ws, MCPServerPolicy: ws, HostCredential: ws,
		},
		TrustedDirectories:   trustedDirs{Primary: trustedDir{Path: ws, Resolved: spellings(sess.WorkspacePath, clampPath)}, Additional: []trustedDir{}, Network: []string{}},
		Rules:                contextRules{Allow: []contextRule{}, Deny: []contextRule{}, Ask: []contextRule{}},
		CaseInsensitivePaths: runtime.GOOS == "windows",
		ClassifierFacts:      map[string]string{"bashPrescreenRetry": "true", "restoresDroppedCd": "true"},
		RefusedCalls:         []string{},
		TextProvenance:       m.provenance(sess, msgs, summary),
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		c.HomeDir = clampPath(home)
	}
	roots := ExtraRoots(sess)
	if len(roots) > contextListMax {
		roots, truncated = roots[:contextListMax], true
	}
	for _, r := range roots {
		c.TrustedDirectories.Additional = append(c.TrustedDirectories.Additional, trustedDir{Path: clampPath(r), Resolved: spellings(r, clampPath), Source: "session"})
	}
	if rs, _, err := m.s.perms.RuleSetFor(ctx, m.s.db.SQL(), sess.ID, sess.WorkspacePath); err == nil {
		seen := map[contextRule]bool{}
		for _, r := range rs.All() {
			// Rules that are not in effect, and the daemon's own
			// default rules (by effect class, and "ask" for Bash: Claude
			// Code's default behaviour, which it lists as no rule), are
			// left out. So are the allow rules auto mode ignores (a
			// bare Bash or Agent rule, a wildcard on an interpreter):
			// Claude Code 2.1.351 lists `--allowedTools Bash(sleep:*)`
			// and not `--allowedTools Bash` (parity harness, 2026-12-17).
			if r.NotInEffect || len(r.ToolEffects) > 0 || r.ToolPattern == "*" && r.Text == "" || isDefaultConfigRule(r) ||
				permissions.OffInAutoMode(r, false) || r.Effect == permissions.Allow && unlistedInAutoMode[ruleText(r)] {
				continue
			}
			item := contextRule{Rule: ruleText(r), Source: ruleSource(r)}
			// One written rule can stand for several tools (Read):
			// Claude Code lists it once.
			if seen[item] {
				continue
			}
			seen[item] = true
			switch r.Effect {
			case permissions.Allow:
				if len(item.Rule) <= contextAllowRule && len(c.Rules.Allow) < contextAllowRules {
					c.Rules.Allow = append(c.Rules.Allow, item)
				}
			case permissions.Deny:
				if len(item.Rule) <= contextPathMax {
					c.Rules.Deny = append(c.Rules.Deny, item)
				}
			case permissions.Ask:
				if len(item.Rule) <= contextPathMax {
					c.Rules.Ask = append(c.Rules.Ask, item)
				}
			}
		}
	}
	am := m.s.AutoModeRules(ctx, sess)
	list := func(l []string) []string {
		if l == nil {
			return []string{}
		}
		return l
	}
	c.AutoMode = contextAutoMode{Allow: list(am.Allow), SoftDeny: list(am.SoftDeny), HardDeny: list(am.HardDeny), Environment: list(am.Environment)}
	if id := userIdentity(ctx, sess.WorkspacePath); id != "" {
		if len(id) > contextIdentityMax {
			id, truncated = id[:contextIdentityMax], true
		}
		c.UserIdentity = &id
	}
	if c.TextProvenance.Unknown == "" {
		c.SystemReminders = humanReplies(msgs, summary)
	}
	c.GitState = gitState(ctx, sess.WorkspacePath)
	c.Truncated = truncated
	out, err := json.Marshal(c)
	if err != nil {
		return nil
	}
	return out
}

// unlistedInAutoMode are bare allow rules Claude Code 2.1.354 leaves out
// of the context too, as it does Bash and Agent (live: --allowedTools
// Monitor,ScheduleWakeup in auto mode).
var unlistedInAutoMode = map[string]bool{"Monitor": true, "ScheduleWakeup": true}

// isDefaultConfigRule reports whether a rule is one of the daemon
// configuration's defaults (config.DefaultPermissionRules) naming a
// tool: {Tools: [Bash], Effect: ask}.
func isDefaultConfigRule(r permissions.PolicyRule) bool {
	return r.Source == permissions.SourceConfig && r.Text == "" && r.ToolPattern == "Bash" &&
		(r.ResourcePattern == "" || r.ResourcePattern == "*") && r.Effect == permissions.Ask
}

// contextPlatform is Claude Code's platform name.
func contextPlatform() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "linux":
		if os.Getenv("WSL_DISTRO_NAME") != "" {
			return "wsl"
		}
	}
	return runtime.GOOS
}

// spellings lists the spellings of a folder: as given, and with links
// resolved when that differs.
func spellings(p string, clamp func(string) string) []string {
	out := []string{clamp(p)}
	if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
		out = append(out, clamp(r))
	}
	return out
}

// ruleText is a rule as Claude Code writes it: "Tool" or "Tool(content)".
func ruleText(r permissions.PolicyRule) string {
	if r.Text != "" {
		return r.Text
	}
	if r.ResourcePattern == "" || r.ResourcePattern == "*" {
		return r.ToolPattern
	}
	return r.ToolPattern + "(" + r.ResourcePattern + ")"
}

// ruleSource names a rule's source with Claude Code's names.
func ruleSource(r permissions.PolicyRule) string {
	switch r.Scope {
	case "user":
		return "userSettings"
	case "project":
		return "projectSettings"
	case "local":
		return "localSettings"
	case "managed":
		return "policySettings"
	case permissions.CLIScope:
		return "cliArg" // --allowedTools, --disallowedTools
	}
	switch r.Source {
	case permissions.SourceSession:
		return "session"
	case permissions.SourceWorkspace:
		return "localSettings"
	}
	return "flagSettings"
}

var identityStrip = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

// userIdentity is Claude Code's `iQs`: GITHUB_ACTOR, USER or USERNAME,
// else the part of git's user.email before the "@"; only letters,
// digits, ".", "_" and "-", at most 64.
func userIdentity(ctx context.Context, dir string) string {
	id := ""
	for _, k := range []string{"GITHUB_ACTOR", "USER", "USERNAME"} {
		if v, ok := os.LookupEnv(k); ok {
			id = v
			break
		}
	}
	if id == "" {
		if mail, ok := contextGit(ctx, dir, "config", "user.email"); ok {
			id, _, _ = strings.Cut(strings.TrimSpace(mail), "@")
		}
	}
	id = identityStrip.ReplaceAllString(id, "")
	if len(id) > 64 {
		id = id[:64]
	}
	return id
}

func contextGit(ctx context.Context, dir string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err == nil
}

type gitRemote struct {
	Name       string `json:"name,omitempty"`
	Host       string `json:"host"`
	Remote     string `json:"remote"`
	Visibility string `json:"visibility"`
}

type gitVisibility struct {
	Origin          *gitRemote  `json:"origin"`
	PushRemote      *string     `json:"push_remote"`
	Remotes         []gitRemote `json:"remotes"`
	VisibilityCache []gitRemote `json:"visibility_cache"`
}

// Claude Code's limits on the git state (2.1.337 `At`, `Ct`, `Vls`).
const (
	gitTextMax    = 1024
	gitHostMax    = 260
	gitRemotesMax = 32
)

// gitState is the git_state member, as Claude Code 2.1.346 sends it
// with its default flags: the folder, the repository's root, the branch
// and the remotes; no status (Claude Code reads one only with its
// gitStatusType flag) and "unknown" visibility (Claude Code asks the
// host; sxh asks nobody).
func gitState(ctx context.Context, dir string) json.RawMessage {
	empty := gitVisibility{Remotes: []gitRemote{}, VisibilityCache: []gitRemote{}}
	fail := func(why string) json.RawMessage {
		b, _ := json.Marshal(struct {
			Cwd           string        `json:"cwd"`
			Root          *string       `json:"root"`
			Branch        *string       `json:"branch"`
			DefaultBranch *string       `json:"default_branch"`
			Status        *struct{}     `json:"status"`
			Visibility    gitVisibility `json:"visibility"`
			Error         string        `json:"error"`
		}{Cwd: dir, Visibility: empty, Error: why})
		return b
	}
	if !isGitRepo(dir) {
		return fail("not_a_repo")
	}
	rootOut, ok := contextGit(ctx, dir, "rev-parse", "--show-toplevel")
	root := strings.TrimSpace(rootOut)
	if !ok || root == "" {
		if _, err := exec.LookPath("git"); err != nil {
			return fail("error")
		}
		return fail("not_a_repo")
	}
	truncated := false
	clamp := func(s string, n int) string {
		if len(s) > n {
			truncated = true
			return s[:n]
		}
		return s
	}
	var branch *string
	name := ""
	if b, ok := contextGit(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD"); ok {
		name = strings.TrimSpace(b)
		c := clamp(name, gitTextMax)
		branch = &c
	}
	vis := empty
	if out, ok := contextGit(ctx, dir, "config", "--get-regexp", `^remote\..*\.url$`); ok {
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			key, url, found := strings.Cut(line, " ")
			if !found {
				continue
			}
			remote := strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url")
			host, slug := remoteHostSlug(strings.TrimSpace(url))
			if host == "" {
				continue
			}
			r := gitRemote{Name: remote, Host: clamp(host, gitHostMax), Remote: clamp(slug, gitTextMax), Visibility: "unknown"}
			if remote == "origin" {
				vis.Origin = &gitRemote{Host: r.Host, Remote: r.Remote, Visibility: r.Visibility}
			}
			if len(vis.Remotes) < gitRemotesMax {
				vis.Remotes = append(vis.Remotes, r)
			} else {
				truncated = true
			}
		}
	}
	if p := pushRemote(ctx, dir, name); p != "" {
		p = clamp(p, gitTextMax)
		vis.PushRemote = &p
	}
	b, _ := json.Marshal(struct {
		Cwd           string        `json:"cwd"`
		Root          string        `json:"root"`
		Branch        *string       `json:"branch"`
		DefaultBranch *string       `json:"default_branch"`
		Visibility    gitVisibility `json:"visibility"`
		Truncated     bool          `json:"truncated,omitempty"`
		Status        *struct{}     `json:"status"`
	}{Cwd: clamp(dir, gitTextMax), Root: clamp(root, gitTextMax), Branch: branch, Visibility: vis, Truncated: truncated})
	return b
}

// pushRemote names the remote a bare "git push" of the branch goes to:
// "origin" when none is configured.
func pushRemote(ctx context.Context, dir, branch string) string {
	keys := []string{"remote.pushDefault"}
	if branch != "" && branch != "HEAD" {
		keys = []string{"branch." + branch + ".pushRemote", "remote.pushDefault", "branch." + branch + ".remote"}
	}
	for _, k := range keys {
		if v, ok := contextGit(ctx, dir, "config", k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return "origin" // also without any remote (Claude Code 2.1.354, live)
}

var scpRemoteURL = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.+)$`)

// remoteHostSlug splits a remote URL into its host and "owner/name"
// ("" when it names no host: a local path).
func remoteHostSlug(url string) (host, slug string) {
	rest := url
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
		if at := strings.LastIndex(strings.SplitN(rest, "/", 2)[0], "@"); at >= 0 {
			rest = rest[at+1:]
		}
		h, p, ok := strings.Cut(rest, "/")
		if !ok {
			return "", ""
		}
		host, slug = h, p
	} else if g := scpRemoteURL.FindStringSubmatch(rest); g != nil && !strings.HasPrefix(rest, "/") && !strings.HasPrefix(rest, ".") {
		host, slug = g[1], g[2]
	} else {
		return "", ""
	}
	if h, _, ok := strings.Cut(host, ":"); ok {
		host = h
	}
	slug = strings.TrimSuffix(strings.Trim(slug, "/"), ".git")
	return strings.ToLower(host), slug
}
