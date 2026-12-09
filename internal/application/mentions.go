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
	"sync"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/tools"
)

// "@" mentions attach their content (COMP-17, COMP-18; feature
// mention_attachments), as Claude Code 2.1.337 does: when a prompt
// starts a turn, each "@path", "@"path with spaces"", "@path#L10-20"
// and "@server:uri" in it is read, and the model gets what was read
// before the prompt's text, in the same user message:
//
//   - a file: "Called the Read tool with the following input: {...}"
//     and "Result of calling the Read tool:\n<the Read result>", each in
//     a <system-reminder>; a file too large for one Read is cut to its
//     first 2000 lines, with Claude Code's note;
//   - a directory: the same pair for the Bash tool and "ls <path>";
//   - an MCP resource: "Full contents of resource:", the text, and "Do
//     NOT read this resource again ...", or <mcp-resource ...>(No
//     content)</mcp-resource>.
//
// A file is read as the Read tool reads it and only when a Read call of
// it would go through unasked (the session's permission rules and
// working directories); anything else, a missing file included, is left
// as the text the user typed. The attachments live in the user_message
// item ("attachments", images in "images"); the transcript shows the
// prompt only.

// FeatureMentionAttachments advertises the behaviour.
const FeatureMentionAttachments = "mention_attachments"

const (
	// mentionMaxLines is Claude Code's cut of a large mentioned file.
	mentionMaxLines = 2000
	// mentionMax bounds the mentions read for one prompt.
	mentionMax = 50
)

var (
	mentionQuotedRE = regexp.MustCompile(`(?:^|\s)@"([^"]+)"`)
	mentionPlainRE  = regexp.MustCompile(`(?:^|\s)@([^\s]+)\b`)
	mentionMCPRE    = regexp.MustCompile(`^[^\s:/\\]+:[^\s]+$`)
	mentionRangeRE  = regexp.MustCompile(`^([^#]+)(?:#L(\d+)(?:-(\d+))?)?(?:#[^#]*)?$`)
)

// MentionContent is one content of a mentioned MCP resource.
type MentionContent struct {
	Text     string
	Binary   bool
	MimeType string
}

// MentionResourceReader reads an MCP resource for a mention; ok false
// when the session has no such server or it cannot be read.
type MentionResourceReader func(ctx context.Context, sessionID, server, uri string) (contents []MentionContent, ok bool)

var mentionResources struct {
	mu sync.RWMutex
	fn MentionResourceReader
}

// RegisterMentionResourceReader sets the reader of "@server:uri".
func (s *Services) RegisterMentionResourceReader(fn MentionResourceReader) {
	mentionResources.mu.Lock()
	defer mentionResources.mu.Unlock()
	mentionResources.fn = fn
}

// mentionRead is what the mentions of a prompt gave.
type mentionRead struct {
	texts  []string
	images []turn.InputImage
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

// peekGate lets through what the permission rules allow unasked.
type peekGate struct{ perms *permissions.Service }

func (g peekGate) Check(ctx context.Context, req tools.CheckRequest) (bool, string, error) {
	eff, err := g.perms.Peek(ctx, req)
	return err == nil && eff == permissions.Allow, "", err
}

func reminder(text string) string { return "<system-reminder>\n" + text + "\n</system-reminder>" }

func calledTool(tool string, input any) string {
	raw, _ := json.Marshal(input)
	return reminder("Called the " + tool + " tool with the following input: " + strings.ReplaceAll(string(raw), "<", "&lt;"))
}

// mentionAttachments reads what the "@" mentions of a starting prompt
// name. nil when there is nothing to attach.
func (s *Services) mentionAttachments(ctx context.Context, sess *session.Session, tr *turn.Turn) *mentionRead {
	if sess == nil || !strings.Contains(tr.Input, "@") {
		return nil
	}
	if src := tr.Metadata[turn.MetaSource]; src != "" && src != "user" {
		return nil // a notice, a wake: not typed by the user
	}
	names := parseMentions(tr.Input)
	if len(names) == 0 {
		return nil
	}
	reg, _, err := s.sessionExecutor(sess, tr.ID)
	if err != nil {
		return nil
	}
	ex := tools.NewExecutor(reg, peekGate{s.perms}, s.toolTimeout, s.log, nil)
	cwd := SessionCwd(sess)
	out := &mentionRead{}
	for _, name := range names {
		if strings.HasPrefix(name, "agent-") {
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
		abs = filepath.Clean(abs)
		st, err := os.Stat(abs)
		switch {
		case err == nil && st.IsDir():
			s.attachDir(ctx, ex, sess.ID, tr.ID, abs, out)
		case err == nil:
			s.attachFile(ctx, ex, sess.ID, tr.ID, abs, ref, out)
		case mentionMCPRE.MatchString(name):
			server, uri, _ := strings.Cut(name, ":")
			attachResource(ctx, sess.ID, server, uri, out)
		}
	}
	if len(out.texts) == 0 && len(out.images) == 0 {
		return nil
	}
	return out
}

func (s *Services) attachFile(ctx context.Context, ex *tools.Executor, sessionID, turnID, abs string, ref mentionRef, out *mentionRead) {
	input := map[string]any{"file_path": abs}
	if ref.offset > 0 {
		input["offset"], input["limit"] = ref.offset, ref.limit
	}
	run := func(in map[string]any) (tools.Result, bool) {
		raw, _ := json.Marshal(in)
		if !ex.Allowed(ctx, tools.Call{SessionID: sessionID, TurnID: turnID, RequestedBy: "mention", Name: "Read", Input: raw}) {
			return tools.Result{}, false
		}
		res, err := ex.Execute(ctx, sessionID, turnID, "mention", "Read", raw)
		return res, err == nil && !res.IsError
	}
	res, ok := run(input)
	truncated := false
	if !ok && ref.offset == 0 {
		// Too large for one Read: its first lines.
		res, ok = run(map[string]any{"file_path": abs, "limit": mentionMaxLines})
		truncated = ok
	}
	if !ok {
		return
	}
	text := res.Output
	var images []turn.InputImage
	if len(res.Parts) > 0 {
		text = tools.PartsText(res.Parts)
		for _, p := range res.Parts {
			if p.Type == "image" && p.Data != "" {
				images = append(images, turn.InputImage{MediaType: p.MediaType, Data: p.Data})
			}
		}
	}
	out.texts = append(out.texts, calledTool("Read", input))
	if len(images) > 0 {
		out.images = append(out.images, images...)
		return
	}
	out.texts = append(out.texts, reminder("Result of calling the Read tool:\n"+text))
	if truncated {
		out.texts = append(out.texts, reminder("Note: The file "+abs+" was too large and has been truncated to the first "+
			strconv.Itoa(mentionMaxLines)+" lines. No need to mention the truncation. Use Read to read more of the file if you need."))
	}
}

func (s *Services) attachDir(ctx context.Context, ex *tools.Executor, sessionID, turnID, abs string, out *mentionRead) {
	raw, _ := json.Marshal(map[string]any{"file_path": abs})
	if !ex.Allowed(ctx, tools.Call{SessionID: sessionID, TurnID: turnID, RequestedBy: "mention", Name: "Read", Input: raw}) {
		return
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") { // as ls lists
			names = append(names, e.Name())
		}
	}
	quoted := abs
	if strings.ContainsAny(abs, " \t'\"\\$`!*?()[]{}<>|&;#~") {
		quoted = "'" + strings.ReplaceAll(abs, "'", `'\''`) + "'"
	}
	out.texts = append(out.texts,
		calledTool("Bash", map[string]any{"command": "ls " + quoted, "description": "Lists files in " + abs}),
		reminder("Result of calling the Bash tool:\n"+strings.Join(names, "\n")))
}

func attachResource(ctx context.Context, sessionID, server, uri string, out *mentionRead) {
	mentionResources.mu.RLock()
	fn := mentionResources.fn
	mentionResources.mu.RUnlock()
	if fn == nil {
		return
	}
	contents, ok := fn(ctx, sessionID, server, uri)
	if !ok {
		return
	}
	esc := func(s string) string {
		return strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;").Replace(s)
	}
	var texts []string
	for _, c := range contents {
		switch {
		case c.Binary:
			mt := c.MimeType
			if mt == "" {
				mt = "application/octet-stream"
			}
			texts = append(texts, reminder("[Binary content: "+mt+"]"))
		default:
			texts = append(texts, reminder("Full contents of resource:"), reminder(c.Text),
				reminder("Do NOT read this resource again unless you think it may have changed, since you already have the full contents."))
		}
	}
	if len(texts) == 0 {
		texts = []string{reminder(`<mcp-resource server="` + esc(server) + `" uri="` + esc(uri) + `">(No content)</mcp-resource>`)}
	}
	out.texts = append(out.texts, texts...)
}
