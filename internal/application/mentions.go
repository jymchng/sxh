package application

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// "@" mentions attach their content (COMP-17, COMP-18; feature
// mention_attachments), as Claude Code 2.1.339 does: when a prompt
// starts a turn, each "@path", "@"path with spaces"", "@path#L10-20",
// "@server:uri", "@agent-name" and "@"name (agent)"" in it is read:
//
//   - a file: "Called the Read tool with the following input: {...}"
//     and "Result of calling the Read tool:\n<the Read result>", each in
//     a <system-reminder>, before the prompt (an image: the Read call,
//     then the image); a file the session has read whole and that has
//     not changed is not attached again; a file too large for one Read
//     is not attached: a system message after the prompt says so;
//   - a directory: the same pair for the Bash tool and "ls <path>", the
//     directory's entries in directory order;
//   - an MCP resource: a system message after the prompt, "Full contents
//     of resource:", the text and "Do NOT read this resource again ...",
//     or <mcp-resource ...>(No content)</mcp-resource>;
//   - an agent: a system message asking the model to invoke it.
//
// The system notes of one prompt go in one system message, too-large
// files first, then resources, then agents. Only a deny rule keeps a
// file or directory from being read (files outside the working
// directories are read, as in Claude Code); a missing file is left as
// the text the user typed. The user_message item keeps what was read
// ("attachments", "mention_images", "mention_notes") and the rows the
// transcript shows under the prompt ("mentions": "Read README.md (5
// lines)", "Listed directory src/", "Referenced huge.txt (not read: too
// large, 394.5KB)", "Read MCP resource todo from docs").

// FeatureMentionAttachments advertises the behaviour.
const FeatureMentionAttachments = "mention_attachments"

// mentionMax bounds the mentions read for one prompt.
const mentionMax = 50

// jsSpace is what JavaScript's \s matches; Go's \s is the ASCII part only.
const jsSpace = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

// mentionBefore is what may stand before a mention's "@" (Claude Code
// 2.1.337 `Use`, W9o): the start, whitespace, or one of the CJK marks
// 。、？！ (capture cc-2.1.346/mentions: `see、@plain.go` attaches).
const mentionBefore = `(?:^|[` + jsSpace + `\x{3002}\x{3001}\x{ff1f}\x{ff01}])`

// A plain mention runs to the next whitespace and is then cut back to
// its last ASCII word boundary, as Claude Code does (W9o; \b is ASCII
// in both): `@café` names `caf`, `@日本語` names nothing, `@notes(1)`
// names `notes(1`. The "@" list therefore inserts such names quoted
// (D346-13; internal/tui/composer quoteMention).
var (
	mentionQuotedRE = regexp.MustCompile(mentionBefore + `@"([^"]+)"`)
	mentionPlainRE  = regexp.MustCompile(mentionBefore + `@([^` + jsSpace + `]+)\b`)
	mentionMCPRE    = regexp.MustCompile(`^[^\s:/\\]+:[^\s]+$`)
	mentionRangeRE  = regexp.MustCompile(`^([^#]+)(?:#L(\d+)(?:-(\d+))?)?(?:#[^#]*)?$`)
)

// MentionContent is one content of a mentioned MCP resource.
type MentionContent struct {
	Text     string
	Binary   bool
	MimeType string
}

// MentionResource is what an "@server:uri" mention gave: the resource's
// name and contents, or Denied when a deny rule on ReadMcpResourceTool
// kept it unread.
type MentionResource struct {
	Name     string
	Contents []MentionContent
	Denied   bool
}

// MentionResourceReader reads an MCP resource for a mention once the
// session's server lists it; denied, asked after the listing, tells
// whether a deny rule refuses the read. ok false when the server does
// not list it or it cannot be read.
type MentionResourceReader func(ctx context.Context, sessionID, server, uri string, denied func() bool) (res MentionResource, ok bool)

// RegisterMentionResourceReader sets the reader of "@server:uri".
func (s *Services) RegisterMentionResourceReader(fn MentionResourceReader) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.mentionResource = fn
}

// mentionRead is what the mentions of a prompt gave.
type mentionRead struct {
	// lead: <system-reminder> blocks that open the prompt's own user
	// message (the unknown slash command note), item field
	// "lead_reminders".
	lead   []string
	texts  []string       // <system-reminder> blocks before the prompt
	images []mentionImage // mentioned images, before the prompt
	// notes: the system notes after the prompt (too-large files,
	// resources, agents, in that order).
	notes                     []string
	tooLarge, resources, asks []string
	rows                      []MentionRow
	resourceRows              []MentionRow
}

// mentionImage is a mentioned image; At is the number of reminder blocks
// before it (Claude Code keeps the mention order).
type mentionImage struct {
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
	At        int    `json:"at"`
}

// MentionRow is a row the transcript shows under a prompt for one of its
// mentions (item field "mentions").
type MentionRow struct {
	// Type is "file", "directory", "too_large" or "mcp_resource".
	Type string `json:"type"`
	// Path is the file or directory relative to the working directory.
	Path string `json:"path,omitempty"`
	// Detail: "5 lines", "73 bytes" (file), the size (too_large).
	Detail string `json:"detail,omitempty"`
	// Server and Name: an MCP resource.
	Server string `json:"server,omitempty"`
	Name   string `json:"name,omitempty"`
}

func (r *mentionRead) empty() bool {
	return len(r.lead) == 0 && len(r.texts) == 0 && len(r.images) == 0 && len(r.notes) == 0 && len(r.rows) == 0
}

type mentionRef struct {
	path          string
	offset, limit int
}

// parseMentions lists the mentions of a prompt in order, once each.
func parseMentions(input string) (out []string) {
	seen := map[string]bool{}
	add := func(v string) {
		if v != "" && !seen[v] && len(out) < mentionMax {
			seen[v] = true
			out = append(out, v)
		}
	}
	type hit struct {
		at int
		v  string
	}
	var hits []hit
	for _, m := range mentionQuotedRE.FindAllStringSubmatchIndex(input, -1) {
		hits = append(hits, hit{m[2], input[m[2]:m[3]]})
	}
	for _, m := range mentionPlainRE.FindAllStringSubmatchIndex(input, -1) {
		if v := input[m[2]:m[3]]; !strings.HasPrefix(v, `"`) {
			hits = append(hits, hit{m[2], v})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].at < hits[j].at })
	for _, h := range hits {
		add(h.v)
	}
	return out
}

// peekGate lets through what no deny rule refuses (Claude Code reads a
// mentioned file unless the permission settings deny it, files outside
// the working directories included).
type peekGate struct{ perms *permissions.Service }

func (g peekGate) Check(ctx context.Context, req tools.CheckRequest) (bool, string, error) {
	denied, err := g.perms.DeniedByRule(ctx, req)
	return err == nil && !denied, "", err
}

// linkGate asks permissions.MentionLink about the path of a Read call.
type linkGate struct {
	perms *permissions.Service
	why   *string
}

func (g linkGate) Check(ctx context.Context, req tools.CheckRequest) (bool, string, error) {
	why, err := g.perms.MentionLink(ctx, req)
	if err != nil {
		return false, "", err
	}
	*g.why = why
	return true, "", nil
}

// linkNote is Claude Code 2.1.354's system note for a mention left out
// for where a link in the project leads ("" when it is attached).
func (s *Services) linkNote(ctx context.Context, reg *tools.Registry, sessionID, turnID, name, abs string) string {
	var why string
	tools.NewExecutor(reg, linkGate{s.perms, &why}, s.toolTimeout, s.log, nil).Allowed(ctx, readCall(sessionID, turnID, abs))
	if why == "" {
		return ""
	}
	return "The user @-mentioned " + name + ". It was not attached, because " + why
}

func reminder(text string) string { return "<system-reminder>\n" + text + "\n</system-reminder>" }

// readInput is the Read input as Claude Code writes it (file_path,
// offset, limit).
type readInput struct {
	FilePath string `json:"file_path"`
	Offset   int    `json:"offset,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

func calledTool(tool string, input any) string {
	raw, _ := json.Marshal(input)
	return reminder("Called the " + tool + " tool with the following input: " + strings.ReplaceAll(string(raw), "<", "&lt;"))
}

// mentionAttachments reads what the "@" mentions of a starting prompt
// name. nil when there is nothing to attach.
func (s *Services) mentionAttachments(ctx context.Context, sess *session.Session, tr *turn.Turn) *mentionRead {
	if sess == nil {
		return nil
	}
	// A plugin's waiting user rows ($.session.append) go first.
	// The unknown slash command note goes first (Claude Code 2.1.351).
	// The auto mode rules reminder opens the message (Claude Code 2.1.353, D353-97).
	return s.autoModeRulesAttachment(ctx, sess, tr, s.unknownCommandAttachment(ctx, sess, tr, withModNotes(sess.ID, s.ideAttachments(ctx, sess, tr, s.mentionReads(ctx, sess, tr)))))
}

func (s *Services) mentionReads(ctx context.Context, sess *session.Session, tr *turn.Turn) *mentionRead {
	return s.mentionReadsIn(ctx, sess, tr, tr.Input)
}

// commandMentionReads reads what the "@" mentions of a command's
// expanded prompt name: a skill or command file's own "@path", and one
// among its arguments (Claude Code 2.1.358, live: capture
// cc-2.1.358/extensions-runtime, case sk1).
func (s *Services) commandMentionReads(ctx context.Context, sess *session.Session, tr *turn.Turn) map[string]any {
	r := s.mentionReadsIn(ctx, sess, tr, tr.Metadata[turn.MetaCommandPrompt])
	if r == nil {
		return nil
	}
	extra := map[string]any{}
	r.store(extra)
	return extra
}

func (s *Services) mentionReadsIn(ctx context.Context, sess *session.Session, tr *turn.Turn, input string) *mentionRead {
	if sess == nil || !strings.Contains(input, "@") {
		return nil
	}
	if src := tr.Metadata[turn.MetaSource]; src != "" && src != "user" {
		return nil // a notice, a wake: not typed by the user
	}
	names := parseMentions(input)
	if len(names) == 0 {
		return nil
	}
	if s.attachmentsDisabled(ctx, sess.ID) {
		// Claude Code builds no mention attachment under
		// CLAUDE_CODE_DISABLE_ATTACHMENTS or bare mode (2.1.337 oVi with
		// f3r): the mention is sent as the text the user typed.
		return nil
	}
	reg, _, err := s.sessionExecutor(sess, tr.ID)
	if err != nil {
		return nil
	}
	ex := tools.NewExecutor(reg, peekGate{s.perms}, s.toolTimeout, s.log, nil)
	cwd := SessionCwd(sess)
	out := &mentionRead{}
	agentNames := s.mentionedAgents(ctx, sess, tr)
	isAgent := map[string]bool{}
	for _, n := range agentNames {
		isAgent["agent-"+n] = true
		isAgent[n+" (agent)"] = true
	}
	type resolved struct {
		name string
		ref  mentionRef
		abs  string
	}
	var mentions []resolved
	for _, name := range names {
		if strings.HasPrefix(name, "agent-") || isAgent[name] {
			continue // an agent mention
		}
		ref := mentionRef{path: name}
		if m := mentionRangeRE.FindStringSubmatch(name); m != nil {
			ref.path = m[1]
			if m[2] != "" {
				ref.offset, _ = strconv.Atoi(m[2])
				ref.limit = 1
				if m[3] != "" {
					if end, _ := strconv.Atoi(m[3]); end >= ref.offset {
						ref.limit = end - ref.offset + 1
					}
				}
			}
		}
		abs := ref.path
		if strings.HasPrefix(abs, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				abs = filepath.Join(home, abs[2:])
			}
		}
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, abs)
		}
		mentions = append(mentions, resolved{name, ref, filepath.Clean(abs)})
	}
	// The files the session had read whole before this prompt (Claude
	// Code reads a prompt's mentions together, so a file named twice is
	// attached twice).
	readBefore := map[string]bool{}
	for _, m := range mentions {
		if real, err := filepath.EvalSymlinks(m.abs); err == nil && builtin.FileReadWhole(sess.ID, real) {
			readBefore[m.abs] = true
		}
	}
	hooked := s.modsMentionHooked(ctx, sess.ID) // prompt.mention
	for _, m := range mentions {
		st, err := os.Stat(m.abs)
		if note := s.linkNote(ctx, reg, sess.ID, tr.ID, m.ref.path, m.abs); note != "" {
			// A Read deny rule leaves the mention out without a word.
			if ex.Allowed(ctx, readCall(sess.ID, tr.ID, m.abs)) {
				out.tooLarge = append(out.tooLarge, note)
			}
			continue
		}
		switch {
		case err == nil && st.IsDir():
			s.attachDir(ctx, ex, sess.ID, tr.ID, cwd, m.abs, out)
		case hooked && (err == nil || !mentionMCPRE.MatchString(m.name)) && ex.Allowed(ctx, readCall(sess.ID, tr.ID, m.abs)):
			s.modsMentionFile(ctx, ex, sess, tr, cwd, m.name, m.abs, m.ref, readBefore[m.abs], out)
		case err == nil:
			s.attachFile(ctx, ex, sess.ID, tr.ID, cwd, m.abs, st.Size(), m.ref, readBefore[m.abs], out)
		case mentionMCPRE.MatchString(m.name):
			server, uri, _ := strings.Cut(m.name, ":")
			s.attachResource(ctx, sess.ID, tr.ID, server, uri, out)
		}
	}
	for _, n := range agentNames {
		out.asks = append(out.asks, AgentMentionNote(n))
	}
	out.notes = append(append(append(out.notes, out.tooLarge...), out.resources...), out.asks...)
	out.rows = append(out.rows, out.resourceRows...)
	if out.empty() {
		return nil
	}
	return out
}

// AgentMentionNote is Claude Code's system note for an "@" mention of an
// agent (its trailing space included).
func AgentMentionNote(name string) string {
	return `The user has expressed a desire to invoke the agent "` + name + `". Please invoke the agent appropriately, passing in the required context to it. `
}

// tooLargeNote is Claude Code's system note for a mentioned file too
// large for one Read.
func tooLargeNote(abs string, size int64) string {
	return "The user @-mentioned " + abs + " (" + builtin.FormatFileSize(size) + "). Its contents were not attached because the file is too large to read all at once. " +
		"Read it in portions with the offset and limit parameters, starting with a few hundred lines, or search for specific content instead of reading the whole file. " +
		"Only if you genuinely need all of it, call Read with allow_large: true, which reads it whole when it still fits in your context."
}

// pdfReferenceNote is Claude Code's pdf_reference attachment: the system
// note for an @-mentioned PDF of more than ten pages (2.1.351, capture
// cc-2.1.351/r2-gaps-b/pdf-read-2.1.351.txt: since a Read without pages
// returns the first ten pages, the note no longer says it fails).
func pdfReferenceNote(abs string, pages int, size int64) string {
	return "PDF file: " + abs + " (" + strconv.Itoa(pages) + " pages, " + builtin.FormatFileSize(size) + "). " +
		"This PDF is too large to read all at once. You MUST use the Read tool with the pages parameter to read specific page ranges (e.g., pages: \"1-5\"). " +
		"Start by reading the first few pages to understand the structure, then read more as needed. Maximum 20 pages per request."
}

// pdfNotShownNote is Claude Code 2.1.351's Read result for an
// @-mentioned PDF it attaches no document for.
func pdfNotShownNote(abs string, size int64) string {
	return "PDF file: " + abs + " (" + builtin.FormatFileSize(size) + "). The content of this file is not shown here. Read the file to see it."
}

// displayPath is a path as the transcript rows show it: relative to the
// working directory.
func displayPath(cwd, abs string) string {
	if rel, err := filepath.Rel(cwd, abs); err == nil {
		return filepath.ToSlash(rel)
	}
	return abs
}

// lineCount is the number of lines of a text (a final newline ends the
// last line).
func lineCount(data []byte) int {
	n := strings.Count(string(data), "\n")
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func (s *Services) attachFile(ctx context.Context, ex *tools.Executor, sessionID, turnID, cwd, abs string, size int64, ref mentionRef, readBefore bool, out *mentionRead) {
	input := readInput{FilePath: abs, Offset: ref.offset, Limit: ref.limit}
	raw, _ := json.Marshal(input)
	call := tools.Call{SessionID: sessionID, TurnID: turnID, RequestedBy: "mention", Name: "Read", Input: raw}
	if !ex.Allowed(ctx, call) {
		return // a deny rule: nothing, no row
	}
	row := MentionRow{Type: "file", Path: displayPath(cwd, abs)}
	data, _ := os.ReadFile(abs)
	lines := lineCount(data)
	if readBefore {
		// Read whole before and unchanged: not attached again.
		row.Detail = plural(lines, "line")
		out.rows = append(out.rows, row)
		return
	}
	if strings.EqualFold(filepath.Ext(abs), ".pdf") {
		// A PDF of more than ten pages is not attached whole: the model
		// gets Claude Code's pdf_reference note and reads page ranges.
		if pages, ok := builtin.PDFPageCount(ctx, abs); ok && pages > builtin.PDFReferencePages {
			out.tooLarge = append(out.tooLarge, pdfReferenceNote(abs, pages, size))
			out.rows = append(out.rows, MentionRow{Type: "too_large", Path: row.Path, Detail: builtin.FormatFileSize(size)})
			return
		}
	}
	if ref.offset > 0 || ref.limit > 0 {
		// Some lines only: a file Claude wrote stays watched, so a change
		// the user made is still told (D346-11).
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			defer builtin.KeepWatchedRead(sessionID, real)()
		}
	}
	res, err := ex.Execute(ctx, sessionID, turnID, "mention", "Read", raw)
	if err != nil {
		return
	}
	if res.IsError {
		if strings.HasPrefix(res.Output, "File content (") && strings.Contains(res.Output, "exceeds maximum allowed") {
			out.tooLarge = append(out.tooLarge, tooLargeNote(abs, size))
			out.rows = append(out.rows, MentionRow{Type: "too_large", Path: row.Path, Detail: builtin.FormatFileSize(size)})
		}
		return
	}
	text := res.Output
	var images []turn.InputImage
	media := false
	if len(res.Parts) > 0 {
		text = tools.PartsText(res.Parts)
		for _, p := range res.Parts {
			switch p.Type {
			case "image":
				media = true
				if p.Data != "" {
					images = append(images, turn.InputImage{MediaType: p.MediaType, Data: p.Data})
				}
			case "document":
				media = true
				// Claude Code 2.1.351 attaches no document for an
				// @-mentioned PDF: the model is told to read it (D347-51,
				// capture cc-2.1.351/r2-gaps-b/pdf-read-2.1.351.txt).
				text = pdfNotShownNote(abs, size)
			}
		}
	}
	if media {
		row.Detail = builtin.FormatFileSize(size)
	} else {
		// The whole file's count, a range included: Claude Code 2.1.339
		// shows "Read README.md (5 lines)" for @README.md#L2-3.
		row.Detail = plural(lines, "line")
	}
	out.rows = append(out.rows, row)
	out.texts = append(out.texts, calledTool("Read", input))
	if len(images) > 0 {
		for _, im := range images {
			out.images = append(out.images, mentionImage{MediaType: im.MediaType, Data: im.Data, At: len(out.texts)})
		}
		return
	}
	out.texts = append(out.texts, reminder("Result of calling the Read tool:\n"+text))
}

func (s *Services) attachDir(ctx context.Context, ex *tools.Executor, sessionID, turnID, cwd, abs string, out *mentionRead) {
	raw, _ := json.Marshal(readInput{FilePath: abs})
	if !ex.Allowed(ctx, tools.Call{SessionID: sessionID, TurnID: turnID, RequestedBy: "mention", Name: "Read", Input: raw}) {
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		return
	}
	names, err := f.Readdirnames(-1) // directory order, hidden entries too (Claude Code's readdir)
	f.Close()
	if err != nil {
		return
	}
	quoted := abs
	if strings.ContainsAny(abs, " \t'\"\\$`!*?()[]{}<>|&;#~") {
		quoted = "'" + strings.ReplaceAll(abs, "'", `'\''`) + "'"
	}
	out.texts = append(out.texts,
		calledTool("Bash", map[string]any{"command": "ls " + quoted, "description": "Lists files in " + abs}),
		reminder("Result of calling the Bash tool:\n"+strings.Join(names, "\n")))
	out.rows = append(out.rows, MentionRow{Type: "directory", Path: strings.TrimSuffix(displayPath(cwd, abs), "/") + "/"})
}

// mcpReadResourceTool is Claude Code's tool name a deny rule names to
// keep "@" MCP resources unread.
const mcpReadResourceTool = "ReadMcpResourceTool"

func (s *Services) attachResource(ctx context.Context, sessionID, turnID, server, uri string, out *mentionRead) {
	s.ext.mu.RLock()
	fn := s.ext.mentionResource
	s.ext.mu.RUnlock()
	if fn == nil {
		return
	}
	denied := func() bool {
		input, _ := json.Marshal(map[string]string{"server": server, "uri": uri})
		d, err := s.perms.DeniedByRule(ctx, tools.CheckRequest{SessionID: sessionID, TurnID: turnID, Tool: mcpReadResourceTool, Input: input, RequestedBy: "user"})
		return err == nil && d
	}
	res, ok := fn(ctx, sessionID, server, uri, denied)
	if !ok {
		return
	}
	name, contents := res.Name, res.Contents
	if name == "" {
		name = uri
	}
	esc := func(s string) string {
		return strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;").Replace(s)
	}
	if res.Denied {
		// Claude Code 2.1.339: the note and "Did not read MCP resource
		// <name> from <server> (blocked by permission settings)".
		out.resources = append(out.resources, `<mcp-resource server="`+esc(server)+`" uri="`+esc(uri)+`">(Not read: this session's permissions do not allow it)</mcp-resource>`)
		out.resourceRows = append(out.resourceRows, MentionRow{Type: "mcp_resource", Server: server, Name: name, Detail: "denied"})
		return
	}
	var texts []string
	for _, c := range contents {
		switch {
		case c.Binary:
			mt := c.MimeType
			if mt == "" {
				mt = "application/octet-stream"
			}
			texts = append(texts, "[Binary content: "+mt+"]")
		default:
			texts = append(texts, "Full contents of resource:\n"+c.Text+
				"\n\nDo NOT read this resource again unless you think it may have changed, since you already have the full contents.")
		}
	}
	if len(texts) == 0 {
		texts = []string{`<mcp-resource server="` + esc(server) + `" uri="` + esc(uri) + `">(No content)</mcp-resource>`}
	}
	out.resources = append(out.resources, texts...)
	out.resourceRows = append(out.resourceRows, MentionRow{Type: "mcp_resource", Server: server, Name: name})
}

// mentionedAgents lists the agents the prompt mentions (agents.go).
func (s *Services) mentionedAgents(ctx context.Context, sess *session.Session, tr *turn.Turn) []string {
	ag := s.Agents()
	if ag == nil {
		return nil
	}
	return ag.mentionedAgents(ctx, sess.ID, sess.WorkspacePath, tr)
}

// store records what the mentions gave in a user_message item's content.
func (r *mentionRead) store(content map[string]any) {
	if r == nil {
		return
	}
	if len(r.lead) > 0 {
		content["lead_reminders"] = r.lead
	}
	if len(r.texts) > 0 {
		content["attachments"] = r.texts
	}
	if len(r.images) > 0 {
		content["mention_images"] = r.images
	}
	if len(r.notes) > 0 {
		content["mention_notes"] = r.notes
	}
	if len(r.rows) > 0 {
		content["mentions"] = r.rows
	}
}

// foldedBlocks are the mention blocks of a prompt folded into a running
// or starting turn: the reminders, the notes as reminders, the images.
func (r *mentionRead) foldedBlocks() []providers.ContentBlock {
	if r == nil {
		return nil
	}
	var out []providers.ContentBlock
	for _, t := range r.lead {
		out = append(out, providers.TextBlock{Text: t})
	}
	img := 0
	for i := 0; i <= len(r.texts); i++ {
		for ; img < len(r.images) && r.images[img].At <= i; img++ {
			out = append(out, providers.ImageBlock{MediaType: r.images[img].MediaType, Data: r.images[img].Data})
		}
		if i < len(r.texts) {
			out = append(out, providers.TextBlock{Text: r.texts[i]})
		}
	}
	for _, n := range r.notes {
		out = append(out, providers.TextBlock{Text: reminder(n)})
	}
	return out
}
