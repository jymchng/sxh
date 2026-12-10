package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// /statusline and the status line command (CMD-33, CFG-07, CFG-08).
// the statusLine setting's {type: "command", command, padding,
// refreshInterval} names a shell command. It runs off the Update loop
// with the session as JSON on stdin: when a session is attached, 300 ms
// after the last session change, and every refreshInterval seconds. The
// first line of its output replaces the right side of the footer.

// statuslineRun is the runner state kept on the Model.
type statuslineRun struct {
	cfg    statusline.CommandConfig
	cfgErr string // why the statusLine setting is not usable
	// raw is the statusLine value last read (a reload with the same
	// value changes nothing).
	raw    string
	loaded bool
	// gen numbers the scheduled runs: a tick older than gen is dropped
	// (debounce).
	gen     int
	running bool
	dirty   bool // the session changed during a run: run again
	// cancel stops the running command: a newer update cancels it and
	// starts over with the new input (Claude Code, CFG-07).
	cancel context.CancelFunc
	// transcript is the transcript file of session transcriptOf
	// (storage.status, asked once per session).
	transcript, transcriptOf string
	// gitWorktree and repo are what git said of directory gitOf.
	gitOf, gitWorktree string
	repo               *statusline.InputRepo
	last               *statusline.CommandState
	runs               int
	// seen is the vim mode and terminal size of the last look: Claude
	// Code runs the command again when either changes (vimMode,
	// columns, rows among its triggers).
	seen string
}

// statuslineTick asks for a run unless a newer one was scheduled.
type statuslineTick struct{ gen int }

// statuslineDelay delivers msg after d (tests replace it).
var statuslineDelay = func(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// statuslineTimeout bounds one run (tests shorten it).
var statuslineTimeout = statusline.DefaultTimeout

func init() {
	// /statusline is a prompt command in Claude Code 2.1.337: the
	// statusline-setup agent writes the statusLine setting.
	commands.Register(&commands.Command{
		Name:        "statusline",
		Prompt:      true,
		Description: "Set up the status line",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			safe := m.safeMode()
			return m.sendCommandTurnWith("statusline", args, statuslinePrompt(args, safe), "", "", statuslineAllowedTools)
		},
	})
	RegisterAttachHook(func(m *Model) tea.Cmd {
		m.cfg.sl.loaded = false // a new attach runs the command again
		return m.statuslineReload()
	})
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		// Streaming deltas alone do not re-run the command.
		if ch.Session || ch.Turns || ch.Usage || ch.Approvals || ch.NewItems > 0 {
			return m.statuslineKick()
		}
		return nil
	})
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		sl := &m.cfg.sl
		if !sl.cfg.Enabled() {
			return nil
		}
		key := m.comp.VimMode() + " " + strconv.Itoa(m.w) + "x" + strconv.Itoa(m.h)
		if key == sl.seen {
			return nil
		}
		first := sl.seen == ""
		sl.seen = key
		if first {
			return nil
		}
		return m.statuslineKick()
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(statuslineTick); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			if msg.(statuslineTick).gen != m.cfg.sl.gen {
				return nil // a later change rescheduled the run
			}
			return m.statuslineExec()
		}
	})
}

// statuslineReload reads the statusLine setting's and runs the command once.
func (m *Model) statuslineReload() tea.Cmd {
	sl := &m.cfg.sl
	raw := m.statuslineSetting()
	if sl.loaded && string(raw) == sl.raw {
		return nil
	}
	sl.loaded, sl.raw = true, string(raw)
	cfg, err := statusline.ParseCommandConfig(raw)
	if cfg != sl.cfg {
		sl.last = nil
	}
	sl.cfg, sl.cfgErr = cfg, ""
	sl.gen++ // drop ticks scheduled for the old setup
	switch {
	case err != nil:
		sl.cfgErr = err.Error()
		sl.last = &statusline.CommandState{Err: sl.cfgErr}
		m.s.SetExt(statusline.ExtCommand, sl.last)
		return nil
	case !cfg.Enabled():
		sl.last = nil
		m.s.SetExt(statusline.ExtCommand, nil)
		return nil
	}
	m.s.SetExt(statusline.ExtCommand, sl.last)
	return m.statuslineExec()
}

// statuslineSetting is the statusLine value that may run, under the hook
// policy as Claude Code applies it: disableAllHooks in the managed
// settings turns every status line off; disableAllHooks from another
// file, or allowManagedHooksOnly in the managed settings, leaves only a
// statusLine of the managed settings.
func (m *Model) statuslineSetting() json.RawMessage { return m.hookCommandSetting(prefs.StatusLine) }

// hookCommandSetting is a command setting (statusLine,
// subagentStatusLine, fileSuggestion) under that hook policy.
func (m *Model) hookCommandSetting(p prefs.Pref) json.RawMessage {
	if b, ok := m.prefs.In(prefs.DisableAllHooks, "managed"); ok && string(b) == "true" {
		return nil
	}
	managedOnly := m.prefs.Bool(prefs.DisableAllHooks, false)
	if b, ok := m.prefs.In(prefs.AllowManagedHooksOnly, "managed"); ok && string(b) == "true" {
		managedOnly = true
	}
	if managedOnly || m.safeMode() {
		// Safe mode displays only the managed (policy) status line.
		raw, _ := m.prefs.In(p, "managed")
		return raw
	}
	raw, _ := m.prefs.Raw(p)
	return raw
}

// statuslineKick schedules a run after the debounce period.
func (m *Model) statuslineKick() tea.Cmd {
	sl := &m.cfg.sl
	if !sl.cfg.Enabled() {
		return nil
	}
	sl.gen++
	return statuslineDelay(statusline.Debounce, statuslineTick{gen: sl.gen})
}

// statuslineInput is the JSON document for the command: real values
// only (CFG-08).
func (m *Model) statuslineInput() statusline.Input {
	info := m.s.Info()
	in := statusline.Input{
		SessionID: info.ID, SessionName: info.Name, Cwd: info.WorkspacePath, Version: m.o.Version,
	}
	if sl := &m.cfg.sl; sl.transcriptOf == info.ID {
		in.TranscriptPath = sl.transcript
	}
	if info.WorkspacePath != "" || m.o.Workspace != "" {
		in.Workspace = &statusline.InputWorkspace{CurrentDir: info.WorkspacePath, ProjectDir: m.o.Workspace, AddedDirs: []string{}}
		// session.add_dir keeps the added directories in the session's
		// workspace_roots.
		var roots []string
		if json.Unmarshal([]byte(info.Config["workspace_roots"]), &roots) == nil && len(roots) > 0 {
			in.Workspace.AddedDirs = roots
		}
	}
	if mode := m.comp.VimModeName(); mode != "" {
		in.Vim = &statusline.InputVim{Mode: mode}
	}
	if a := m.prefs.String(prefs.MainAgent); a != "" {
		in.Agent = &statusline.InputAgent{Name: a}
	}
	if st := footLinks(m); st.prKnown && st.pr.state != "MERGED" && st.pr.state != "CLOSED" {
		in.PR = &statusline.InputPR{Number: st.pr.number, URL: st.pr.url, ReviewState: prReviewState(st.pr)}
	}
	if w := m.o.Worktree; w != nil && w.Path != "" {
		in.Worktree = &statusline.InputWorktree{Name: w.Name, Path: w.Path, Branch: w.Branch,
			OriginalCwd: w.OriginalCwd, OriginalBranch: w.OriginalBranch}
	}
	in.OutputStyle.Name = m.statuslineStyle()
	in.FastMode = m.fastModeOn()
	in.Thinking.Enabled = m.thinkingOn()
	provider, model := state.EffectiveModel(m.s)
	if model != "" {
		im := &statusline.InputModel{ID: model, Provider: provider}
		if mi, ok := state.FindModel(state.ModelCatalog(m.s), provider, model); ok {
			im.DisplayName = mi.Display
		}
		in.Model = im
	}
	// The live level: the session's, else the model's default (Claude
	// Code sends {"level":"medium"} on auto); absent when the model
	// takes no effort.
	if e, ok := m.appliedEffort(); ok {
		in.Effort = &statusline.InputEffort{Level: e}
	} else if _, _, supports, known := m.effortInfo(); !known && supports {
		if e := state.Effort(m.s); e != "" {
			in.Effort = &statusline.InputEffort{Level: e}
		}
	}
	if t := state.SessionTotals(m.s); t != nil {
		c := &statusline.InputCost{TotalAPIDurationMS: t.APIMS}
		if t.CostMicroUSD != nil {
			usd := float64(*t.CostMicroUSD) / 1e6
			c.TotalCostUSD = &usd
		}
		if c.TotalCostUSD != nil || c.TotalAPIDurationMS > 0 {
			in.Cost = c
		}
	}
	if in.Cost != nil && !info.CreatedAt.IsZero() {
		// The wall time until session.usage answers with its own.
		in.Cost.TotalDurationMS = max(m.clock.Now().Sub(info.CreatedAt).Milliseconds(), 0)
	}
	if ts := m.s.Turns(); len(ts) > 0 {
		in.PromptID = ts[len(ts)-1].ID
	}
	if u := m.s.Usage(); u.Known {
		in.Exceeds200k = u.LastInput > 200000
		cw := &statusline.InputContext{TotalInputTokens: u.Input, TotalOutputTokens: u.Output}
		if win := state.ContextWindow(m.s); win > 0 {
			cw.ContextWindowSize = win
			if u.LastInput > 0 {
				pct := min(u.LastInput*100/win, 100)
				rest := 100 - pct
				cw.UsedPercentage, cw.RemainingPercentage = &pct, &rest
			}
		}
		if u.LastInput > 0 {
			cw.CurrentUsage = &statusline.InputCurrentUsage{InputTokens: u.LastCallInput, OutputTokens: u.LastCallOutput,
				CacheCreationInputTokens: u.LastCallCacheWrite, CacheReadInputTokens: u.LastCallCacheRead}
		}
		in.ContextWindow = cw
	}
	now := m.clock.Now()
	for _, l := range state.SessionRateLimits(m.s, now) {
		if in.RateLimits == nil {
			in.RateLimits = map[string]statusline.InputRateLimit{}
		}
		in.RateLimits[l.Name] = statusline.InputRateLimit{UsedPercentage: l.UsedPercentage, ResetsAt: l.ResetsAt}
	}
	if p := state.SessionPromptCache(m.s); p != nil {
		pc := &statusline.InputPromptCache{
			Warm: p.WarmAt(now), CachingObserved: p.CachingObserved, TTL: p.TTL, ExpiresAt: p.ExpiresAt,
			Requests: p.Requests, Misses: p.Misses, ExpectedRebuilds: p.ExpectedRebuilds, HitRatio: p.HitRatio,
			CacheWriteTokens: p.CacheWriteTokens, MissRecacheTokens: p.MissRecacheTokens, LastMissAt: p.LastMissAt,
			MissCauses: p.MissCauses, RecacheTokensIfCold: p.RecacheTokensIfCold,
		}
		if pc.MissCauses == nil {
			pc.MissCauses = map[string]int64{}
		}
		if c := p.LastMissCause; c != nil {
			pc.LastMissCause = &statusline.InputMissCause{Causes: c.Causes, ToolsAdded: c.ToolsAdded,
				ToolsRemoved: c.ToolsRemoved, SystemCharDelta: c.SystemCharDelta}
		}
		in.PromptCache = pc
	}
	in.Sxh = &statusline.InputSxh{
		SessionState: info.Status, PermissionMode: m.s.PermissionMode(),
		PendingApprovals: len(m.s.PendingApprovals()),
		Connection:       m.s.Conn().State.String(), DaemonVersion: m.o.Caps.Version,
	}
	return in
}

// statuslineStyle is the output style's name as the status line gets
// it: the session's style, else the outputStyle setting, else "default".
func (m *Model) statuslineStyle() string {
	if n := m.s.Info().Config["output_style"]; n != "" {
		return n
	}
	if m.prefs != nil {
		if n := m.prefs.String(prefs.OutputStyle); n != "" {
			return n
		}
	}
	return "default"
}

// statuslineExec runs the command off the Update loop. One run at a
// time: a change during a run schedules another one after it.
func (m *Model) statuslineExec() tea.Cmd {
	sl := &m.cfg.sl
	if !sl.cfg.Enabled() {
		return nil
	}
	if sl.running {
		// A newer update cancels the running script; the next run
		// starts when it has ended.
		sl.dirty = true
		if sl.cancel != nil {
			sl.cancel()
		}
		return nil
	}
	sl.running = true
	sl.runs++
	cfg, timeout := sl.cfg, statuslineTimeout
	ctx, cancel := context.WithCancel(m.ctx)
	sl.cancel = cancel
	in := m.statuslineInput()
	link, sid := m.o.Link, in.SessionID
	askPath := sl.transcriptOf != sid && sid != "" && link != nil && m.o.Caps.Methods["storage.status"]
	askUsage := in.Cost != nil && sid != "" && link != nil && m.o.Caps.Methods["session.usage"]
	// The session's variables (CLAUDE_CODE_SESSION_ID, AI_AGENT, ...),
	// as Claude Code sets them for its statusLine command.
	askEnv := sid != "" && link != nil && m.o.Caps.Methods["session.child_env"]
	cwd := ""
	if in.Workspace != nil {
		cwd = in.Workspace.CurrentDir
	}
	askGit := cwd != "" && sl.gitOf != cwd
	if in.Workspace != nil && !askGit {
		in.Workspace.GitWorktree, in.Workspace.Repo = sl.gitWorktree, sl.repo
	}
	return func() tea.Msg {
		var gitWT string
		var repo *statusline.InputRepo
		if askGit {
			gitWT, repo = gitIdentity(ctx, cwd)
			in.Workspace.GitWorktree, in.Workspace.Repo = gitWT, repo
		}
		if askUsage {
			// Claude Code's cost.total_duration_ms and total_lines_*:
			// the daemon's wall time and line counts of the session.
			var u struct {
				WallMS       int64  `json:"wall_ms"`
				LinesAdded   *int64 `json:"lines_added"`
				LinesRemoved *int64 `json:"lines_removed"`
			}
			if link.Call(ctx, "session.usage", map[string]any{"session_id": sid}, &u) == nil {
				if u.WallMS > 0 {
					in.Cost.TotalDurationMS = u.WallMS
				}
				if u.LinesAdded != nil {
					in.Cost.TotalLinesAdded = *u.LinesAdded
				}
				if u.LinesRemoved != nil {
					in.Cost.TotalLinesRemoved = *u.LinesRemoved
				}
			}
		}
		path := in.TranscriptPath
		if askPath {
			var st struct {
				Session struct {
					TranscriptPath string `json:"transcript_path"`
				} `json:"session"`
			}
			if link.Call(ctx, "storage.status", map[string]any{"session_id": sid}, &st) == nil {
				path = st.Session.TranscriptPath
				in.TranscriptPath = path
			}
		}
		var env []string
		if askEnv {
			var ce struct {
				Env map[string]string `json:"env"`
			}
			if link.Call(ctx, "session.child_env", map[string]any{"session_id": sid, "place": "statusline"}, &ce) == nil {
				for k, v := range ce.Env {
					env = append(env, k+"="+v)
				}
				sort.Strings(env)
			}
		}
		input, _ := json.Marshal(in)
		text, err := statusline.RunCommandEnv(ctx, cfg.Command, input, timeout, env)
		cancel()
		return later(func(m *Model) tea.Cmd {
			sl := &m.cfg.sl
			sl.running, sl.cancel = false, nil
			if askPath {
				sl.transcript, sl.transcriptOf = path, sid
			}
			if askGit {
				sl.gitOf, sl.gitWorktree, sl.repo = cwd, gitWT, repo
			}
			if sl.cfg != cfg {
				// The setup changed during the run: its result is stale.
				sl.dirty = false
				return nil
			}
			if errors.Is(err, statusline.ErrCancelled) {
				// Cancelled for a newer update: the line on screen stays
				// until the new run answers.
				if sl.dirty {
					sl.dirty = false
					return m.statuslineExec()
				}
				return nil
			}
			st := &statusline.CommandState{Text: text, Padding: cfg.Padding}
			if err != nil {
				st = &statusline.CommandState{Err: err.Error(), Padding: cfg.Padding}
			}
			sl.last = st
			m.s.SetExt(statusline.ExtCommand, st)
			if sl.dirty {
				sl.dirty = false
				return m.statuslineKick()
			}
			if d := cfg.Refresh(); d > 0 {
				return statuslineDelay(d, statuslineTick{gen: sl.gen})
			}
			// Claude Code runs the command again when a warm cache
			// reaches expires_at or a rate-limit window its resets_at.
			if d, ok := m.statuslineBoundary(m.clock.Now()); ok {
				return statuslineDelay(d, statuslineTick{gen: sl.gen})
			}
			return nil
		})
	}
}

// prReviewState is Claude Code's review_state of a pull request: gh's
// reviewDecision, "draft" for a draft.
func prReviewState(pr prStatusMsg) string {
	switch {
	case pr.draft:
		return "draft"
	case pr.rv == "APPROVED":
		return "approved"
	case pr.rv == "CHANGES_REQUESTED":
		return "changes_requested"
	case pr.rv == "REVIEW_REQUIRED":
		return "pending"
	}
	return ""
}

// gitIdentity is the linked worktree name and origin remote of dir, as
// Claude Code puts them in the status line's workspace object. It runs
// git, off the Update loop.
func gitIdentity(ctx context.Context, dir string) (worktree string, repo *statusline.InputRepo) {
	if dir == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	git := func(args ...string) string {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	if dirs := strings.Split(git("rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir"), "\n"); len(dirs) == 2 &&
		dirs[0] != dirs[1] && filepath.Base(filepath.Dir(dirs[0])) == "worktrees" {
		worktree = filepath.Base(dirs[0])
	}
	return worktree, parseRemote(git("remote", "get-url", "origin"))
}

// parseRemote reads host, owner and name from a remote URL
// (https://host/owner/name.git, git@host:owner/name.git,
// ssh://git@host/owner/name).
func parseRemote(u string) *statusline.InputRepo {
	u = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(u), "/"), ".git")
	if u == "" {
		return nil
	}
	var host, path string
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if at := strings.LastIndex(rest, "@"); at >= 0 && at < strings.Index(rest+"/", "/") {
			rest = rest[at+1:]
		}
		host, path, _ = strings.Cut(rest, "/")
		if h, _, ok := strings.Cut(host, ":"); ok {
			host = h
		}
	} else if at, colon := strings.Index(u, "@"), strings.Index(u, ":"); colon > 0 && at < colon {
		host, path = u[at+1:colon], u[colon+1:]
	} else {
		return nil
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if host == "" || len(parts) < 2 || parts[len(parts)-1] == "" {
		return nil
	}
	return &statusline.InputRepo{Host: host, Owner: strings.Join(parts[:len(parts)-1], "/"), Name: parts[len(parts)-1]}
}

// statuslinePrompt is Claude Code 2.1.337's /statusline prompt
// (getPromptForCommand): the model starts the statusline-setup agent,
// which writes the statusLine setting. In safe mode (session extensions
// off) the model is told to say the command is unavailable.
func statuslinePrompt(args string, safeMode bool) string {
	if safeMode {
		return "Tell the user: /statusline is unavailable in safe mode. The setup flow saves the status line to the user settings file, " +
			"but safe mode only displays the managed (policy) status line, so the result would never render. " +
			"To set up a status line, restart without --safe-mode, then run /statusline again.\n\n" +
			"Do not run the statusline-setup agent and do not edit any settings files. Simply inform the user."
	}
	o := strings.TrimSpace(args)
	if o == "" {
		o = "Configure my statusLine from my shell PS1 configuration"
	}
	return `Create an Agent with subagent_type "statusline-setup" and the prompt "` + o + `"`
}

// statuslineAllowedTools are the command's allowedTools in Claude Code
// 2.1.337 (~/.claude -> ~/.sxh).
var statuslineAllowedTools = []string{"Agent", "Read(~/**)", "Edit(~/.sxh/settings.json)"}

// statuslineBoundary is the wait until the next change of the status
// line input that no event announces: a warm prompt cache going cold
// (expires_at) or a rate-limit window resetting (resets_at).
func (m *Model) statuslineBoundary(now time.Time) (time.Duration, bool) {
	var next time.Time
	consider := func(unix int64) {
		at := time.Unix(unix, 0)
		if at.After(now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	if p := state.SessionPromptCache(m.s); p != nil && p.ExpiresAt != nil && p.WarmAt(now) {
		consider(*p.ExpiresAt)
	}
	for _, l := range state.SessionRateLimits(m.s, now) {
		if l.ResetsAt != nil {
			consider(*l.ResetsAt)
		}
	}
	if next.IsZero() {
		return 0, false
	}
	return next.Sub(now), true
}

// safeMode reports a safe-mode session (--safe-mode; session config
// reduced_mode "safe", or extensions "off" on an older daemon).
func (m *Model) safeMode() bool {
	if m.o.SafeMode {
		return true
	}
	c := m.s.Info().Config
	return c["reduced_mode"] == "safe" || c["extensions"] == "off"
}

// safeModeExit is how to leave safe mode ("restart without --safe-mode").
func (m *Model) safeModeExit() string {
	if m.o.SafeModeExit != "" {
		return m.o.SafeModeExit
	}
	return "restart without --safe-mode"
}
