package composer

import (
	"fmt"
	"strings"
)

// "@" mentions (COMP-17/18). The composer only finds the "@query" token at
// the caret and shows what the app found for it: the app fetches files
// (workspace.files), agent definitions and MCP resources from the daemon,
// debounced and paged, and hands them over with SetMentions. A mention is
// sent as plain text ("@path"); the daemon reads what it names into the
// turn (feature mention_attachments).

// Mention kinds.
const (
	MentionFile  = "file"
	MentionDir   = "dir"
	MentionAgent = "agent"
	MentionMCP   = "mcp"
	// MentionNote is an explanatory row (an unavailable source); it
	// inserts nothing.
	MentionNote = "note"
)

// Mention is one "@" completion.
type Mention struct {
	Kind        string // MentionFile, MentionDir, MentionAgent, MentionMCP, MentionNote
	Value       string // inserted after "@": "src/a.go", "src/", "agent-reviewer", "docs:file:///x"
	Label       string // shown instead of Value ("" = Value)
	Description string
}

// MentionResults are the rows for one query.
type MentionResults struct {
	Query   string
	Items   []Mention
	More    bool // another page can be fetched (MentionWantsMore)
	Total   int  // matches over all pages (0 = unknown)
	Loading bool // a fetch for Query is in flight
}

type mentionState struct {
	query   string
	items   []Mention
	more    bool
	total   int
	loading bool
}

// MentionQuery returns the query of the "@" token at the caret, and false
// when no mention menu is open.
func (m *Model) MentionQuery() (string, bool) {
	if m.menuDismissed {
		return "", false
	}
	t := m.activeToken()
	if t.kind != menuMention {
		return "", false
	}
	return t.query, true
}

// SetMentions replaces the mention rows. Rows for another query than the
// one being typed stay visible (dimmed by nothing: they are refreshed as
// soon as the new results arrive) so the menu does not flicker.
func (m *Model) SetMentions(r MentionResults) {
	keepSel := r.Query == m.mentions.query && len(r.Items) >= len(m.mentions.items)
	// Claude Code keeps the arrowed row when it is still listed for the
	// new query; otherwise no row is selected again.
	selected := ""
	if m.menuMoved && m.menuSel >= 0 && m.menuSel < len(m.mentions.items) {
		selected = m.mentions.items[m.menuSel].Kind + "\x00" + m.mentions.items[m.menuSel].Value
	}
	m.mentions = mentionState{query: r.Query, items: r.Items, more: r.More, total: r.Total, loading: r.Loading}
	if keepSel {
		return
	}
	m.menuSel, m.menuMoved = 0, false
	for i, it := range r.Items {
		if selected != "" && it.Kind+"\x00"+it.Value == selected {
			m.menuSel, m.menuMoved = i, true
			break
		}
	}
}

// MentionWantsMore reports that the selection reached the last loaded row
// of a paged listing, so the app should fetch the next page.
func (m *Model) MentionWantsMore() bool {
	q, ok := m.MentionQuery()
	if !ok || q != m.mentions.query || !m.mentions.more || m.mentions.loading {
		return false
	}
	return (m.menuMoved || m.opts.MentionSelectFirst) && m.menuSel >= len(m.mentions.items)-1
}

func (m *Model) mentionRows(q string) []menuRow {
	var out []menuRow
	for _, it := range m.mentions.items {
		label := it.Label
		if label == "" {
			label = it.Value
		}
		r := menuRow{desc: it.Description, insert: "@" + it.Value + " "}
		switch it.Kind {
		case MentionDir:
			// Claude Code 2.1.336 lists a directory with its slash and
			// accepts it like a file: "@dir/ " and the menu closes
			// (Enter or Tab on the row; Tab first extends to the rows'
			// common prefix, mentionPrefix).
			dir := strings.TrimSuffix(it.Value, "/") + "/"
			if it.Label == "" {
				label = dir
			}
			r.label = "+ " + label
			r.insert = "@" + dir + " "
		case MentionAgent:
			r.label = "* " + label
		case MentionMCP:
			r.label = "◇ " + label
		case MentionNote:
			r.label = label
			r.unavailable = label
			r.insert = ""
		default:
			r.label = "+ " + label
		}
		out = append(out, r)
	}
	return out
}

// mentionPrefix is what Tab completes a mention token to before it
// accepts a row (Claude Code's typeahead): the longest common prefix of
// the listed files and directories, when it is longer than the query.
// It is "" (accept the row) when the list holds other kinds (agents, MCP
// resources, notes), is not complete (more pages), or belongs to another
// query.
func (m *Model) mentionPrefix(q string) string {
	st := m.mentions
	if st.query != q || st.more || st.loading || len(st.items) == 0 {
		return ""
	}
	var prefix []rune
	for i, it := range st.items {
		v := it.Value
		switch it.Kind {
		case MentionDir:
			v = strings.TrimSuffix(v, "/") + "/"
		case MentionFile, "":
		default:
			return ""
		}
		r := []rune(v)
		if i == 0 {
			prefix = r
			continue
		}
		n := 0
		for n < len(prefix) && n < len(r) && prefix[n] == r[n] {
			n++
		}
		prefix = prefix[:n]
		if n == 0 {
			return ""
		}
	}
	if len(prefix) <= len([]rune(q)) {
		return ""
	}
	return string(prefix)
}

func (m *Model) mentionEmptyText(q string) string {
	if m.mentions.loading || q != m.mentions.query {
		return "searching" + m.glyphs().Ellipsis
	}
	if q == "" {
		return "No files in this workspace"
	}
	return fmt.Sprintf("No files match %q", "@"+q)
}
