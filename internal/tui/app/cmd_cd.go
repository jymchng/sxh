package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /cd <path> (the /cd half of CMD-41): session.cwd.set moves the
// session's shell working directory inside its roots and keeps the
// conversation (docs/protocol/shell.md). A relative path is relative to
// the current directory, which only the daemon knows, so it is sent as
// typed; `~` is expanded here.

type cwdSet struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	Primary   string `json:"primary"`
	Changed   bool   `json:"changed"`
}

func init() {
	commands.Register(&commands.Command{
		Name: "cd", ArgHint: "<path>",
		Description: "Move this session to a new working directory",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			path := cdPath(args, m.o.Term.Home)
			// Claude Code 2.1.336: "Usage: /cd <path>", "Couldn't find a
			// directory at x." and "Already in x." are user records; a
			// move is the system record "Moved to x" (TOOL-69).
			if path == "" {
				const usage = "Usage: /cd <path>"
				return m.record("cd", args, usage, recUser, toastFallback(usage, 5*time.Second))
			}
			if m.gate(featureSessionMove) {
				return m.cdMove(args, path)
			}
			return call(m, "session.cwd.set", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r cwdSet, err error) tea.Cmd {
				if err != nil {
					return m.record("cd", args, errText(err), recUser, func(m *Model) tea.Cmd { return m.failed("/cd", err) })
				}
				if !r.Changed {
					line := "Already in " + m.showPath(r.Cwd) + "."
					return m.record("cd", args, line, recUser, noticeFallback(line))
				}
				line := "Moved to " + m.showPath(r.Cwd)
				return m.record("cd", args, line, recSystem, noticeFallback(line))
			})
		},
	})
}

// cdPath unquotes the argument and expands a leading ~.
func cdPath(arg, home string) string {
	p := strings.TrimSpace(arg)
	if len(p) >= 2 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// featureSessionMove is session.move: /cd moves the whole session.
const featureSessionMove = "session_move"

// cdAskID is the id of /cd's trust prompt.
const cdAskID = "cd-trust"

type sessionMoved struct {
	Primary  string `json:"primary"`
	Previous string `json:"previous"`
	Changed  bool   `json:"changed"`
}

// cdMove is Claude Code's /cd (TOOL-77): the whole session moves (primary
// root, working directory; instructions and settings from the next turn).
// session.move {check} refuses a bad path at once ("Couldn't find a
// directory at x.", "x isn't a directory. Did you mean y?") or reports
// "Already in x."; a directory the user has not trusted asks first
// ("Moving to a new directory:" … "No, stay put" / "Yes, move here").
func (m *Model) cdMove(args, path string) tea.Cmd {
	return call(m, "session.move", map[string]any{"session_id": m.sid(), "path": path, "check": true}, func(m *Model, r sessionMoved, err error) tea.Cmd {
		if err != nil {
			return m.record("cd", args, errText(err), recUser, func(m *Model) tea.Cmd { return m.failed("/cd", err) })
		}
		if !r.Changed {
			line := "Already in " + m.showPath(r.Primary) + "."
			return m.record("cd", args, line, recUser, noticeFallback(line))
		}
		dir := r.Primary
		link, caps := m.o.Link, m.o.Caps
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			info, need, err := TrustNeeded(ctx, link, caps, dir)
			return cdTrustMsg{args: args, dir: dir, ask: need, info: info, err: err}
		}
	})
}

// cdTrustMsg carries the trust check of a /cd target.
type cdTrustMsg struct {
	args, dir string
	ask       bool
	info      dialogs.TrustInfo
	err       error
}

// listJoin is Claude Code's list text (cT): "a", "a and b", "a, b, and
// c"; past max items "a, b, and N more".
func listJoin(items []string, max int) string {
	switch {
	case len(items) == 0:
		return ""
	case max > 0 && len(items) > max:
		head := items[:max]
		if len(head) == 1 {
			return fmt.Sprintf("%s and %d more", head[0], len(items)-max)
		}
		return fmt.Sprintf("%s, and %d more", strings.Join(head, ", "), len(items)-max)
	case len(items) == 1:
		return items[0]
	case len(items) == 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
}

// dirTrust is Claude Code 2.1.337's directory trust prompt (zXn) for /cd
// ("Moving to a new directory:") and /add-dir ("Adding a new
// directory:").
type dirTrust struct {
	id     string
	dir    string
	info   dialogs.TrustInfo
	adding bool
	// inherited: /cd moved into a folder trusted only through a folder
	// above it whose own settings pre-approve tools or add directories
	// (Claude Code 2.1.341's "Now in a new directory:").
	inherited bool
	yes       func() tea.Cmd
	no        func() tea.Cmd
}

func (m *Model) dirTrustMenu(t dirTrust) *kit.Menu {
	env := m.env()
	th, g := env.Theme, env.Glyphs
	heading, yes, no := "Moving to a new directory:", "Yes, move here", "No, stay put"
	switch {
	case t.adding:
		heading, yes, no = "Adding a new directory:", "Yes, add it", "No, leave it out"
	case t.inherited:
		heading, yes, no = "Now in a new directory:", "Yes, trust it and apply them", "No, keep them off"
	}
	sel := dialogs.NewSelect([]dialogs.Option{{Label: no, Value: "no"}, {Label: yes, Value: "yes"}})
	sel.HideIndexes, sel.NoDigits = true, true // live: "2" does nothing
	info := t.info
	return &kit.Menu{
		// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-cd-*,
		// cc-add-dir-*): the rule and heading in the warning colour, a
		// blank line, the bold path.
		// 2.1.358 (live, OWN-122): the rule is `▔`, as on the other
		// slash-command dialogs.
		PaneID: t.id, Heading: heading, HeadingTok: theme.Warning, RuleTok: theme.Warning, UpperRule: true, Indent: 1,
		// The path in full, as Claude Code shows it (also the home folder).
		Subtitle: []string{"", "  " + dialogs.TitleSpec.Render(term.Sanitize(kit.Clean(t.dir), term.Inline))},
		Wrapped: func(env dialogs.Env, w int) []string {
			tw := max(w-4, 20)
			var out []string
			para := func(render func(string) string, text string) {
				out = append(out, "")
				for _, l := range term.Wrap(text, tw) {
					out = append(out, "  "+render(l))
				}
			}
			plain := func(s string) string { return s }
			if t.inherited {
				// cc-cd-subperms: the paragraph, a blank line, the
				// grants with their note, the guide.
				para(plain, "Its settings declare project permission rules and/or additional directories. They apply only if you trust this directory explicitly (it is trusted through a parent directory so far).")
				out = append(out, "")
				if d := info.Disclosures; d != nil {
					for _, w := range dirGrantWarnings(d) {
						for _, l := range term.Wrap(g.Warning+" "+w, tw) {
							out = append(out, "  "+th.Spec(theme.Warning).Merge(theme.Spec{Bold: true}).Render(l))
						}
					}
				}
				for _, l := range term.Wrap("These apply to this session only if you trust it. Only proceed if you trust this configuration.", tw) {
					out = append(out, "  "+th.Render(theme.Subtle, l))
				}
				return append(out, "  "+dialogs.SecurityGuide(env, w))
			}
			if info.RepoRoot != "" {
				para(plain, "This directory is part of the repository at "+term.Sanitize(kit.Clean(info.RepoRoot), term.Inline)+". Trusting it trusts that whole repository, including its other worktrees and subdirectories.")
			}
			body := "sxh'll be able to read, edit, and execute files here."
			if t.adding {
				body += " Its skills, commands, and agents load and can run commands, and so can the git settings of its repository. Your answer holds for this session. Starting sxh in this directory and trusting it there lasts, and covers its whole repository or everything below it."
			}
			para(plain, "This session hasn't worked here before. Is this a directory you created or one you trust?")
			for _, l := range term.Wrap(body, tw) {
				out = append(out, "  "+l)
			}
			warn := func(s string) string { return th.Spec(theme.Warning).Merge(theme.Spec{Bold: true}).Render(s) }
			dim := func(s string) string { return th.Render(theme.Subtle, s) }
			// A blank line, the warnings with their note, the loads line
			// and the guide, with no blank line between them.
			out = append(out, "")
			first := true
			wline := func(text string) {
				first = false
				for _, l := range term.Wrap(g.Warning+" "+text, tw) {
					out = append(out, "  "+warn(l))
				}
			}
			// /add-dir names none of the folder's settings (Claude Code
			// 2.1.341, cc-add-dir-*): an added directory's project
			// settings do not apply to the session.
			if d := info.Disclosures; d != nil && !t.adding {
				for _, w := range dirGrantWarnings(d) {
					wline(w)
				}
				if len(d.HookSources) > 0 {
					wline("This directory configures hooks that run commands, declared in " + listJoin(d.HookSources, 0))
				}
				if len(d.HelperSources) > 0 {
					wline("This directory runs commands on the session's behalf (auth / header helpers), declared in " + listJoin(d.HelperSources, 0))
				}
				if !first {
					for _, l := range term.Wrap("These will apply to this session as soon as you move. Only proceed if you trust this configuration.", tw) {
						out = append(out, "  "+dim(l))
					}
				}
			}
			if d := info.Disclosures; d != nil && len(d.SettingsFiles) > 0 && !t.adding {
				for _, l := range term.Wrap("Trusting it loads "+listJoin(d.SettingsFiles, 0)+".", tw) {
					out = append(out, "  "+l)
				}
			}
			// Claude Code 2.1.351 (live, captures/cc-2.1.351/tui/cd-trust-*):
			// /cd writes "Files here can run code…" before the guide;
			// /add-dir only the guide.
			if t.adding {
				return append(out, "  "+dialogs.SecurityGuide(env, w))
			}
			for _, l := range dialogs.FilesGuide(env, tw, w) {
				out = append(out, "  "+l)
			}
			return out
		},
		Sel:  sel,
		Hint: "enter to confirm · esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			if o.Value != "yes" {
				return t.no()
			}
			return t.yes()
		},
		Cancel: t.no,
	}
}

// dirGrantWarnings are the directory prompt's warnings for the tool
// permissions and directories a folder's settings pre-approve.
func dirGrantWarnings(d *dialogs.TrustDisclosures) []string {
	var out []string
	if len(d.AllowRules.Sources) > 0 {
		out = append(out, fmt.Sprintf("This directory pre-approves %d %s in %s: %s", d.AllowRules.Count, pluralWord(d.AllowRules.Count, "tool permission", "tool permissions"),
			listJoin(d.AllowRules.Sources, 0), listJoin(d.AllowRules.Items, 8)))
	}
	if len(d.AdditionalDirectories.Sources) > 0 {
		out = append(out, fmt.Sprintf("This directory grants access to %d additional %s in %s: %s", d.AdditionalDirectories.Count, pluralWord(d.AdditionalDirectories.Count, "directory", "directories"),
			listJoin(d.AdditionalDirectories.Sources, 0), listJoin(d.AdditionalDirectories.Items, 6)))
	}
	return out
}

// pluralWord picks the singular or plural form.
func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (m *Model) cdTrusted(msg cdTrustMsg) tea.Cmd {
	if msg.err != nil || (msg.info.Disclosures != nil && msg.info.Disclosures.Unreadable) {
		// Claude Code: the settings of the target can't be read, so the
		// prompt could not say what trusting applies.
		line := "Couldn't move to " + m.showPath(msg.dir) + ": its settings can't be checked from here. Run sxh there to review them."
		return m.record("cd", msg.args, line, recUser, noticeFallback(line))
	}
	if msg.info.InheritedRules() {
		// Claude Code 2.1.341 (cc-cd-subperms): the session moves, then
		// asks whether the folder's own rules apply; either answer
		// records "Moved to x".
		return m.cdMoveThen(msg.args, msg.dir, func(m *Model, record func() tea.Cmd) tea.Cmd {
			return m.Push(m.dirTrustMenu(dirTrust{
				id: cdAskID, dir: msg.dir, info: msg.info, inherited: true,
				yes: func() tea.Cmd {
					return tea.Batch(dialogs.Close(cdAskID, ""), call(m, "workspace.trust.set", map[string]any{"path": msg.info.Path, "trusted": true},
						func(m *Model, _ json.RawMessage, _ error) tea.Cmd { return record() }))
				},
				no: func() tea.Cmd { return tea.Batch(dialogs.Close(cdAskID, ""), record()) },
			}))
		})
	}
	if !msg.ask {
		return m.cdDo(msg.args, msg.dir, false)
	}
	return m.Push(m.dirTrustMenu(dirTrust{
		id: cdAskID, dir: msg.dir, info: msg.info,
		yes: func() tea.Cmd { return tea.Batch(dialogs.Close(cdAskID, ""), m.cdDo(msg.args, msg.dir, true)) },
		no: func() tea.Cmd {
			line := "Staying in " + m.showPath(m.cwdPath())
			return tea.Batch(dialogs.Close(cdAskID, ""), m.record("cd", msg.args, line, recUser, noticeFallback(line)))
		},
	}))
}

// cdModelMessage is what the model is told after /cd (Claude Code's
// modelMessage of the move, in a system reminder). sxh rebuilds the
// environment block and reads the instruction files at every model call,
// so Claude Code's notes on a stale environment block and the new
// CLAUDE.md text are not needed.
func cdModelMessage(dir string) string {
	return "The session's working directory has changed to " + dir + " (via /cd). All tool calls and relative paths now resolve from " + dir +
		". Project settings (permission rules, hooks), project MCP servers, and project skills now come from " + dir + "; its instruction files, if any, are in the system prompt."
}

// cdDo trusts dir when asked to, then moves the session there.
func (m *Model) cdDo(args, dir string, trust bool) tea.Cmd {
	move := func(m *Model) tea.Cmd {
		return m.cdMoveThen(args, dir, func(_ *Model, record func() tea.Cmd) tea.Cmd { return record() })
	}
	if !trust {
		return move(m)
	}
	return call(m, "workspace.trust.set", map[string]any{"path": dir, "trusted": true}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
		return move(m) // as Claude Code, a failure to save trust only logs
	})
}

// cdMoveThen moves the session to dir, then hands then what records the
// move ("Moved to x"); a failed move is recorded at once.
func (m *Model) cdMoveThen(args, dir string, then func(m *Model, record func() tea.Cmd) tea.Cmd) tea.Cmd {
	return call(m, "session.move", map[string]any{"session_id": m.sid(), "path": dir}, func(m *Model, r sessionMoved, err error) tea.Cmd {
		if err != nil {
			line := "Couldn't move to " + m.showPath(dir) + ". The directory may no longer exist, or the session couldn't be moved. Staying in " + m.showPath(m.cwdPath()) + "."
			return m.record("cd", args, line, recUser, func(m *Model) tea.Cmd { return m.failed("/cd", err) })
		}
		lines := []string{"Moved to " + m.showPath(r.Primary)}
		if m.s.PermissionMode() == ModeBypass && len(state.PendingMCP(m.s)) > 0 {
			// Project MCP servers wait for approval; bypass mode does
			// not approve them (Claude Code's note).
			lines = append(lines, "MCP servers here that aren't approved yet stayed off · run sxh here without bypass permissions to approve them")
		}
		line := strings.Join(lines, "\n")
		return then(m, func() tea.Cmd {
			return m.recordMeta("cd", args, line, recSystem, noticeFallback(line), []string{cdModelMessage(r.Primary)})
		})
	})
}

// cwdPath is the session's working directory (its primary root when the
// shell has not moved).
func (m *Model) cwdPath() string {
	if d := m.s.Cwd(); d != "" {
		return d
	}
	return m.workspacePath()
}

// Claude Code prints the directories of /cd's texts in bold.
var cdBold = []*regexp.Regexp{
	regexp.MustCompile(`^Moved to (.+)$`),
	regexp.MustCompile(`^Already in (.+)\.$`),
	regexp.MustCompile(`^Staying in (.+)$`),
	regexp.MustCompile(`^Couldn't find a directory at (.+)\.$`),
	regexp.MustCompile(`^(.+) isn't a directory\. Did you mean (.+)\?$`),
	regexp.MustCompile(`^Couldn't move to (.+?): its settings can't be checked from here\.`),
	// The Cd rules (CMD-41): the directory, and the rule or the patterns.
	regexp.MustCompile(`^Can't move to (.+?) — /cd is turned off by the (.+?) rule in `),
	regexp.MustCompile(`^Can't move to (.+?) — it's excluded by the (.+?) rule in `),
	regexp.MustCompile(`^Can't move to (.+?) — /cd is limited to directories matching (.+?)\. Pick a matching directory`),
	regexp.MustCompile(`^Couldn't move to (.+?)\. The directory may no longer exist, or the session couldn't be moved\. Staying in (.+)\.$`),
}

func init() {
	styleRecords["cd"] = func(th *theme.Theme, line string) string {
		for _, re := range cdBold {
			if re.MatchString(line) {
				return styleMatches(th, re, line)
			}
		}
		return line
	}
}
