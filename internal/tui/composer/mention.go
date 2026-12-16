package composer

import (
	"fmt"
	"strings"
	"unicode"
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
	// MentionPath and MentionPathDir are Claude Code's path completion
	// rows (a query that starts with "./", "../", "/" or "~/"): shown
	// without an icon; a directory inserts "@dir/" and completes on.
	MentionPath    = "path"
	MentionPathDir = "pathdir"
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
	// SelectFirst selects the first row (Claude Code's path completion);
	// otherwise the list opens with no row selected.
	SelectFirst bool
}

type mentionState struct {
	query       string
	items       []Mention
	more        bool
	total       int
	loading     bool
	selectFirst bool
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
	m.mentions = mentionState{query: r.Query, items: r.Items, more: r.More, total: r.Total, loading: r.Loading, selectFirst: r.SelectFirst}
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
	if m.ccMentions() {
		return m.ccMentionRows()
	}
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

// ccMentions reports Claude Code's "@" typeahead (the session's prompt);
// the hub's box (MentionSelectFirst) keeps its own list below the input.
func (m *Model) ccMentions() bool { return !m.opts.MentionSelectFirst }

// quoteMention is Claude Code's insertion of a mention (VRe): `@text`, or
// `@"text"` when the token was quoted or the plain form would not name
// the same file. A plain mention ends at whitespace and is cut back to
// its last ASCII word character, so Claude Code 2.1.346 (D346-13,
// capture cc-2.1.346/mentions) quotes a name that holds whitespace or
// does not end with an ASCII letter, digit or "_": `@"café"`,
// `@"日本語"`, `@"plain.go."`, and `@notes(1).md` unquoted.
func quoteMention(text string, quoted bool) string {
	if quoted || mentionNeedsQuotes(text) {
		return `@"` + text + `"`
	}
	return "@" + text
}

func mentionNeedsQuotes(text string) bool {
	if strings.ContainsFunc(text, unicode.IsSpace) {
		return true
	}
	text = strings.TrimSuffix(text, "/") // a directory: `@dir/` names dir
	if text == "" {
		return false
	}
	c := text[len(text)-1]
	return !(c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}

// ccMentionRows are Claude Code 2.1.339's rows: the shown text is the
// row's displayText (a directory with its slash, an agent as
// "name (agent)", an MCP resource as "server:uri"); accepting inserts it
// after "@", quoted when it holds a space, then a space. A path
// completion row (MentionPath, MentionPathDir) inserts "@" and its path,
// a directory with a slash and no space so the completion goes on.
func (m *Model) ccMentionRows() []menuRow {
	quoted := m.activeToken().quoted
	var out []menuRow
	for _, it := range m.mentions.items {
		text := it.Label
		if text == "" {
			text = it.Value
		}
		r := menuRow{desc: it.Description, mkind: it.Kind}
		switch it.Kind {
		case MentionNote:
			r.label, r.mtext, r.unavailable = text, text, text
			out = append(out, r)
			continue
		case MentionPath:
			r.insert = "@" + it.Value + " "
		case MentionPathDir:
			text = strings.TrimSuffix(it.Value, "/") + "/"
			r.insert = "@" + text
		case MentionDir:
			if it.Label == "" {
				text = strings.TrimSuffix(it.Value, "/") + "/"
			}
			r.insert = quoteMention(text, quoted) + " "
		default:
			r.insert = quoteMention(text, quoted) + " "
		}
		r.label, r.mtext = text, text
		out = append(out, r)
	}
	return out
}

// ccTabPrefix is Claude Code's Tab on the "@" list: the rows' longest
// common displayText prefix when it is longer than the query (and, as in
// 2.1.339, holds no space), inserted after "@" (quoted when the token
// is) with no space, the list staying open. "" when Tab accepts a row.
func (m *Model) ccTabPrefix(t token, rows []menuRow) string {
	if len(rows) == 0 {
		return ""
	}
	var prefix []rune
	for i, r := range rows {
		switch r.mkind {
		case MentionPath, MentionPathDir, MentionNote:
			return ""
		}
		rr := []rune(r.mtext)
		if i == 0 {
			prefix = rr
			continue
		}
		n := 0
		for n < len(prefix) && n < len(rr) && prefix[n] == rr[n] {
			n++
		}
		prefix = prefix[:n]
		if n == 0 {
			return ""
		}
	}
	p := string(prefix)
	if len(prefix) <= len([]rune(t.query)) || strings.Contains(p, " ") {
		return ""
	}
	if t.quoted {
		return `@"` + p + `"`
	}
	return "@" + p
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

// Claude Code's "@" token (its STo and SM): an "@" at the start or after
// whitespace, then path characters or a quoted text, up to the caret; the
// token goes on after the caret over the same characters (up to the
// closing quote for a quoted one). In Claude Code's terms the token
// before the caret is the leftmost match of
//
//	(?:^|\s)@("[^"]*"?|[\p{L}\p{N}\p{M}_\-./\\()\[\]~:]*)$
//
// mentionToken finds it by scanning back from the caret instead of
// running that pattern over the whole draft on every call (PERF-TUI-04;
// TestMentionTokenMatchesPattern checks the two agree).

// mentionClass is the pattern's path character class.
func mentionClass(r rune) bool {
	switch r {
	case '_', '-', '.', '/', '\\', '(', ')', '[', ']', '~', ':':
		return true
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// patternSpace is the pattern's \s (RE2: ASCII white space only).
func patternSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r'
}

// mentionToken finds the "@" token at the caret.
func (m *Model) mentionToken() (token, bool) {
	p := m.buf[:m.cur]
	at := func(a int) bool { return a >= 0 && p[a] == '@' && (a == 0 || patternSpace(p[a-1])) }
	// The token's "@" is at a; the body is p[a+1:]. Three shapes can end
	// at the caret; the pattern takes the leftmost.
	a := -1
	pick := func(c int) {
		if at(c) && (a < 0 || c < a) {
			a = c
		}
	}
	// Path characters: the whole run of them before the caret.
	j := len(p)
	for j > 0 && mentionClass(p[j-1]) {
		j--
	}
	pick(j - 1)
	// A quoted text: from the last quote (not closed yet), or from the
	// quote before a closing one at the caret.
	q1 := len(p) - 1
	for q1 >= 0 && p[q1] != '"' {
		q1--
	}
	if q1 >= 0 {
		pick(q1 - 1)
		if q1 == len(p)-1 {
			q0 := q1 - 1
			for q0 >= 0 && p[q0] != '"' {
				q0--
			}
			if q0 >= 0 {
				pick(q0 - 1)
			}
		}
	}
	if a < 0 {
		return token{}, false
	}
	t := token{kind: menuMention, start: a}
	end := m.cur
	if body := p[a+1:]; len(body) > 0 && body[0] == '"' {
		t.quoted = true
		if len(body) == 1 || body[len(body)-1] != '"' {
			for end < len(m.buf) && m.buf[end] != '"' {
				end++
			}
			if end < len(m.buf) {
				end++ // the closing quote
			}
		}
		q := strings.TrimPrefix(string(m.buf[a+1:end]), `"`)
		t.query = strings.TrimSuffix(q, `"`)
	} else {
		for end < len(m.buf) && mentionClass(m.buf[end]) {
			end++
		}
		t.query = string(m.buf[a+1 : end])
	}
	t.end = end
	return t, true
}
