package app

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// "@" mentions (COMP-17/18). The composer finds the "@query" token; this
// file fetches its completions: files and directories from
// workspace.files (BE-D1, gated on workspace_files), fuzzy, debounced and
// paged with next_cursor; agent definitions from agent.definitions.list
// (gated on agent_definitions) and MCP resources from mcp.resources
// (gated on mcp_resources), both fetched once per session and filtered
// locally. A closed gate shows a note row naming the capability. The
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
	agents       []composer.Mention
	resources    []composer.Mention
}

type mentionTickMsg struct{ seq int }

type mentionFilesMsg struct {
	seq    int
	page   bool // a next page (append)
	files  []composer.Mention
	cursor string
	total  int
	err    error
}

type mentionStaticMsg struct {
	agents, resources []composer.Mention
}

func init() {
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
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	// respectGitignore (default true) reaches a daemon that takes it.
	respectGitignore := !m.gate("workspace_files_ignored") || m.prefs.Bool(prefs.RespectGitignore, true)
	if cmd := m.fileSuggestionCommand(); cmd != "" {
		if cursor != "" {
			return nil // the command answers in one page
		}
		return m.runFileSuggestion(seq, cmd, q)
	}
	return func() tea.Msg {
		params := map[string]any{"session_id": sid, "query": q, "limit": mentionPage, "include_dirs": true}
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
		out := mentionFilesMsg{seq: seq, page: cursor != "", cursor: res.NextCursor, total: res.Total, err: err}
		for _, f := range res.Files {
			kind := composer.MentionFile
			if f.Kind == "dir" {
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
	if r.err != nil {
		st.err = "@ file search failed: " + r.err.Error()
		st.cursor = ""
		m.pushMentions()
		return nil
	}
	if r.page {
		st.files = append(st.files, r.files...)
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
					out.agents = append(out.agents, composer.Mention{Kind: composer.MentionAgent, Value: "agent-" + d.Name, Label: d.Name, Description: firstLine(d.Description)})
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
					v := strings.TrimPrefix(r.Mention, "@")
					if v == "" {
						v = r.Server + ":" + r.URI
					}
					desc := r.Description
					if desc == "" {
						desc = r.Name
					}
					out.resources = append(out.resources, composer.Mention{Kind: composer.MentionMCP, Value: v, Description: firstLine(desc)})
				}
			}
		}
		return out
	}
}

// pushMentions hands the current rows to the composer: matching agents
// and MCP resources first (at most 5 each), then files, then notes for
// closed gates.
func (m *Model) pushMentions() {
	st := feature[mentionsState](m, "mentions")
	q := st.query
	var items []composer.Mention
	items = append(items, filterMentions(st.agents, q, 5)...)
	items = append(items, filterMentions(st.resources, q, 5)...)
	switch {
	case st.err != "":
		items = append(items, composer.Mention{Kind: composer.MentionNote, Label: st.err})
	case !m.gate(string(daemonlink.GateFileList)):
		items = append(items, composer.Mention{Kind: composer.MentionNote,
			Label: "@ file search needs daemon support (" + string(daemonlink.GateFileList) + ")"})
	default:
		items = append(items, st.files...)
	}
	m.comp.SetMentions(composer.MentionResults{Query: q, Items: items, More: st.cursor != "", Total: st.total, Loading: st.loading})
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
