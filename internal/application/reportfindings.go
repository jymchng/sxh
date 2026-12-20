package application

import (
	"context"
	"encoding/json"
	"net/url"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// ReportFindings and the /code-review skill's environment (Claude Code
// 2.1.337; docs/cc-parity/code-review.md). The tool is in every main
// session's set, never in a subagent's (Claude Code leaves it out of
// every agent's tools). The skill's prompt depends on the session's
// model and effort, on whether the review reports with ReportFindings
// (CLAUDE_CODE_REPORT_FINDINGS, SXH_REPORT_FINDINGS) or in a forked
// subagent's reply, on the level and findings limit the user typed last
// (codeReviewLastEffort and codeReviewLastMaxFindings in ~/.sxh.json, as
// Claude Code keeps them in ~/.claude.json) and on the repository's
// origin remote.

const reportFindingsModuleName = "reportfindings"

// EnvReportFindings makes /code-review report with the ReportFindings
// tool in the conversation instead of a forked subagent's reply
// (Claude Code's CLAUDE_CODE_REPORT_FINDINGS).
const EnvReportFindings = "SXH_REPORT_FINDINGS"

// Keys of ~/.sxh.json (Claude Code's names in ~/.claude.json).
const (
	globalCodeReviewLastEffort      = "codeReviewLastEffort"
	globalCodeReviewLastMaxFindings = "codeReviewLastMaxFindings"
)

func init() {
	RegisterModule(reportFindingsModuleName, func() Module { return &reportFindingsModule{} })
}

type reportFindingsModule struct{ s *Services }

func (m *reportFindingsModule) Name() string { return reportFindingsModuleName }

func (m *reportFindingsModule) Init(s *Services) error {
	m.s = s
	s.RegisterToolProvider(m.provider)
	return nil
}

func (m *reportFindingsModule) Recover(context.Context) error { return nil }
func (m *reportFindingsModule) Close(context.Context) error   { return nil }

func (m *reportFindingsModule) provider(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if info.SessionID == "" {
		return []tools.Tool{builtin.NewReportFindingsTool()}, nil // tools.list
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := m.s.SessionGet(ctx, info.SessionID)
	if err != nil || sess.Kind == session.KindSubagent && !m.s.ForkOfMainConversation(ctx, sess) {
		return nil, nil // a fork has its parent's tools (agents.go toolFilterOf)
	}
	return []tools.Tool{builtin.NewReportFindingsTool()}, nil
}

// CodeReviewEnv is what the /code-review prompt of a session depends on
// besides its arguments.
func (s *Services) CodeReviewEnv(ctx context.Context, sessionID string) codereview.Env {
	env := codereview.Env{Agent: true, SessionEffort: "high"}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return env
	}
	hasReport := sess.Kind != session.KindSubagent
	env.Terminal = sess.Config[ConfigEntrypoint] != EntrypointHeadless
	if p, err := s.PreviewRequest(ctx, sessionID); err == nil && p != nil {
		env.Model = p.Model
		if p.Effort != "" {
			env.SessionEffort = p.Effort
		}
		env.Agent, hasReport = false, false
		for _, t := range p.Tools {
			switch t.Name {
			case builtin.TaskToolName:
				env.Agent = true
			case builtin.ToolReportFindings:
				hasReport = true
			}
		}
	} else if ms, err := s.modelSettings(sess); err == nil {
		env.Model = ms.Model
		if ms.Effort != "" {
			env.SessionEffort = ms.Effort
		}
	}
	// Claude Code's pt: the ReportFindings call in the conversation only
	// with the variable set, in a main session that has the tool.
	if hasReport && envx.Get(EnvReportFindings) != "" && sess.Kind != session.KindSubagent {
		env.Mode = codereview.ModeSpawn
	}
	if g, err := sxhhome.For(s.cfg.DataDir).ReadGlobal(); err == nil && g != nil {
		var lv string
		if json.Unmarshal(g.Raw(globalCodeReviewLastEffort), &lv) == nil {
			env.LastLevel = lv
		}
		if raw := g.Raw(globalCodeReviewLastMaxFindings); raw != nil {
			var n float64
			var str string
			switch {
			case json.Unmarshal(raw, &n) == nil && n == float64(int64(n)):
				env.LastMaxFindings = strconv.FormatInt(int64(n), 10)
			case json.Unmarshal(raw, &str) == nil:
				env.LastMaxFindings = str
			}
		}
	}
	ws := sess.WorkspacePath
	env.RemoteHost = originHost(ctx, ws)
	env.DiffLines = func(spec string) (int, bool) { return diffLines(ctx, ws, spec) }
	env.Stack = codereview.DetectStack(ctx, ws)
	env.ReadDenyPaths = s.readDenyPaths(ctx, sess)
	rmd := s.reviewMDEnv(ctx, sess)
	env.ReviewMD = func(target string, fork bool) string {
		return codereview.ReviewMDSection(ctx, rmd, target, fork, false)
	}
	return env
}

// readDenyPaths lists the paths of the Read deny rules in effect for a
// session, as the rules write them (Claude Code 2.1.346's note in the
// /code-review prompt: a target read through git must not show them).
func (s *Services) readDenyPaths(ctx context.Context, sess *session.Session) []string {
	sm := s.settingsMod()
	if sm == nil {
		return nil
	}
	ws := sess.WorkspacePath
	snap := sm.sessionSnapshot(ctx, sess.ID, ws)
	managedOnly, _ := snap.Bool(KeyManagedRulesOnlyPerm)
	var out []string
	seen := map[string]bool{}
	for _, r := range sm.withCLIRules(ctx, sess.ID, ws, snap.Rules) {
		if r.Effect != permissions.Deny || r.NotInEffect || r.ResourcePattern == "" {
			continue
		}
		if managedOnly && r.Scope != string(settings.ScopeManaged) && r.Scope != permissions.CLIScope {
			continue
		}
		if ok, err := path.Match(r.ToolPattern, toolnames.Read); err != nil || !ok {
			continue
		}
		// The path as the rule writes it ("./secrets/**"), not the
		// resolved pattern the engine matches.
		p := r.ResourcePattern
		if _, spec, err := permissions.SplitRule(r.Text); err == nil && spec != "" {
			p = spec
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// reviewMDEnv is what the REVIEW.md lookup of a session depends on
// (Claude Code's findReviewMd): its working directory and the one it
// started in, when it started, whether it loads the project's settings
// and trusts the folder, the Read deny rules and the shell output limit.
func (s *Services) reviewMDEnv(ctx context.Context, sess *session.Session) codereview.ReviewMDEnv {
	ws := sess.WorkspacePath
	env := codereview.ReviewMDEnv{
		Cwd: SessionCwd(sess), StartDir: ws, Started: sess.CreatedAt,
		OutputMax: min(30000, s.cfg.Tools.OutputLimit()),
		Origin:    func() *codereview.Origin { return originRepo(ctx, SessionCwd(sess)) },
	}
	if n := s.bashOutputLimit(sess.ID); n > 0 {
		env.OutputMax = n
	}
	sm := s.settingsMod()
	if sm == nil {
		return env
	}
	sel := sm.selection(ctx, sess.ID)
	env.NoProjectSettings = sel.sources != "" && !slices.Contains(strings.Split(sel.sources, ","), string(settings.ScopeProject))
	runTrusted, ignored := s.RunTrust(ctx, sess.ID)
	env.Untrusted = ignored || (!runTrusted && !sm.trusted(ctx, ws))
	snap := sm.sessionSnapshot(ctx, sess.ID, ws)
	managedOnly, _ := snap.Bool(KeyManagedRulesOnlyPerm)
	rules := sm.withCLIRules(ctx, sess.ID, ws, snap.Rules)
	env.ReadDeny = func(abs string, userOnly bool) (string, bool) {
		for _, r := range rules {
			if r.Effect != permissions.Deny || r.NotInEffect {
				continue
			}
			if managedOnly && r.Scope != string(settings.ScopeManaged) && r.Scope != permissions.CLIScope {
				continue
			}
			if userOnly && (r.Scope == string(settings.ScopeProject) || r.Scope == string(settings.ScopeLocal)) {
				continue
			}
			if ok, err := path.Match(r.ToolPattern, toolnames.Read); err != nil || !ok {
				continue
			}
			if r.ResourcePattern == "" || permissions.MatchPathRule(r.ResourcePattern, ws, abs) {
				return ruleSourceName(r), true
			}
		}
		return "", false
	}
	return env
}

// ruleSourceName names where a rule comes from as Claude Code's xw does.
func ruleSourceName(r permissions.PolicyRule) string {
	switch r.Scope {
	case string(settings.ScopeUser):
		return "user settings"
	case string(settings.ScopeProject):
		return "shared project settings"
	case string(settings.ScopeLocal):
		return "project local settings"
	case string(settings.ScopeManaged):
		return "enterprise managed settings"
	case string(settings.ScopeFlag), string(settings.ScopeProfile):
		return "command line arguments"
	case permissions.CLIScope:
		return "CLI argument"
	}
	if r.Source == permissions.SourceSession {
		return "current session"
	}
	return "sxh configuration"
}

// originRepo parses the origin remote's host, owner and name (Claude
// Code's bC), nil without one.
func originRepo(ctx context.Context, dir string) *codereview.Origin {
	if dir == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return nil
	}
	u := strings.TrimSpace(string(out))
	host, p := "", ""
	if strings.Contains(u, "://") {
		pu, err := url.Parse(u)
		if err != nil {
			return nil
		}
		host, p = pu.Hostname(), pu.Path
	} else if m := scpRemote.FindStringSubmatch(u); m != nil {
		host, p = m[1], u[len(m[0]):]
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	i := strings.LastIndexByte(p, '/')
	if host == "" || i <= 0 || i == len(p)-1 {
		return nil
	}
	return &codereview.Origin{Host: strings.ToLower(host), Owner: p[:i], Name: p[i+1:]}
}

// CodeReviewRemember keeps what the user typed after /code-review: the
// level and the findings limit (Claude Code's onUserTypedArgs).
func (s *Services) CodeReviewRemember(arguments string) {
	level, setLevel, maxFindings, setMax := codereview.Remember(arguments)
	if !setLevel && !setMax {
		return
	}
	home := sxhhome.For(s.cfg.DataDir)
	if !home.Valid() {
		return
	}
	err := home.UpdateGlobal(func(g *sxhhome.Global) error {
		if setLevel {
			v, _ := json.Marshal(level)
			g.SetRaw(globalCodeReviewLastEffort, v)
		}
		if setMax {
			switch {
			case maxFindings == "":
				g.SetRaw(globalCodeReviewLastMaxFindings, nil)
			case maxFindings == "all":
				g.SetRaw(globalCodeReviewLastMaxFindings, json.RawMessage(`"all"`))
			default:
				g.SetRaw(globalCodeReviewLastMaxFindings, json.RawMessage(maxFindings))
			}
		}
		return nil
	})
	if err != nil {
		s.log.Warn("code-review: the last level was not kept", "err", err)
	}
}

// FreeSubagentName is the name a new subagent of the session named
// base gets: base, or base-2, base-3, ... when a subagent of the
// session already has it (Claude Code's allocateName).
func (s *Services) FreeSubagentName(ctx context.Context, parentID, base string) string {
	taken := map[string]bool{}
	if kids, err := s.repos.Sessions.ListFilteredTx(ctx, s.db.SQL(), sqlite.SessionFilter{ParentSessionID: parentID, Kind: string(session.KindSubagent)}); err == nil {
		for _, k := range kids {
			taken[k.Name] = true
		}
	}
	for i := 1; ; i++ {
		n := base
		if i > 1 {
			n = base + "-" + strconv.Itoa(i)
		}
		if !taken[n] {
			return n
		}
	}
}

var scpRemote = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):`)

// originHost is the host of the repository's origin remote ("" when
// there is none).
func originHost(ctx context.Context, dir string) string {
	if dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return remoteHost(strings.TrimSpace(string(out)))
}

// remoteHost is the host of a remote URL: scheme://[user@]host[:port]/…
// or the scp form [user@]host:path.
func remoteHost(u string) string {
	if strings.Contains(u, "://") {
		p, err := url.Parse(u)
		if err != nil {
			return ""
		}
		return strings.ToLower(p.Hostname())
	}
	if m := scpRemote.FindStringSubmatch(u); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

// diffLines counts the lines a range changes (Claude Code's Li): the
// sum of git diff --numstat; spec "" is @{upstream}...HEAD.
func diffLines(ctx context.Context, dir, spec string) (int, bool) {
	if dir == "" {
		return 0, false
	}
	if spec == "" {
		spec = "@{upstream}...HEAD"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "-c", "core.askPass=", "diff", "--no-ext-diff", "--no-textconv", "--numstat", "--end-of-options", spec, "--", ":(top)")
	cmd.Env = append(cmd.Environ(), "GIT_LITERAL_PATHSPECS=0")
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 {
			continue
		}
		a, e1 := strconv.Atoi(f[0])
		d, e2 := strconv.Atoi(f[1])
		if e1 == nil && e2 == nil {
			n += a + d
		}
	}
	return n, n > 0
}
