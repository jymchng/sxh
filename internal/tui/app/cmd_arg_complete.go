package app

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	"github.com/sxh-io/sxh/internal/tui/dialogs/modelpick"
	"github.com/sxh-io/sxh/internal/tui/dialogs/resume"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Argument completions of the slash commands (CMD-53), as Claude Code
// 2.1.337's typeahead offers them (JRe; getArgumentCompletions, Ust):
//
//   - /add-dir and /cd complete directories (rZ, dAr): the folders of the
//     typed path that do not start with a dot, ten at most, "name/" with
//     the description "directory"; taking one writes its full path and a
//     slash and lists the next level.
//   - /resume <text> lists the sessions whose title holds the text (ten
//     at most): the title and "<age> · <branch> · <size>"; taking one
//     resumes it.
//   - /color, /tui, /effort, /model, /config and /mcp have a provider
//     (commands.Command.Complete): fixed values, the model's effort
//     levels with their descriptions, the model list, the /config keys
//     ("theme=" with its values, then "theme=dark"), and /mcp's verbs and
//     servers.
//
// Twelve provider rows at most are offered (jRo).

const (
	argMaxRows   = 12 // Claude Code's jRo
	dirMaxRows   = 10
	titleMaxRows = 10
	dirScanLimit = 5000 // Claude Code's $st
	dirCacheTTL  = 5 * time.Second
)

// dirCommands are Claude Code's rZ: the commands whose argument is a
// directory.
var dirCommands = map[string]bool{"add-dir": true, "cd": true}

// argState holds what the completions read from the daemon or the disk.
type argState struct {
	dirs map[string]dirScan
	// MCP servers (/mcp <verb> …), read again when the extensions change.
	mcp        []mcpdlg.Server
	mcpRev     any
	mcpLoaded  bool
	mcpLoading bool
	// Sessions (/resume <text>), read again after titleTTL.
	sessions        []resume.Session
	sessionsAt      time.Time
	sessionsLoaded  bool
	sessionsLoading bool
}

type dirScan struct {
	names []string
	at    time.Time
}

const titleTTL = 30 * time.Second

func argStateOf(m *Model) *argState { return feature[argState](m, "arg-complete") }

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		m.comp.SetCommandArgs(m.commandArgs)
		for name, fn := range argCompleters {
			if c, ok := commands.Lookup(name); ok && c.Complete == nil {
				c.Complete = fn
			}
		}
		return nil
	})
	// What a completion needs from the daemon is fetched while its
	// command is being typed.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd { return m.argFetch() })
}

// argCompleters are the providers of the built-in commands.
var argCompleters = map[string]func(h commands.Host, args []string, partial string) []commands.Completion{
	"color": func(_ commands.Host, args []string, partial string) []commands.Completion {
		return commands.FixedCompletions(commands.Values(append(append([]string{}, ccColorOrder...), "default")...), args, partial)
	},
	"tui": func(_ commands.Host, args []string, partial string) []commands.Completion {
		return commands.FixedCompletions(commands.Values("classic", "fullscreen"), args, partial)
	},
	"effort": func(h commands.Host, args []string, partial string) []commands.Completion {
		m := modelOf(h)
		if m == nil {
			return nil
		}
		levels := m.currentEffortLevels()
		if len(levels) == 0 {
			levels = defaultEffortLevels
		}
		var items []commands.Completion
		for _, l := range levels {
			items = append(items, commands.Completion{Value: l, Description: effortDescription(l)})
		}
		items = append(items, commands.Completion{Value: "auto", Description: "Use the default level"})
		if m.ultracodeAvailable(effortTarget{levels: levels}) {
			items = append(items, commands.Completion{Value: "ultracode", Description: "Dynamic workflows on every task, this session only"})
		}
		return commands.FixedCompletions(items, args, partial)
	},
	"model": func(h commands.Host, args []string, partial string) []commands.Completion {
		m := modelOf(h)
		if m == nil {
			return nil
		}
		return commands.FixedCompletions(m.modelCompletions(), args, partial)
	},
	"config": func(h commands.Host, _ []string, partial string) []commands.Completion {
		m := modelOf(h)
		if m == nil {
			return nil
		}
		return m.configCompletions(partial)
	},
	"mcp": func(h commands.Host, args []string, partial string) []commands.Completion {
		m := modelOf(h)
		if m == nil {
			return nil
		}
		return m.mcpCompletions(args, partial)
	},
}

// modelCompletions are the /model values: "default", then the models
// the picker lists, each with the picker's description.
func (m *Model) modelCompletions() []commands.Completion {
	def := "Use the default model"
	models := state.ModelCatalog(m.s)
	for _, mi := range models {
		if mi.Default {
			def += " (currently " + kit.Clean(displayName(mi)) + ")"
			break
		}
	}
	out := []commands.Completion{{Value: "default", Description: def}}
	seen := map[string]int{}
	for _, mi := range models {
		seen[mi.Model]++
	}
	for _, mi := range models {
		v := mi.Model
		if seen[v] > 1 && mi.Provider != "" {
			v = mi.Provider + "/" + v // the same id at two providers
		}
		desc := modelpick.Describe(mi)
		// A family row reads as in the picker: "Opus 5.6 · For complex
		// work and everyday tasks" (Claude Code 2.1.358, live, OWN-122;
		// its price is not shown, an owner decision).
		if (mi.Source == "picker" || mi.Source == state.SourceAlias) && mi.Description != "" {
			desc = kit.Clean(mi.Description)
		}
		out = append(out, commands.Completion{Value: v, Description: desc})
	}
	return out
}

// configCompletions are Claude Code's getConfigArgumentCompletions: the
// keys /config key=value takes that start with what was typed, each with
// its first four values ("true | false"); after "key=", its values.
func (m *Model) configCompletions(partial string) []commands.Completion {
	keys := m.configKeys()
	k, v, hasValue := strings.Cut(partial, "=")
	if !hasValue {
		p := strings.ToLower(partial)
		var out []commands.Completion
		for _, x := range keys {
			if strings.HasPrefix(strings.ToLower(x.id), p) {
				out = append(out, commands.Completion{Value: x.id + "=", Description: strings.Join(x.vals[:min(4, len(x.vals))], " | "), NoSpace: true})
			}
		}
		return out
	}
	var out []commands.Completion
	for _, x := range keys {
		if !strings.EqualFold(x.id, k) {
			continue
		}
		for _, o := range x.vals {
			if strings.HasPrefix(strings.ToLower(o), strings.ToLower(v)) {
				out = append(out, commands.Completion{Value: x.id + "=" + o, Final: true})
			}
		}
		break
	}
	return out
}

// mcpVerbs are Claude Code's /mcp verbs.
var mcpVerbs = []commands.Completion{
	{Value: "reconnect", Description: "Reconnect a server"},
	{Value: "enable", Description: "Turn a server on"},
	{Value: "disable", Description: "Turn a server off"},
}

// mcpCompletions are Claude Code's getMcpArgumentCompletions: the verbs,
// then the servers the verb applies to (the disabled ones for enable,
// the others for reconnect and disable) and "all".
func (m *Model) mcpCompletions(args []string, partial string) []commands.Completion {
	if len(args) == 0 {
		return commands.PrefixCompletions(mcpVerbs, partial)
	}
	verb := args[0]
	if verb != "reconnect" && verb != "enable" && verb != "disable" {
		return nil
	}
	typed := ""
	for _, a := range args[1:] {
		typed += a + " "
	}
	var items []commands.Completion
	for _, s := range argStateOf(m).mcp {
		if s.Name == "ide" || s.Name == "all" || s.Name != strings.Join(strings.Fields(s.Name), " ") {
			continue
		}
		off := !s.Enabled || s.Status == "disabled"
		if off != (verb == "enable") {
			continue
		}
		desc := ""
		switch {
		case s.Status == "failed":
			desc = "failed"
		case s.Status == "needs_auth" || s.Auth == "needs_auth":
			desc = "needs sign-in"
		}
		items = append(items, commands.Completion{Value: s.Name, Description: desc, Final: true})
	}
	all := commands.Completion{Value: "all", Final: true}
	if verb == "reconnect" {
		all.Description = "Servers that failed or need sign-in"
	}
	items = append(items, all)
	var out []commands.Completion
	for _, it := range commands.PrefixCompletions(items, typed+partial) {
		if strings.HasPrefix(it.Value, typed) {
			it.Value = it.Value[len(typed):]
			out = append(out, it)
		}
	}
	return out
}

// argCommand splits a "/name rest" draft and finds its built-in command
// (nil when the name is a custom command's, unknown or cannot run).
func (m *Model) argCommand(draft string) (c *commands.Command, typed, rest string) {
	sp := strings.IndexByte(draft, ' ')
	if !strings.HasPrefix(draft, "/") || sp < 2 {
		return nil, "", ""
	}
	typed, rest = draft[1:sp], draft[sp+1:]
	if m.isCustom(typed) {
		return nil, typed, rest
	}
	c, ok := commands.Lookup(typed)
	if !ok || !m.commandEnabled(c) || commands.Availability(c, m.gate) != "" {
		return nil, typed, rest
	}
	return c, typed, rest
}

// commandArgs lists the completions of the argument at the end of draft.
func (m *Model) commandArgs(draft string) composer.ArgList {
	c, typed, rest := m.argCommand(draft)
	if c == nil {
		if m.isCodeReview(typed) {
			return reviewFlagArgs("/"+typed, rest)
		}
		return composer.ArgList{}
	}
	head := "/" + typed
	switch {
	case dirCommands[c.Name]:
		if rest == "" || strings.TrimRight(rest, " \t") != rest {
			return composer.ArgList{Own: true}
		}
		l := m.dirArgs(head, rest)
		l.Own = true
		return l
	case c.Name == "resume":
		if q := strings.TrimSpace(rest); q != "" {
			l := m.titleArgs(q)
			l.Own = true
			return l
		}
		return composer.ArgList{Own: true}
	case c.Complete == nil:
		return composer.ArgList{}
	}
	// Claude Code's Ust: the words before the one at the caret are done.
	words := strings.Fields(rest)
	trailing := rest == "" || strings.TrimRight(rest, " \t") != rest
	partial, done := "", words
	if !trailing && len(words) > 0 {
		partial, done = words[len(words)-1], words[:len(words)-1]
	}
	base := strings.Join(append([]string{head}, done...), " ")
	items := c.Complete(host{m}, done, partial)
	if len(items) > argMaxRows {
		items = items[:argMaxRows]
	}
	list := composer.ArgList{Query: partial}
	for _, it := range items {
		final := it.Final || strings.EqualFold(it.Value, partial)
		repl := base + " " + it.Value
		if !final && !it.NoSpace {
			repl += " "
		}
		list.Rows = append(list.Rows, composer.ArgRow{Label: kit.Clean(it.Value), Desc: kit.Clean(it.Description), Replacement: repl, Partial: !final})
	}
	return list
}

// dirArgs are Claude Code's directory suggestions (dAr) for the path
// typed after head: a path ending in a slash lists that folder,
// otherwise its parent filtered by the last name.
func (m *Model) dirArgs(head, typed string) composer.ArgList {
	p := cdPath(typed, m.o.Term.Home)
	if !filepath.IsAbs(p) {
		base := m.cwdPath()
		if base == "" {
			return composer.ArgList{}
		}
		p = filepath.Join(base, p)
		if strings.HasSuffix(typed, "/") {
			p += "/"
		}
	}
	dir, prefix := filepath.Dir(p), filepath.Base(p)
	if strings.HasSuffix(typed, "/") || strings.HasSuffix(p, "/") {
		dir, prefix = filepath.Clean(p), ""
	}
	low := strings.ToLower(prefix)
	list := composer.ArgList{SelectFirst: true, Query: prefix}
	for _, name := range m.dirNames(dir) {
		if !strings.HasPrefix(strings.ToLower(name), low) {
			continue
		}
		list.Rows = append(list.Rows, composer.ArgRow{
			Label: kit.Clean(name) + "/", Desc: "directory",
			Replacement: head + " " + filepath.Join(dir, name) + "/", Partial: true,
		})
		if len(list.Rows) == dirMaxRows {
			break
		}
	}
	return list
}

// dirNames lists the folders of dir that do not start with a dot (read
// again after a few seconds).
func (m *Model) dirNames(dir string) []string {
	st := argStateOf(m)
	if sc, ok := st.dirs[dir]; ok && m.now.Sub(sc.at) < dirCacheTTL {
		return sc.names
	}
	var names []string
	if es, err := os.ReadDir(dir); err == nil {
		for _, e := range es {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			isDir := e.IsDir()
			if !isDir && e.Type()&os.ModeSymlink != 0 {
				if fi, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
					isDir = fi.IsDir()
				}
			}
			if isDir {
				names = append(names, e.Name())
			}
			if len(names) == dirScanLimit {
				break
			}
		}
	}
	if st.dirs == nil || len(st.dirs) > 64 {
		st.dirs = map[string]dirScan{}
	}
	st.dirs[dir] = dirScan{names: names, at: m.now}
	return names
}

// titleArgs are the sessions whose title holds q, newest first.
func (m *Model) titleArgs(q string) composer.ArgList {
	st := argStateOf(m)
	low := strings.ToLower(q)
	list := composer.ArgList{Query: q}
	for _, s := range st.sessions {
		name := kit.Clean(s.Name)
		if name == "" || s.ID == m.sid() || !strings.Contains(strings.ToLower(name), low) {
			continue
		}
		var parts []string
		if a := kit.Age(m.now, s.UpdatedAt); a != "" {
			parts = append(parts, a)
		}
		if b := s.BranchName(); b != "" {
			parts = append(parts, kit.Clean(b))
		}
		if s.SizeBytes != nil {
			parts = append(parts, kit.Bytes(*s.SizeBytes))
		}
		list.Rows = append(list.Rows, composer.ArgRow{Label: name, Desc: strings.Join(parts, " · "), Replacement: "/resume " + s.ID})
		if len(list.Rows) == titleMaxRows {
			break
		}
	}
	return list
}

// argFetch reads what the command being typed completes from: the MCP
// servers for "/mcp <verb> ", the sessions for "/resume <text>".
func (m *Model) argFetch() tea.Cmd {
	draft := m.comp.Value()
	if !strings.HasPrefix(draft, "/") || !strings.Contains(draft, " ") || strings.Contains(draft, "\n") {
		return nil
	}
	c, _, rest := m.argCommand(draft)
	if c == nil {
		return nil
	}
	st := argStateOf(m)
	switch c.Name {
	case "mcp":
		rev := m.s.Ext(kit.ExtRevKey)
		if st.mcpLoading || (st.mcpLoaded && st.mcpRev == rev) || len(strings.Fields(rest)) == 0 {
			return nil
		}
		st.mcpLoading = true
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
			st := argStateOf(m)
			st.mcpLoading, st.mcpLoaded, st.mcpRev = false, true, rev
			if err == nil {
				st.mcp = mcpVisible(l).Servers // not the editor's server "ide"
			}
			return nil
		})
	case "resume":
		if st.sessionsLoading || strings.TrimSpace(rest) == "" || (st.sessionsLoaded && m.now.Sub(st.sessionsAt) < titleTTL) {
			return nil
		}
		st.sessionsLoading = true
		return call(m, "session.list", map[string]any{"limit": 500}, func(m *Model, r struct {
			Sessions []resume.Session `json:"sessions"`
		}, err error) tea.Cmd {
			st := argStateOf(m)
			st.sessionsLoading, st.sessionsLoaded, st.sessionsAt = false, true, m.now
			if err == nil {
				list := withoutHubHolders(r.Sessions)
				sort.SliceStable(list, func(i, j int) bool { return list[i].UpdatedAt.After(list[j].UpdatedAt) })
				st.sessions = list
			}
			return nil
		})
	}
	return nil
}

// isCodeReview reports that typed names the bundled /code-review skill
// (or its alias /review), not a command of the user's with that name.
func (m *Model) isCodeReview(typed string) bool {
	for _, it := range feature[customCmds](m, "custom").items {
		if it.Scope != "bundled" || it.Name != "code-review" {
			continue
		}
		return strings.EqualFold(typed, it.Name) || slices.ContainsFunc(it.Aliases, func(a string) bool { return strings.EqualFold(a, typed) })
	}
	return false
}

// reviewFlagArgs are the flags the composer suggests in /code-review's
// arguments (Claude Code 2.1.352; live 2.1.353, docs/cc-parity/captures/
// cc-2.1.353/code-review/composer-flags-*.txt and NOTES.md):
//
//	    --include-nits           Also show nits
//	    --include-pre-existing   Also show bugs already there
//	    --stack                  Review each branch of the stack
//	    --max-findings           Set a limit: a number or all
//	    --fix                    Apply the fixes
//	    --comment                Post findings on the PR
//	❯ /code-review  [low|medium|high|xhigh|max] [<pr#>|<branch>|<path>]
//
// After a space the list opens with no row marked, and Enter runs the
// command as typed. A word that starts with "-" keeps the flags it
// starts (case matters), marks the first and Enter takes it, with a
// space after it; a flag typed in full runs the command. A flag among
// the finished words is left out, a word that is no flag ("hi", "--x")
// lists nothing, and neither does the place of --max-findings' value.
// The hint names the level and the target only.
func reviewFlagArgs(head, rest string) composer.ArgList {
	list := composer.ArgList{Hint: codereview.ComposerHint, AllRows: true}
	words := strings.Fields(rest)
	trailing := rest == "" || strings.TrimRight(rest, " \t") != rest
	partial, done := "", words
	if !trailing && len(words) > 0 {
		partial, done = words[len(words)-1], words[:len(words)-1]
	}
	if partial != "" && !strings.HasPrefix(partial, "-") {
		return list
	}
	if len(done) > 0 && done[len(done)-1] == "--max-findings" {
		return list
	}
	base := strings.Join(append([]string{head}, done...), " ")
	list.Query = partial
	for _, h := range codereview.FlagHints(strings.Join(done, " ")) {
		if !strings.HasPrefix(h.Flag, partial) {
			continue
		}
		final := h.Flag == partial
		repl := base + " " + h.Flag
		if !final {
			repl += " "
		}
		list.Rows = append(list.Rows, composer.ArgRow{Label: h.Flag, Desc: h.Description, Replacement: repl, Partial: !final})
	}
	list.SelectFirst = partial != ""
	list.EnterTakes = list.SelectFirst
	return list
}
