package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /add-dir [path] and /remove-dir <path> (the /add-dir half of CMD-41):
// session.add_dir, session.remove_dir and workspace.roots (BE-D1,
// docs/protocol/workspace.md). sxh-daemon wants an absolute path of a directory
// on its host: `~` is expanded and a relative path is resolved against
// the session's workspace here; whether the directory exists is the
// daemon's call. A change applies from the next turn.

// workspaceRoots is the result of the three methods.
type workspaceRoots struct {
	Primary string   `json:"primary"`
	Roots   []string `json:"roots"`
	Added   string   `json:"added"`
	Removed string   `json:"removed"`
	// Inside, Loads and Included answer /add-dir of a folder inside the
	// working directory: the folder, what loads from it ("skills",
	// "agents") and whether it was already loaded.
	Inside   string   `json:"inside"`
	Loads    []string `json:"loads"`
	Included bool     `json:"included"`
}

// /add-dir outcomes are user records, as in Claude Code 2.1.336 ("Added
// x as a working directory for this session", "Path x was not found.";
// docs/cc-parity/local-command-records.md). Without a path, /add-dir
// opens Claude Code's "Add directory to workspace" dialog (TOOL-66):
// Enter adds the typed directory (a refusal stays in the dialog), Esc
// keeps "Did not add a working directory.". /remove-dir is sxh's own.

// addDirID is the id of the /add-dir dialog, addDirAskID the id of the
// confirmation /add-dir <path> asks first, addDirTrustID the id of the
// trust prompt before an untrusted directory is added.
const (
	addDirID      = "add-dir"
	addDirAskID   = "add-dir-ask"
	addDirTrustID = "add-dir-trust"
	// addDirManage follows every success text, dim (Claude Code
	// 2.1.337's `${text} ${dim("· /permissions to manage")}`).
	addDirManage = " · /permissions to manage"
	// addDirHelp is the dialogs' help line.
	addDirHelp = "sxh will be able to read files in this directory and make edits when auto-accept edits is on."
	// featureAddDirCheck is session.add_dir {check: true}.
	featureAddDirCheck = "add_dir_check"
)

func init() {
	commands.Register(&commands.Command{
		Name: "add-dir", ArgHint: "<path>",
		Description: "Add a working directory",
		Gate:        string(daemonlink.GateRoots),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				return m.openAddDir()
			}
			path := m.resolveDir(args)
			if m.gate(featureAddDirCheck) {
				return m.addDirAsk(args, path)
			}
			return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
				text := m.addDirOutcome(path, args, r, err)
				if t, ok := m.insideCwdText(path, args, r); ok && err == nil && r.Added == "" {
					text = t
				}
				fallback := noticeFallback(text)
				if err != nil {
					// Claude Code: "Path x was not found." as a user record.
					fallback = func(m *Model) tea.Cmd { return m.failed("session.add_dir", err) }
				}
				return tea.Batch(m.record("add-dir", args, text, recUser, fallback))
			})
		},
	})
	commands.Register(&commands.Command{
		Name: "remove-dir", ArgHint: "<path>",
		Description: "Remove an additional working directory from this session",
		Gate:        string(daemonlink.GateRoots),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				m.toast("Usage: /remove-dir <path> · /status lists the directories", 5*time.Second)
				return nil
			}
			path := m.resolveDir(args)
			return call(m, "session.remove_dir", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
				if err != nil {
					return m.failed("session.remove_dir", err)
				}
				removed := r.Removed
				if removed == "" {
					removed = path
				}
				return m.Push(kit.NewNotice("notice", theme.Text,
					"Removed "+m.showPath(removed)+" from the working directories · applies from the next turn", m.rootsLine(r)))
			})
		},
	})
}

// resolveDir turns the argument into an absolute path: quotes are
// dropped, a leading ~ is the home directory and a relative path is
// resolved against the session's workspace.
func (m *Model) resolveDir(arg string) string {
	p := strings.TrimSpace(arg)
	if len(p) >= 2 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home := m.o.Term.Home
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(m.workspacePath(), p)
	}
	return filepath.Clean(p)
}

func (m *Model) showPath(p string) string { return term.HomeRel(kit.Clean(p), m.o.Term.Home) }

// rootsLine lists the primary root and the additional ones.
func (m *Model) rootsLine(r workspaceRoots) string {
	parts := []string{m.showPath(r.Primary) + " (primary)"}
	for _, p := range r.Roots {
		parts = append(parts, m.showPath(p))
	}
	return "Workspace roots: " + strings.Join(parts, " · ")
}

// openAddDir opens the /add-dir dialog: a directory path field, as
// Claude Code's "Add directory to workspace". Enter on an empty field
// says "Give a directory path."; a refusal, or a directory already
// covered by a working directory other than the original one, stays in
// the field as an error; a subdirectory of the original working
// directory closes with Claude Code's text for it.
func (m *Model) openAddDir() tea.Cmd {
	d := &kit.Input{
		InputID: addDirID, Heading: "Add directory to workspace",
		Help:        []string{"  " + kit.Dim(m.env(), addDirHelp)},
		Caption:     "Directory path",
		Placeholder: "../other-project",
		Prompt:      true,
		Hint:        "enter to add · esc to cancel",
		Stay:        true,
		EmptyErr:    "Give a directory path.",
		Suggest:     m.dirSuggestions,
	}
	d.Submit = func(v string) tea.Cmd {
		path := m.resolveDir(v)
		add := func(m *Model) tea.Cmd {
			return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
				if err != nil {
					d.Err = m.addDirOutcome(path, v, r, err)
					return nil
				}
				if r.Added == "" {
					if text, ok := m.insideCwdText(path, v, r); ok {
						return tea.Batch(dialogs.Close(addDirID, ""), m.record("add-dir", "", text, recUser, noticeFallback(text)))
					}
					d.Err = m.addDirOutcome(path, v, r, nil)
					return nil
				}
				text := m.addDirOutcome(path, v, r, nil)
				return tea.Batch(dialogs.Close(addDirID, ""), m.record("add-dir", "", text, recUser, noticeFallback(text)))
			})
		}
		if !m.gate(featureAddDirCheck) {
			return add(m)
		}
		// Check first: an untrusted directory asks before it is added.
		return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path, "check": true}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
			if err != nil || r.Added == "" {
				return add(m)
			}
			abs := r.Added
			return m.addDirTrust(abs, func(m *Model) tea.Cmd { return add(m) }, func(m *Model) tea.Cmd {
				text := "Did not add " + m.showPath(abs) + " as a working directory."
				return tea.Batch(dialogs.Close(addDirID, ""), m.record("add-dir", "", text, recUser, toastFallback(text, 4*time.Second)))
			})
		})
	}
	d.Cancel = func() tea.Cmd {
		const text = "Did not add a working directory."
		return m.record("add-dir", "", text, recUser, toastFallback(text, 4*time.Second))
	}
	return m.Push(d)
}

// addDirTrustMsg carries the trust check of an /add-dir target.
type addDirTrustMsg struct {
	dir     string
	ask     bool
	info    dialogs.TrustInfo
	yes, no func(m *Model) tea.Cmd
}

// addDirTrust asks Claude Code's "Adding a new directory:" before an
// untrusted directory is added (its EJt), then runs yes or no; a trusted
// directory (or a daemon without workspace trust) goes on at once.
func (m *Model) addDirTrust(dir string, yes, no func(m *Model) tea.Cmd) tea.Cmd {
	link, caps := m.o.Link, m.o.Caps
	return async(func() func(*Model) tea.Cmd {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, need, _ := TrustNeeded(ctx, link, caps, dir)
		msg := addDirTrustMsg{dir: dir, ask: need, info: info, yes: yes, no: no}
		return func(m *Model) tea.Cmd { return m.addDirTrusted(msg) }
	})
}

func (m *Model) addDirTrusted(msg addDirTrustMsg) tea.Cmd {
	if !msg.ask {
		return msg.yes(m)
	}
	return m.Push(m.dirTrustMenu(dirTrust{
		id: addDirTrustID, dir: msg.dir, info: msg.info, adding: true,
		yes: func() tea.Cmd {
			// The answer holds for this session: trusting is recorded as
			// /cd does (a failure to save it only logs there too).
			return tea.Batch(dialogs.Close(addDirTrustID, ""), call(m, "workspace.trust.set", map[string]any{"path": msg.dir, "trusted": true},
				func(m *Model, _ json.RawMessage, _ error) tea.Cmd { return msg.yes(m) }))
		},
		no: func() tea.Cmd { return tea.Batch(dialogs.Close(addDirTrustID, ""), msg.no(m)) },
	}))
}

// insideCwdText is Claude Code 2.1.341's text for a folder inside the
// original working directory (its e2o), named as typed: "loading its
// skills, commands, and agents for this session", "its … are already
// included for this session", or, when the session disables them (safe
// mode, the project setting source off, managed
// strictPluginOnlyCustomization), "… are disabled in this session, so
// nothing was loaded". What loads is r.Loads: skills (with their
// commands) and agents.
func (m *Model) insideCwdText(path, shown string, r workspaceRoots) (string, bool) {
	if !m.insideCwd(path, r) {
		return "", false
	}
	head := addDirShown(path, shown, m) + " is inside the current working directory " + m.showPath(r.Primary)
	kinds := ""
	switch {
	case slices.Contains(r.Loads, "skills") && slices.Contains(r.Loads, "agents"):
		kinds = "skills, commands, and agents"
	case slices.Contains(r.Loads, "skills"):
		kinds = "skills and commands"
	case slices.Contains(r.Loads, "agents"):
		kinds = "agents"
	}
	switch {
	case r.Inside == "" || kinds == "":
		return head + "; skills, commands, and agents from additional directories are disabled in this session, so nothing was loaded.", true
	case r.Included:
		return head + "; its " + kinds + " are already included for this session.", true
	}
	return head + "; loading its " + kinds + " for this session.", true
}

// insideCwd reports a folder inside the original working directory that
// is neither it nor covered by an additional one.
func (m *Model) insideCwd(path string, r workspaceRoots) bool {
	p := filepath.Clean(path)
	if m.exactRoot(path, r) || !within(r.Primary, p) {
		return false
	}
	for _, root := range r.Roots {
		if within(root, p) {
			return false
		}
	}
	return true
}

// addDirShown is the directory as /add-dir names it: as typed, as Claude
// Code 2.1.341 names it ("./sub/ is inside …", ". is already the current
// working directory."), else the path.
func addDirShown(path, shown string, m *Model) string {
	if t := strings.TrimSpace(shown); t != "" {
		return t
	}
	return m.showPath(path)
}

// addDirOutcome is Claude Code's text for an /add-dir result; shown is
// the directory as typed ("" for path).
func (m *Model) addDirOutcome(path, shown string, r workspaceRoots, err error) string {
	if err != nil {
		return errText(err)
	}
	if r.Added != "" {
		return "Added " + m.showPath(r.Added) + " as a working directory for this session" + addDirManage
	}
	p := filepath.Clean(path)
	name := addDirShown(path, shown, m)
	switch {
	case p == filepath.Clean(r.Primary):
		return name + " is already the current working directory."
	case m.exactRoot(path, r):
		return name + " is already added as a working directory."
	}
	for _, root := range r.Roots {
		if within(root, p) {
			return name + " is already accessible within the additional working directory " + m.showPath(root) + "."
		}
	}
	return name + " is already accessible within the current working directory " + m.showPath(r.Primary) + "."
}

// exactRoot reports whether path is the primary root or an additional one.
func (m *Model) exactRoot(path string, r workspaceRoots) bool {
	p := filepath.Clean(path)
	if p == filepath.Clean(r.Primary) {
		return true
	}
	for _, root := range r.Roots {
		if p == filepath.Clean(root) {
			return true
		}
	}
	return false
}

// within reports whether path is root or below it.
func within(root, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// addDirAsk is Claude Code's /add-dir <path> (TOOL-75): a bad path, or one
// already covered, is reported at once; otherwise "Add directory to
// workspace" asks "Yes, for this session", "Yes, and remember this
// directory" (saved to the local settings' permissions.additionalDirectories)
// or "No".
func (m *Model) addDirAsk(args, path string) tea.Cmd {
	return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path, "check": true}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
		if err == nil && r.Added == "" && m.insideCwd(path, r) {
			// A folder inside the working directory: no question; its
			// skills, commands and agents load.
			return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
				text := m.addDirOutcome(path, args, r, err)
				fallback := noticeFallback(text)
				if err != nil {
					fallback = func(m *Model) tea.Cmd { return m.failed("session.add_dir", err) }
				} else if t, ok := m.insideCwdText(path, args, r); ok && r.Added == "" {
					text = t
					fallback = noticeFallback(text)
				}
				return m.record("add-dir", args, text, recUser, fallback)
			})
		}
		if err != nil || r.Added == "" {
			text := m.addDirOutcome(path, args, r, err)
			fallback := noticeFallback(text)
			if err != nil {
				fallback = func(m *Model) tea.Cmd { return m.failed("session.add_dir", err) }
			}
			return m.record("add-dir", args, text, recUser, fallback)
		}
		abs := r.Added
		declined := func() tea.Cmd {
			text := "Did not add " + m.showPath(abs) + " as a working directory."
			return m.record("add-dir", args, text, recUser, toastFallback(text, 4*time.Second))
		}
		return m.addDirTrust(abs, func(m *Model) tea.Cmd { return m.addDirAskMenu(args, abs, declined) }, func(m *Model) tea.Cmd {
			// Claude Code names the path as typed here.
			text := "Did not add " + strings.TrimSpace(args) + " as a working directory."
			return m.record("add-dir", args, text, recUser, toastFallback(text, 4*time.Second))
		})
	})
}

// addDirAskMenu is /add-dir <path>'s "Add directory to workspace" menu.
func (m *Model) addDirAskMenu(args, abs string, declined func() tea.Cmd) tea.Cmd {
	{
		opts := []dialogs.Option{
			{Label: "Yes, for this session", Value: "yes-session"},
			{Label: "Yes, and remember this directory", Value: "yes-remember"},
			{Label: "No", Value: "no"},
		}
		return m.Push(&kit.Menu{
			PaneID: addDirAskID, Heading: "Add directory to workspace",
			Subtitle: []string{
				"  " + m.env().Theme.Render(theme.Suggestion, m.showPath(abs)),
				"  " + kit.Dim(m.env(), addDirHelp),
			},
			Sel: dialogs.NewSelect(opts),
			// Claude Code 2.1.341 (live, cc-clear-adddir-menu).
			Hint: "enter to confirm · esc to cancel",
			Choose: func(o dialogs.Option) tea.Cmd {
				closeCmd := dialogs.Close(addDirAskID, "")
				if o.Value == "no" {
					return tea.Batch(closeCmd, declined())
				}
				return tea.Batch(closeCmd, m.addDirConfirmed(args, abs, o.Value == "yes-remember"))
			},
			Cancel: func() tea.Cmd { return tea.Batch(dialogs.Close(addDirAskID, ""), declined()) },
		})
	}
}

// addDirConfirmed adds abs and, when remember is set, appends it to the
// local settings' permissions.additionalDirectories, with Claude Code's
// texts ("… and saved to local settings", "Couldn't save it to local
// settings: …").
func (m *Model) addDirConfirmed(args, abs string, remember bool) tea.Cmd {
	return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": abs}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
		if err != nil || !remember {
			text := m.addDirOutcome(abs, "", r, err)
			fallback := noticeFallback(text)
			if err != nil {
				fallback = func(m *Model) tea.Cmd { return m.failed("session.add_dir", err) }
			}
			return tea.Batch(m.record("add-dir", args, text, recUser, fallback))
		}
		added := r.Added
		if added == "" {
			added = abs
		}
		return call(m, "settings.update", map[string]any{
			"session_id": m.sid(), "scope": "local", "key": "permissions.additionalDirectories", "op": "add", "value": []string{added},
		}, func(m *Model, _ json.RawMessage, serr error) tea.Cmd {
			text := "Added " + m.showPath(added) + " as a working directory and saved to local settings" + addDirManage
			if serr != nil {
				text = "Added " + m.showPath(added) + " as a working directory. Couldn't save it to local settings: " + errText(serr) + addDirManage
			}
			return tea.Batch(m.record("add-dir", args, text, recUser, noticeFallback(text)))
		})
	})
}

// dirSuggestions completes the directory typed in the /add-dir dialog as
// Claude Code does (TOOL-76): the part after the last "/" is a
// case-insensitive prefix of the non-hidden subdirectories of the part
// before it (resolved like /add-dir's argument), at most 10; Tab puts the
// directory's path and a "/" in the field. It reads this client's file
// system, which is sxh-daemon's when both run on the same machine.
func (m *Model) dirSuggestions(value string) []kit.Suggestion {
	return dirSuggest(value, m.workspacePath(), m.o.Term.Home)
}

func dirSuggest(value, base, home string) []kit.Suggestion {
	if value == "" {
		return nil
	}
	dirPart, prefix := "", value
	if i := strings.LastIndex(value, "/"); i >= 0 {
		dirPart, prefix = value[:i+1], value[i+1:]
	}
	dir := dirPart
	switch {
	case dir == "":
		dir = base
	case dir == "~/" || strings.HasPrefix(dir, "~/"):
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	case !filepath.IsAbs(dir):
		dir = filepath.Join(base, dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	lp := strings.ToLower(prefix)
	var out []kit.Suggestion
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || !strings.HasPrefix(strings.ToLower(e.Name()), lp) {
			continue
		}
		out = append(out, kit.Suggestion{Value: filepath.Join(dir, e.Name()) + "/", Display: e.Name() + "/"})
		if len(out) == 10 {
			break
		}
	}
	return out
}

// Claude Code prints the directories of /add-dir's texts in bold and
// "· /permissions to manage" dim.
var addDirBold = []*regexp.Regexp{
	regexp.MustCompile(`^Added (.+?) as a working directory`),
	regexp.MustCompile(`^Did not add (.+) as a working directory\.$`),
	regexp.MustCompile(`^(.+?) is inside the current working directory (.+?);`),
	regexp.MustCompile(`^Path (.+) was not found\.$`),
	regexp.MustCompile(`^(.+) is not a directory\. Did you mean to add the parent directory (.+)\?$`),
}

func init() {
	styleRecords["add-dir"] = func(th *theme.Theme, line string) string {
		suffix := ""
		if l, ok := strings.CutSuffix(line, addDirManage); ok {
			line, suffix = l, " "+th.Render(theme.Subtle, strings.TrimPrefix(addDirManage, " "))
		}
		for _, re := range addDirBold {
			if re.MatchString(line) {
				line = styleMatches(th, re, line)
				break
			}
		}
		return line + suffix
	}
}
