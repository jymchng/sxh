package hub

// Team mail in a transcript: the <teammate-message> blocks a member of
// an agent team is delivered, drawn as Claude Code draws them (the
// 2.1.337 bundle's `uu` → `LT` → `NT`, and 2.1.341 live:
// docs/cc-parity/captures/cc-2.1.341/team-mail).
//
// Each block is one of:
//
//   - a protocol panel (`li`): plan approval request and answer
//     (teamplan.go), shutdown request, shutdown rejection, task
//     assignment, teammate stopped. An approved shutdown is not drawn.
//   - the idle notice `● Teammate @<name> finished` (`bi`);
//   - a completed task, `✔ Completed task #<id>` under the sender (`dn`);
//   - a message: one dim row `› Message from @<name> (ctrl+o to expand)`
//     (rows that follow each other from one sender are counted: `2
//     messages from @<name>`), and with ctrl+o `@ <name>❯ <summary>`
//     over the text as Markdown, two columns in (`ki`).
//
// Every block has a blank row above it, the first one included (so two
// rows separate the mail from what is above); a panel has one under it
// too.

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Bounds of what a panel shows (Claude Code's $te, _be, dL and the
// request id's Xe).
const (
	mailLineMax      = 416
	mailBodyMax      = 4000
	mailIDMax        = 256
	mailRequestIDMax = 320
	mailSummaryMax   = 200

	mailUnknownSender = "[unknown sender]"
	mailCutNote       = "\n[truncated for display]"
	// shutdownInstructionHead starts what the daemon adds to a shutdown
	// request for the teammate's model (teams.ShutdownInstruction).
	shutdownInstructionHead = "This is a shutdown request. "
	teamLeadName            = "team-lead"
)

// teamMsg is one <teammate-message> block.
type teamMsg struct {
	from, color, summary, content string
	unverified                    bool
}

var teamMsgOpen = regexp.MustCompile(`^<teammate-message\s+teammate_id="([^"]+)"(?:\s+color="([^"]+)")?(?:\s+summary="([^"]+)")?(?:\s+verified="(false)")?>\n?`)

const teamMsgClose = "</teammate-message>"

// isTeamMail reports whether a delivered text is team mail.
func isTeamMail(text string) bool {
	return strings.Contains(text, "<teammate-message") && teamMsgOpen.MatchString(messaging.UnframePeer(text))
}

// parseTeamMail reads the blocks of a delivered text as Claude Code's
// `au` does: the peer frame is taken off, a block ends at a closing tag
// that the end of the text or another block follows (so a closing tag
// inside a body does not end it), and what does not start with a block
// is returned unparsed.
func parseTeamMail(text string) (msgs []teamMsg, unparsed string) {
	d := messaging.UnframePeer(text)
	for pos := 0; pos < len(d); {
		m := teamMsgOpen.FindStringSubmatch(d[pos:])
		if m == nil {
			return msgs, d[pos:]
		}
		start := pos + len(m[0])
		end, next := len(d), len(d)
		for at := start; ; {
			i := strings.Index(d[at:], teamMsgClose)
			if i < 0 {
				break
			}
			at += i
			u := at + len(teamMsgClose)
			for u < len(d) && strings.ContainsRune(" \t\r\n", rune(d[u])) {
				u++
			}
			if u == len(d) || teamMsgOpen.MatchString(d[u:]) {
				end, next = at, u
				break
			}
			at++
		}
		msgs = append(msgs, teamMsg{from: m[1], color: m[2], summary: m[3], content: strings.Trim(d[start:end], " \t\r\n"), unverified: m[4] == "false"})
		pos = next
	}
	return msgs, ""
}

// mailBlock is one drawn block: its rows, the blank rows above and
// under it, and for a message of the collapsed view its sender.
type mailBlock struct {
	rows        []string
	top, bottom int
	msgFrom     string // a collapsed message's sender
	count       int
}

// teammateMailRows renders a member's delivered team mail; ok is false
// when the text holds none. Mail with nothing to show (an approved
// shutdown) has no rows.
func teammateMailRows(text string, c transcript.RenderCtx) (rows []string, ok bool) {
	all, unparsed := parseTeamMail(text)
	unparsed = strings.Trim(unparsed, " \t\r\n")
	if len(all) == 0 {
		return nil, false
	}
	th, g := c.O.Theme, c.O.Glyphs
	var blocks []mailBlock
	for _, m := range all {
		if strings.TrimSpace(m.summary) == "" && !m.unverified && !c.O.Detailed && isFrame(m.content, "shutdown_approved") {
			continue // the teammate left: its panel row says so
		}
		// The detailed view spells invisible characters (invisible.go);
		// a body that holds any is a message, whatever its frame.
		from, summary, content, hidden := m.from, m.summary, m.content, 0
		if c.O.Detailed {
			from, _ = spellInvisible(from)
			summary, _ = spellInvisible(summary)
			content, hidden = spellInvisible(content)
		}
		summary = strings.TrimSpace(term.Sanitize(summary, term.Inline))
		name := mailName(from)
		if m.unverified {
			name += " (unverified)"
		}
		if !c.O.Detailed {
			summary = cutWith(summary, mailSummaryMax, g.Ellipsis)
		}
		if !m.unverified && hidden == 0 {
			if b, ok := mailPanel(m, name, summary, c); ok {
				blocks = append(blocks, b)
				continue
			}
		}
		// A message.
		if !c.O.Detailed {
			if n := len(blocks); n > 0 && blocks[n-1].count > 0 && blocks[n-1].msgFrom == name {
				blocks[n-1].count++
				continue
			}
			blocks = append(blocks, mailBlock{top: 1, msgFrom: name, count: 1})
			continue
		}
		b := mailBlock{top: 1, rows: mailHeader(name, m.color, summary, c)}
		if content != "" {
			for _, l := range transcript.MarkdownLines(content, max(c.W-2, 1), c.W, c.O) {
				b.rows = append(b.rows, "  "+l)
			}
		}
		if hidden > 0 {
			for _, l := range mailWrap(invisibleNote(hidden), max(c.W-2, 1)) {
				b.rows = append(b.rows, "  "+th.Render(theme.Subtle, l))
			}
		}
		blocks = append(blocks, b)
	}
	for _, b := range blocks {
		if b.count > 0 {
			what := "Message"
			if b.count > 1 {
				what = itoa(b.count) + " messages"
			}
			line := what + " from @" + b.msgFrom + " (ctrl+o to expand)"
			b.rows = []string{th.Render(theme.Subtle, g.Message) + " " + th.Render(theme.Subtle, term.TruncateWith(line, max(c.W-2, 1), g.Ellipsis))}
		}
		for i := 0; i < b.top; i++ {
			rows = append(rows, " ")
		}
		rows = append(rows, b.rows...)
		for i := 0; i < b.bottom; i++ {
			rows = append(rows, " ")
		}
	}
	if unparsed != "" {
		if c.O.Detailed {
			unparsed, _ = spellInvisible(unparsed)
		}
		for _, para := range strings.Split(term.Sanitize(unparsed, term.Prose), "\n") {
			rows = append(rows, mailWrap(para, max(c.W, 1))...)
		}
	}
	return rows, true
}

// mailName is a sender's name as shown.
func mailName(from string) string {
	return nonEmpty(cutWith(strings.Join(strings.Fields(clean(from)), " "), mailIDMax, ""), mailUnknownSender)
}

// mailSpec is the colour of a sender (Claude Code's Gq): its agent
// colour; without a colour the default for agents (cyan); any other
// name is the terminal's colour of that name (`ansi:<name>`: black,
// red, …, brightWhite), and no colour when there is none.
func mailSpec(color string, c transcript.RenderCtx) theme.Spec {
	if color == "" {
		return c.O.Theme.Spec(theme.Agent8)
	}
	if tok, ok := theme.AgentColor(color); ok {
		return c.O.Theme.Spec(tok)
	}
	if col, err := theme.ParseColor("ansi:" + color); err == nil {
		return theme.Spec{FG: col}
	}
	return theme.Spec{}
}

// mailHeader is `@ <name>❯ <summary>`, the name part in the sender's
// colour.
func mailHeader(name, color, summary string, c transcript.RenderCtx) []string {
	head := "@ " + name + c.O.Glyphs.Prompt
	full := head
	if summary != "" {
		full += " " + summary
	}
	sp := mailSpec(color, c)
	rows := mailWrap(full, max(c.W, 1))
	for i, l := range rows {
		switch {
		case i == 0 && strings.HasPrefix(l, head):
			rows[i] = sp.Render(head) + l[len(head):]
		case i == 0:
			rows[i] = sp.Render(l)
		}
	}
	return rows
}

// mailFrame decodes a block's body as a protocol frame of a type; the
// named fields must be there.
func mailFrame(body, typ string, required ...string) (map[string]any, bool) {
	if !strings.HasPrefix(body, "{") {
		return nil, false
	}
	var f map[string]any
	if json.Unmarshal([]byte(body), &f) != nil || f["type"] != typ {
		return nil, false
	}
	for _, k := range required {
		if _, ok := f[k].(string); !ok {
			return nil, false
		}
	}
	return f, true
}

func isFrame(body, typ string) bool {
	_, ok := mailFrame(body, typ)
	return ok
}

func frameStr(f map[string]any, key string) string {
	s, _ := f[key].(string)
	return s
}

// mailLine is a one-line field of a frame, mailBody a text field cut
// for display.
func mailLine(s string, n int) string {
	return cutWith(strings.Join(strings.Fields(clean(s)), " "), n, "")
}

func mailBody(s string, n int) string {
	return cutWith(strings.TrimSpace(term.Sanitize(s, term.Prose)), n, mailCutNote)
}

// cutWith cuts s at n characters, adding tail when it was longer.
func cutWith(s string, n int, tail string) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimRight(string(r[:n]), " \t\n") + tail
}

// wrapText wraps a text's lines at w cells.
func wrapText(s string, w int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		out = append(out, mailWrap(para, max(w, 1))...)
	}
	return out
}

// mailWrap wraps one line as Claude Code's text rows do (wrap-ansi, hard,
// untrimmed, each row's leading space then dropped): at spaces, a word
// longer than the row cut to fill rows, and (2.1.341 captured) a row
// that follows an exactly full one is a cell shorter, its leading space
// taking the cell.
func mailWrap(text string, w int) []string {
	if w < 1 {
		return []string{text}
	}
	rows := []string{""}
	last := func() *string { return &rows[len(rows)-1] }
	for i, word := range strings.Split(text, " ") {
		if i > 0 {
			if term.Width(*last()) >= w {
				rows = append(rows, "")
			}
			*last() += " "
		}
		n, used := term.Width(word), term.Width(*last())
		switch {
		case n > w:
			if remaining := w - used; (n-1)/w < 1+(n-remaining-1)/w {
				rows = append(rows, "")
			}
			for _, r := range word {
				if term.Width(*last()+string(r)) > w {
					rows = append(rows, "")
				}
				*last() += string(r)
			}
		case used+n > w && used > 0 && n > 0:
			rows = append(rows, word)
		default:
			*last() += word
		}
	}
	for i, r := range rows {
		rows[i] = strings.TrimSpace(r)
	}
	return rows
}

// mailPanel draws a block that is not a plain message: a protocol
// panel, the idle notice or a completed task.
func mailPanel(m teamMsg, name, summary string, c transcript.RenderCtx) (mailBlock, bool) {
	th, g := c.O.Theme, c.O.Glyphs
	inner := max(c.W-4, 1)
	body := m.content
	var under []string
	box := planMailRows(body, name, c)
	switch {
	case box != nil:
	case strings.Contains(body, `"shutdown_request"`):
		// The teammate's copy carries the daemon's instruction after the
		// frame; it is dim under the box.
		frame, rest, _ := strings.Cut(body, "\n\n")
		f, ok := mailFrame(frame, "shutdown_request", "requestId", "from")
		if !ok || rest != "" && !(name == teamLeadName && strings.HasPrefix(rest, shutdownInstructionHead)) {
			break
		}
		var rows []string
		if reason := mailBody(frameStr(f, "reason"), mailLineMax); reason != "" {
			rows = wrapText("Reason: "+reason, inner)
		}
		box = titledBox(theme.Warning, "Shutdown request from "+name, rows, c)
		if rest != "" {
			for _, l := range wrapText(term.Sanitize(rest, term.Prose), c.W) {
				under = append(under, th.Render(theme.Subtle, l))
			}
		}
	case isFrame(body, "shutdown_approved"):
		return mailBlock{}, false // a message, in the detailed view
	case isFrame(body, "shutdown_rejected"):
		f, ok := mailFrame(body, "shutdown_rejected", "requestId", "from", "reason")
		if !ok {
			break
		}
		rows := dashedInset(wrapText("Reason: "+mailBody(frameStr(f, "reason"), mailLineMax), inner-2), inner, c)
		rows = append(rows, "")
		for _, l := range mailWrap("Teammate is still working. You can ask it to shut down again later.", inner) {
			rows = append(rows, th.Render(theme.Subtle, l))
		}
		box = titledBox(theme.Subtle, "Shutdown rejected by "+name, rows, c)
	case isFrame(body, "task_assignment"):
		f, ok := mailFrame(body, "task_assignment", "taskId", "subject", "description", "assignedBy")
		if !ok {
			break
		}
		var rows []string
		if subject := mailLine(frameStr(f, "subject"), mailLineMax); subject != "" {
			for _, l := range mailWrap(subject, inner) {
				rows = append(rows, theme.Spec{Bold: true}.Render(l))
			}
		}
		if desc := mailBody(frameStr(f, "description"), mailBodyMax); desc != "" {
			if len(rows) > 0 {
				rows = append(rows, "")
			}
			for _, l := range wrapText(desc, inner) {
				rows = append(rows, th.Render(theme.Subtle, l))
			}
		}
		box = titledBox(theme.Agent8, "Task #"+mailLine(frameStr(f, "taskId"), mailIDMax)+" assigned by "+name, rows, c)
	case isFrame(body, "teammate_terminated"):
		f, _ := mailFrame(body, "teammate_terminated", "message")
		msg := mailBody(frameStr(f, "message"), mailBodyMax)
		if msg == "" {
			break
		}
		box = titledBox(theme.Subtle, "Teammate stopped (from "+name+")", wrapText(msg, inner), c)
	}
	if box != nil {
		// The box has a blank row above and under it; the sender's row
		// comes first when the mail has a summary, and the detailed
		// view names the request under it.
		b := mailBlock{top: 1, bottom: 1, rows: append(box, under...)}
		if summary != "" {
			b.top = 0
			b.rows = append(append(mailHeader(name, m.color, summary, c), " "), b.rows...)
		}
		if id := mailRequestID(body); id != "" && c.O.Detailed {
			b.bottom = 0
			b.rows = append(b.rows, " ", "  "+th.Render(theme.Subtle, term.TruncateWith("Request ID: "+id, max(c.W-2, 1), g.Ellipsis)))
		}
		return b, true
	}
	if isFrame(body, "idle_notification") && m.summary == "" {
		return mailBlock{top: 1, rows: idleRows(body, name, m.color, c)}, true
	}
	if f, ok := mailFrame(body, "task_completed", "taskId"); ok {
		row := connector(c) + th.Render(theme.Success, g.Check) + " Completed task #" + mailLine(frameStr(f, "taskId"), mailIDMax)
		if subject := mailLine(frameStr(f, "taskSubject"), mailLineMax); subject != "" {
			row += th.Render(theme.Subtle, " ("+subject+")")
		}
		return mailBlock{top: 1, rows: append(mailHeader(name, m.color, summary, c), term.TruncateWith(row, c.W, g.Ellipsis))}, true
	}
	return mailBlock{}, false
}

// mailRequestID is the request id of a frame (alone, or before the
// daemon's instruction) as the detailed view names it: quoted.
func mailRequestID(body string) string {
	frame, _, _ := strings.Cut(body, "\n\n")
	for _, s := range []string{body, frame} {
		var f map[string]any
		if !strings.HasPrefix(s, "{") || json.Unmarshal([]byte(s), &f) != nil {
			continue
		}
		id, ok := f["requestId"].(string)
		if !ok {
			continue
		}
		r := []rune(id)
		tail := ""
		if len(r) > mailRequestIDMax {
			id, tail = string(r[:mailRequestIDMax]), "…"
		}
		b, _ := json.Marshal(id)
		quoted, _ := spellInvisible(string(b))
		return clean(quoted) + tail
	}
	return ""
}

// idleRows is the idle notice (Claude Code's `bi`; 2.1.339 and 2.1.341
// captured): `● Teammate @<name> finished` (failed / was interrupted
// otherwise, the bullet in the outcome's colour, the name bold in the
// sender's), with the start of the teammate's result dim under it, two
// columns in. The detailed view adds the task it completed, `Last DM:`
// with its last message to a peer, and shows the whole result as
// Markdown.
func idleRows(body, name, color string, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	var n struct {
		IdleReason      string `json:"idleReason"`
		Summary         string `json:"summary"`
		CompletedTaskID string `json:"completedTaskId"`
		Result          string `json:"result"`
		Error           string `json:"error"`
		FailureReason   string `json:"failureReason"`
	}
	_ = json.Unmarshal([]byte(body), &n)
	verb, tok := "finished", theme.Success
	switch n.IdleReason {
	case "failed":
		verb, tok = "failed", theme.Error
	case "interrupted":
		verb, tok = "was interrupted", theme.Warning
	}
	nameSp := mailSpec(color, c)
	nameSp.Bold = true
	row := bullet(c, tok) + "Teammate " + nameSp.Render("@"+name) + " " + verb
	if why := mailLine(nonEmpty(n.FailureReason, n.Error), mailSummaryMax); why != "" && n.IdleReason == "failed" {
		row += th.Render(theme.Subtle, ": "+why)
	}
	if id := mailLine(n.CompletedTaskID, mailIDMax); id != "" && c.O.Detailed {
		row += th.Render(theme.Subtle, " (task #"+id+")")
	}
	out := []string{term.TruncateWith(row, c.W, g.Ellipsis)}
	if dm := mailLine(n.Summary, mailLineMax); dm != "" && c.O.Detailed {
		for _, l := range mailWrap("Last DM: "+dm, max(c.W-2, 1)) {
			out = append(out, "  "+th.Render(theme.Subtle, l))
		}
	}
	res := strings.TrimSpace(term.Sanitize(n.Result, term.Prose))
	if res == "" {
		return out
	}
	if c.O.Detailed {
		for _, l := range transcript.MarkdownLines(res, max(c.W-2, 1), c.W, c.O) {
			out = append(out, "  "+l)
		}
		return out
	}
	first, rest, _ := strings.Cut(res, "\n")
	first = strings.TrimSpace(first)
	if strings.TrimSpace(rest) != "" {
		first += g.Ellipsis
	}
	return append(out, "  "+th.Render(theme.Subtle, term.TruncateWith(first, c.W-2, g.Ellipsis)))
}
