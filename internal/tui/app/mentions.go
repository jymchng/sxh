package app

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// "@" mentions (COMP-17/18). The composer finds the "@query" token; this
// file fetches its completions: files and directories from
// workspace.files (BE-D1, gated on workspace_files), fuzzy, debounced and
// paged with next_cursor; agent definitions from agent.definitions.list
// (gated on agent_definitions) and MCP resources from mcp.resources
// (gated on mcp_resources), both fetched once per session, again after
// extensions.reloaded, and filtered locally. A closed gate shows a note row naming the capability. The
// pick is inserted as text ("@path"): turn.submit has no structured
// reference input.

// mentionDebounce delays the workspace.files call while typing (tests
// set 0).
var mentionDebounce = 120 * time.Millisecond

// mentionPage is the workspace.files page size.
const mentionPage = 50

type mentionsState struct {
	query   string // query of the scheduled or loaded listing
	open    bool
	seq     int
	files   []composer.Mention
	cursor  string
	total   int
	loading bool
	err     string

	staticLoaded bool
	agents       []mentionSource
	resources    []mentionSource
	pathMode     bool // files holds Claude Code's path completion rows
}

type mentionTickMsg struct{ seq int }

type mentionFilesMsg struct {
	seq    int
	page   bool // a next page (append)
	path   bool // a path completion listing (mode "path")
	files  []composer.Mention
	cursor string
	total  int
	err    error
}

type mentionStaticMsg struct {
	agents, resources []mentionSource
}

func init() {
	// extensions.reloaded: the agent files may have changed (the daemon's
	// skill watcher also watches the agents folders, OWN-064): the "@"
	// list reads the agents again, at once when it is open, else at the
	// next "@", as Claude Code's watcher reloads its agents
	// (reloadCommandsAndAgents) and its "@" list follows.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "extensions.reloaded" || ev.SessionID != m.s.ID() {
			return nil
		}
		st := feature[mentionsState](m, "mentions")
		if !st.staticLoaded {
			return nil
		}
		if st.open {
			return m.fetchMentionStatic()
		}
		st.staticLoaded = false
		return nil
	})
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		switch msg.(type) {
		case tea.KeyPressMsg, tea.PasteMsg, mentionFilesMsg, mentionStaticMsg, mentionTickMsg:
			return m.syncMentions()
		}
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case mentionTickMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.mentionTick(msg.(mentionTickMsg)) }
		case mentionFilesMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.mentionFiles(msg.(mentionFilesMsg)) }
		case mentionStaticMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				st := feature[mentionsState](m, "mentions")
				r := msg.(mentionStaticMsg)
				st.agents, st.resources = r.agents, r.resources
				m.pushMentions()
				return nil
			}
		}
		return nil
	})
}

// syncMentions starts a (debounced) listing when the "@" query changed,
// and the next page when the selection reached the end.
func (m *Model) syncMentions() tea.Cmd {
	st := feature[mentionsState](m, "mentions")
	q, ok := m.comp.MentionQuery()
	if !ok {
		st.open = false
		return nil
	}
	var cmds []tea.Cmd
	if !st.staticLoaded {
		st.staticLoaded = true
		cmds = append(cmds, m.fetchMentionStatic())
	}
	if !st.open || q != st.query {
		st.open, st.query = true, q
		st.seq++
		st.cursor, st.err = "", ""
		if !m.gate(string(daemonlink.GateFileList)) {
			st.files, st.loading = nil, false
			m.pushMentions()
			return tea.Batch(cmds...)
		}
		st.loading = true
		m.pushMentions()
		seq := st.seq
		if mentionDebounce <= 0 {
			cmds = append(cmds, func() tea.Msg { return mentionTickMsg{seq} })
		} else {
			cmds = append(cmds, tea.Tick(mentionDebounce, func(time.Time) tea.Msg { return mentionTickMsg{seq} }))
		}
		return tea.Batch(cmds...)
	}
	if st.cursor != "" && !st.loading && m.comp.MentionWantsMore() {
		st.loading = true
		m.pushMentions()
		cmds = append(cmds, m.fetchFiles(st.seq, q, st.cursor))
	}
	return tea.Batch(cmds...)
}

func (m *Model) mentionTick(t mentionTickMsg) tea.Cmd {
	st := feature[mentionsState](m, "mentions")
	if t.seq != st.seq || !st.open {
		return nil // superseded by later typing
	}
	return m.fetchFiles(st.seq, st.query, "")
}

// fetchFiles calls workspace.files for one page.
func (m *Model) fetchFiles(seq int, q, cursor string) tea.Cmd {
	if cmd := m.fileSuggestionCommand(); cmd != "" {
		if cursor != "" {
			return nil // the command answers in one page
		}
		return m.runFileSuggestion(seq, cmd, q)
	}
	return m.listFiles(seq, q, cursor, m.mentionMode(q))
}

// mentionMode is the workspace.files mode of a query: Claude Code's
// path completion for "./", "../", "/" and "~/" queries, else its "@"
// listing; "" on a daemon without them (feature workspace_files_mention).
func (m *Model) mentionMode(q string) string {
	if !m.gate("workspace_files_mention") {
		return ""
	}
	if isPathQuery(q) {
		return "path"
	}
	return "mention"
}

// isPathQuery is Claude Code's test for a path completion query.
func isPathQuery(q string) bool {
	return strings.HasPrefix(q, "~/") || strings.HasPrefix(q, "/") || strings.HasPrefix(q, "./") ||
		strings.HasPrefix(q, "../") || q == "~" || q == "." || q == ".."
}

// listFiles calls workspace.files for one page in a mode.
func (m *Model) listFiles(seq int, q, cursor, mode string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	// respectGitignore (default true) reaches a daemon that takes it.
	respectGitignore := !m.gate("workspace_files_ignored") || m.prefs.Bool(prefs.RespectGitignore, true)
	return func() tea.Msg {
		params := map[string]any{"session_id": sid, "query": q, "limit": mentionPage, "include_dirs": true}
		if mode != "" {
			params["mode"] = mode
			params["limit"] = mentionLimit
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if !respectGitignore {
			params["respect_gitignore"] = false
		}
		var res struct {
			Files []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			} `json:"files"`
			NextCursor string `json:"next_cursor"`
			Total      int    `json:"total"`
		}
		err := link.Call(ctx, "workspace.files", params, &res)
		out := mentionFilesMsg{seq: seq, page: cursor != "", path: mode == "path", cursor: res.NextCursor, total: res.Total, err: err}
		for _, f := range res.Files {
			kind := composer.MentionFile
			switch {
			case mode == "path" && f.Kind == "dir":
				kind = composer.MentionPathDir
			case mode == "path":
				kind = composer.MentionPath
			case f.Kind == "dir":
				kind = composer.MentionDir
			}
			out.files = append(out.files, composer.Mention{Kind: kind, Value: f.Path})
		}
		return out
	}
}

func (m *Model) mentionFiles(r mentionFilesMsg) tea.Cmd {
	st := feature[mentionsState](m, "mentions")
	if r.seq != st.seq {
		return nil
	}
	st.loading = false
	if r.path && r.err == nil && len(r.files) == 0 {
		// Claude Code searches the file index when a path lists nothing.
		st.loading = true
		return m.listFiles(st.seq, st.query, "", "mention")
	}
	st.pathMode = r.path
	if r.err != nil {
		st.err = "@ file search failed: " + r.err.Error()
		st.cursor = ""
		m.pushMentions()
		return nil
	}
	if r.page {
		st.files = append(st.files, r.files...)
	} else if r.path || m.mentionMode(st.query) != "" {
		st.files = r.files
	} else {
		st.files = withQueriedDir(st.query, r.files)
	}
	st.cursor, st.total = r.cursor, r.total
	m.pushMentions()
	return nil
}

// withQueriedDir lists the directory a query ending in "/" names first,
// as Claude Code does (`@docs/cc-parity/` lists `+ docs/cc-parity/`, then
// its files), so Tab on it accepts `@docs/cc-parity/ `. workspace.files
// does not return it: its fuzzy match needs the trailing slash in the
// path. The row is added only when a listed path lies under it.
func withQueriedDir(q string, files []composer.Mention) []composer.Mention {
	dir := strings.TrimSuffix(q, "/")
	if dir == q || dir == "" {
		return files
	}
	under := false
	for _, f := range files {
		if f.Kind == composer.MentionDir && strings.TrimSuffix(f.Value, "/") == dir {
			return files
		}
		under = under || strings.HasPrefix(f.Value, q)
	}
	if !under {
		return files
	}
	return append([]composer.Mention{{Kind: composer.MentionDir, Value: dir}}, files...)
}

// fetchMentionStatic loads agent definitions and MCP resources once.
func (m *Model) fetchMentionStatic() tea.Cmd {
	agents := m.gate(string(daemonlink.GateAgentDefinitions))
	mcp := m.gate(string(daemonlink.GateMCPResources))
	if !agents && !mcp {
		return nil
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var out mentionStaticMsg
		if agents {
			var res struct {
				Definitions []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				} `json:"definitions"`
			}
			if link.Call(ctx, "agent.definitions.list", map[string]any{"session_id": sid}, &res) == nil {
				for _, d := range res.Definitions {
					// Claude Code: "type (agent)", its whenToUse cut to 60.
					out.agents = append(out.agents, mentionSource{kind: composer.MentionAgent, displayText: d.Name + " (agent)",
						description: ccTruncate(strings.TrimSpace(d.Description), 60), agentType: d.Name})
				}
			}
		}
		if mcp {
			var res struct {
				Resources []struct {
					Server      string `json:"server"`
					URI         string `json:"uri"`
					Name        string `json:"name"`
					Description string `json:"description"`
					Mention     string `json:"mention"` // the text to insert (BE-D2), "@server:uri"
				} `json:"resources"`
			}
			if link.Call(ctx, "mcp.resources", map[string]any{"session_id": sid}, &res) == nil {
				for _, r := range res.Resources {
					// Claude Code: "server:uri", described by its
					// description, name or uri cut to 60.
					name := r.Name
					if name == "" {
						name = r.URI
					}
					desc := r.Description
					if desc == "" {
						desc = name
					}
					out.resources = append(out.resources, mentionSource{kind: composer.MentionMCP, displayText: r.Server + ":" + r.URI,
						description: ccTruncate(desc, 60), name: name, server: r.Server})
				}
			}
		}
		return out
	}
}

// pushMentions hands the current rows to the composer: Claude Code's
// list (ccMentionItems), its path completion, or notes for closed gates.
func (m *Model) pushMentions() {
	st := feature[mentionsState](m, "mentions")
	q := st.query
	res := composer.MentionResults{Query: q, More: st.cursor != "", Total: st.total, Loading: st.loading}
	switch {
	case !m.gate(string(daemonlink.GateFileList)):
		res.Items = append(ccMentionItems(nil, st.agents, st.resources, q), composer.Mention{Kind: composer.MentionNote,
			Label: "@ file search needs daemon support (" + string(daemonlink.GateFileList) + ")"})
	case st.pathMode:
		res.Items, res.SelectFirst = st.files, true
	default:
		res.Items = ccMentionItems(st.files, st.agents, st.resources, q)
	}
	m.comp.SetMentions(res)
}

// ccMentionItems merges files, MCP resources and agents as Claude Code
// 2.1.339 does (mentionrank.go): an empty query lists the files, then
// the resources, then the agents; a query ranks them all by score.
func ccMentionItems(files []composer.Mention, agents, resources []mentionSource, q string) []composer.Mention {
	row := func(s mentionSource) composer.Mention {
		return composer.Mention{Kind: s.kind, Value: s.displayText, Description: s.description}
	}
	if len(files) > mentionLimit {
		files = files[:mentionLimit]
	}
	if q == "" {
		out := append([]composer.Mention(nil), files...)
		for _, s := range resources {
			out = append(out, row(s))
		}
		for _, s := range agents {
			out = append(out, row(s))
		}
		if len(out) > mentionLimit {
			out = out[:mentionLimit]
		}
		return out
	}
	type scored struct {
		m     composer.Mention
		score float64
	}
	var all []scored
	for i, f := range files {
		sc := float64(i) / float64(max(len(files), 1))
		if strings.Contains(f.Value, "test") {
			sc = min(sc*1.05, 1)
		}
		all = append(all, scored{f, sc})
	}
	// Agents are kept when the query is in their type or "type (agent)".
	lq := strings.ToLower(q)
	pool := append([]mentionSource(nil), resources...)
	for _, a := range agents {
		if strings.Contains(strings.ToLower(a.agentType), lq) || strings.Contains(strings.ToLower(a.displayText), lq) {
			pool = append(pool, a)
		}
	}
	for _, r := range fuseSearch(pool, q, mentionLimit) {
		sc := r.score
		if pool[r.idx].kind == composer.MentionMCP {
			sc += 0.15
		}
		all = append(all, scored{row(pool[r.idx]), sc})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score < all[j].score })
	var out []composer.Mention
	for _, s := range all {
		if len(out) == mentionLimit {
			break
		}
		out = append(out, s.m)
	}
	return out
}

// filterMentions keeps the mentions whose label or value matches q (prefix
// first, then substring), at most limit.
func filterMentions(ms []composer.Mention, q string, limit int) []composer.Mention {
	q = strings.ToLower(q)
	type ranked struct {
		m    composer.Mention
		rank int
	}
	var rs []ranked
	for _, mm := range ms {
		label := strings.ToLower(mm.Label + " " + mm.Value)
		switch {
		case q == "":
			rs = append(rs, ranked{mm, 1})
		case strings.HasPrefix(strings.ToLower(mm.Label), q) || strings.HasPrefix(strings.ToLower(mm.Value), q):
			rs = append(rs, ranked{mm, 0})
		case strings.Contains(label, q):
			rs = append(rs, ranked{mm, 1})
		}
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].rank < rs[j].rank })
	var out []composer.Mention
	for _, r := range rs {
		if len(out) == limit {
			break
		}
		out = append(out, r.m)
	}
	return out
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
