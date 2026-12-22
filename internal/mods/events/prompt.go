package events

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"regexp"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterEvent(host.EventSpec{Name: "prompt.submit", Pinned: []string{"command", "isMeta", "origin", "turnId", "wait", "attachments"},
		Validate: validatePromptSubmit})
	host.RegisterEvent(host.EventSpec{Name: "prompt.compose", Pinned: []string{"model", "promptModel", "surfaces", "tools", "outputStyle", "traits"},
		Validate: validateCompose})
	host.RegisterEvent(host.EventSpec{Name: "prompt.section", Pinned: []string{"name"}, Validate: validateNullableText})
	host.RegisterEvent(host.EventSpec{Name: "prompt.context", Validate: validateContext})
	host.RegisterEvent(host.EventSpec{Name: "prompt.attachment", Pinned: []string{"type", "origin", "detail", "agentId"}, Validate: validateAttachment})
	host.RegisterEvent(host.EventSpec{Name: "prompt.mention", Pinned: []string{"mention", "agentId"}, Validate: validateMention})
	host.RegisterEvent(host.EventSpec{Name: "skill.prompt", Pinned: []string{"skill", "frontmatter", "frontmatterProblem", "source", "pluginName", "path"},
		Validate: ev3Strings("text")})
}

// DropLimit is where a drop's reason is cut (2.1.292).
const DropLimit = 4096

func validatePromptSubmit(r host.Value) error {
	if _, ok := r.(*jsrt.Object); !ok {
		return fmt.Errorf("not an object")
	}
	if d, ok := jsrt.Field(r, "drop"); ok {
		if _, isStr := d.(string); !isStr {
			return fmt.Errorf("drop is not a string")
		}
		return nil
	}
	if err := ev3Strings("text")(r); err != nil {
		return err
	}
	return validateContextList(r)
}

func validateContextList(r host.Value) error {
	c, ok := jsrt.Field(r, "context")
	if !ok || c == nil {
		return nil
	}
	if _, u := c.(jsrt.Undefined); u {
		return nil
	}
	list, ok := c.([]any)
	if !ok {
		return fmt.Errorf("context is not an array of strings")
	}
	for _, x := range list {
		s, isStr := x.(string)
		if !isStr {
			return fmt.Errorf("context is not an array of strings")
		}
		if s == "" {
			return fmt.Errorf("context holds an empty string")
		}
	}
	return nil
}

// Origin is a prompt's origin (PromptOrigin): its kind, and the plugin
// or channel server it names.
type Origin struct {
	Kind   string // composer, sdk, task-notification, scheduled-trigger, peer, plugin, unclassified, ...
	Name   string // plugin
	Server string // channel
	AsUser bool   // plugin
}

// Value renders the origin.
func (o Origin) Value() *jsrt.Object {
	v := jsrt.NewObject("kind", o.Kind)
	switch o.Kind {
	case "plugin":
		v.Set("name", o.Name)
		if o.AsUser {
			v.Set("asUser", true)
		}
	case "channel":
		v.Set("server", o.Server)
	}
	return v
}

// Attachment is one non-text item of a submission.
type Attachment struct {
	Type      string // image, audio, document
	MediaType string
	Filename  string
	ID        string
	// Data is the item's bytes, base64, for $.prompt.media; it is not
	// part of e. Unreadable, when set, is why the model will not receive
	// the item as media.
	Data       string
	Unreadable string
}

var (
	flightMu sync.Mutex
	flight   = map[string][]Attachment{} // session id -> the submission's media
)

// MediaInFlight says which media the session's prompt.submit in flight
// carries: $.prompt.media reads them by id until done is called (the
// submission has settled).
func MediaInFlight(sessionID string, items []Attachment) (done func()) {
	flightMu.Lock()
	prev, had := flight[sessionID]
	flight[sessionID] = items
	flightMu.Unlock()
	return func() {
		flightMu.Lock()
		if had {
			flight[sessionID] = prev
		} else {
			delete(flight, sessionID)
		}
		flightMu.Unlock()
	}
}

// FlightMedia is the item the session's submission in flight lists
// under id.
func FlightMedia(sessionID, id string) (Attachment, bool) {
	flightMu.Lock()
	defer flightMu.Unlock()
	for _, a := range flight[sessionID] {
		if a.ID == id && id != "" {
			return a, true
		}
	}
	return Attachment{}, false
}

// Submit is what prompt.submit hears.
type Submit struct {
	Text        string
	Command     string // the command's name, no slash ("" none)
	Args        string
	IsMeta      bool
	Attachments []Attachment
	TurnID      string // the running turn the prompt was typed over
	Wait        bool
	Origin      Origin
}

// PromptSubmit is prompt.submit's e.
func PromptSubmit(s Submit) *jsrt.Object {
	e := jsrt.NewObject("text", s.Text)
	if s.Command != "" {
		e.Set("command", jsrt.NewObject("name", s.Command, "args", s.Args))
	}
	if s.IsMeta {
		e.Set("isMeta", true)
	}
	if len(s.Attachments) > 0 {
		list := make([]any, 0, len(s.Attachments))
		for _, a := range s.Attachments {
			o := jsrt.NewObject("type", a.Type)
			if a.MediaType != "" {
				o.Set("mediaType", a.MediaType)
			}
			if a.Filename != "" {
				o.Set("filename", a.Filename)
			}
			if a.ID != "" {
				o.Set("id", a.ID)
			}
			list = append(list, o)
		}
		e.Set("attachments", list)
	}
	if s.TurnID != "" {
		e.Set("turnId", s.TurnID)
	}
	e.Set("wait", s.Wait)
	e.Set("origin", s.Origin.Value())
	return e
}

// PromptSubmitCore is core's answer: the prompt that arrived at the
// bottom, {text, context?, origin?}.
func PromptSubmitCore(e host.Value) host.Value {
	r := jsrt.NewObject("text", jsrt.StringField(e, "text"))
	if c, ok := jsrt.Field(e, "context"); ok && c != nil {
		if _, u := c.(jsrt.Undefined); !u {
			r.Set("context", c)
		}
	}
	if o, ok := jsrt.Field(e, "origin"); ok {
		r.Set("origin", o)
	}
	return r
}

// Entered reads the prompt that entered from core's e: its text and the
// context blocks the hooks attached.
func Entered(e host.Value) (text string, context []string) {
	text = jsrt.StringField(e, "text")
	if c, ok := jsrt.Field(e, "context"); ok {
		if list, isList := c.([]any); isList {
			for _, x := range list {
				if s, isStr := x.(string); isStr && s != "" {
					context = append(context, s)
				}
			}
		}
	}
	return text, context
}

// Dropped reads a drop's reason ("" when the prompt was not dropped),
// cut at DropLimit.
func Dropped(r host.Value) (string, bool) {
	d, ok := jsrt.Field(r, "drop")
	if !ok {
		return "", false
	}
	s, _ := d.(string)
	if len(s) > DropLimit {
		s = s[:DropLimit]
	}
	return s, true
}

// ComposeSection is one section of the system prompt (prompt.compose).
type ComposeSection struct {
	ID    string
	Text  string
	Scope string // shared, session
}

// Compose is prompt.compose's e.
type Compose struct {
	Model, PromptModel string
	Surfaces           []string
	Tools              []string
	OutputStyle        string // "" default
	KeepCoding         bool
	Traits             []string
}

// PromptCompose is prompt.compose's e.
func PromptCompose(c Compose) *jsrt.Object {
	var style any
	if c.OutputStyle != "" {
		style = jsrt.NewObject("name", c.OutputStyle, "isKeepingCodingInstructions", c.KeepCoding)
	}
	return jsrt.NewObject("model", c.Model, "promptModel", c.PromptModel, "surfaces", ev3List(c.Surfaces),
		"tools", ev3List(c.Tools), "outputStyle", style, "traits", ev3List(c.Traits))
}

func ev3List(s []string) []any {
	out := make([]any, 0, len(s))
	for _, x := range s {
		out = append(out, x)
	}
	return out
}

// ComposeResult renders sections as prompt.compose answers them.
func ComposeResult(secs []ComposeSection) *jsrt.Object {
	list := make([]any, 0, len(secs))
	for _, s := range secs {
		list = append(list, jsrt.NewObject("id", s.ID, "text", s.Text, "scope", s.Scope))
	}
	return jsrt.NewObject("sections", list)
}

// ReadSections reads prompt.compose's answer.
func ReadSections(r host.Value) []ComposeSection {
	v, _ := jsrt.Field(r, "sections")
	list, _ := v.([]any)
	out := make([]ComposeSection, 0, len(list))
	for _, x := range list {
		out = append(out, ComposeSection{ID: jsrt.StringField(x, "id"), Text: jsrt.StringField(x, "text"), Scope: jsrt.StringField(x, "scope")})
	}
	return out
}

func validateCompose(r host.Value) error {
	v, ok := jsrt.Field(r, "sections")
	if !ok {
		return fmt.Errorf("sections is missing")
	}
	list, ok := v.([]any)
	if !ok {
		return fmt.Errorf("sections is not an array")
	}
	for _, x := range list {
		if err := ev3Strings("id", "text")(x); err != nil {
			return fmt.Errorf("a section: %v", err)
		}
		if sc := jsrt.StringField(x, "scope"); sc != "shared" && sc != "session" {
			return fmt.Errorf("a section's scope is neither shared nor session")
		}
	}
	return nil
}

func validateNullableText(r host.Value) error {
	if _, ok := r.(*jsrt.Object); !ok {
		return fmt.Errorf("not an object")
	}
	v, ok := jsrt.Field(r, "text")
	if !ok {
		return fmt.Errorf("text is missing")
	}
	switch v.(type) {
	case nil, string:
		return nil
	}
	return fmt.Errorf("text is neither a string nor null")
}

// PromptSection is prompt.section's e: {name, text}.
func PromptSection(name string, text *string) *jsrt.Object {
	var t any
	if text != nil {
		t = *text
	}
	return jsrt.NewObject("name", name, "text", t)
}

// SectionText reads a prompt.section answer: its text (nil when the
// section is left out) and breakPromptCache.
func SectionText(r host.Value) (*string, bool) {
	v, _ := jsrt.Field(r, "text")
	b, _ := jsrt.Field(r, "breakPromptCache")
	brk, _ := b.(bool)
	if s, ok := v.(string); ok {
		return &s, brk
	}
	return nil, brk
}

var headingRE = regexp.MustCompile(`[^a-z0-9]+`)

// SectionID names a section that is none of Claude Code's by its
// heading ("# My notes" → "my_notes").
func SectionID(heading string) string {
	h := strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(heading), "#")))
	id := strings.Trim(headingRE.ReplaceAllString(h, "_"), "_")
	if id == "" {
		return "section"
	}
	return id
}

// ContextBlock is one block of the first user message's context
// (prompt.context): claudeMd, userEmail, attachedProject, currentDate.
type ContextBlock struct {
	Name, Text string
}

// PromptContext is prompt.context's e: {blocks, instructionFiles?}.
func PromptContext(blocks []ContextBlock) *jsrt.Object {
	list := make([]any, 0, len(blocks))
	for _, b := range blocks {
		list = append(list, jsrt.NewObject("name", b.Name, "text", b.Text))
	}
	return jsrt.NewObject("blocks", list)
}

// ReadBlocks reads prompt.context's answer.
func ReadBlocks(r host.Value) []ContextBlock {
	v, _ := jsrt.Field(r, "blocks")
	list, _ := v.([]any)
	out := make([]ContextBlock, 0, len(list))
	for _, x := range list {
		out = append(out, ContextBlock{Name: jsrt.StringField(x, "name"), Text: jsrt.StringField(x, "text")})
	}
	return out
}

func validateContext(r host.Value) error {
	v, ok := jsrt.Field(r, "blocks")
	if !ok {
		return fmt.Errorf("blocks is missing")
	}
	list, ok := v.([]any)
	if !ok {
		return fmt.Errorf("blocks is not an array")
	}
	for _, x := range list {
		if err := ev3Strings("name", "text")(x); err != nil {
			return fmt.Errorf("a block: %v", err)
		}
	}
	return nil
}

// PromptAttachment is prompt.attachment's e for an attachment kind the
// engine injects: {type, text, ...detail}.
func PromptAttachment(kind, text string, detail map[string]any) *jsrt.Object {
	e := jsrt.NewObject("type", kind, "text", text)
	for k, v := range detail {
		e.Set(k, v)
	}
	return e
}

// PromptMention is prompt.mention's e: {mention, path, offset?, limit?,
// agentId?}.
func PromptMention(mention, path string, offset, limit int, agentID string) *jsrt.Object {
	e := jsrt.NewObject("mention", mention, "path", path)
	if offset > 0 {
		e.Set("offset", float64(offset))
	}
	if limit > 0 {
		e.Set("limit", float64(limit))
	}
	return withAgent(e, agentID)
}

// validateAttachment: {text: string | null}.
func validateAttachment(r host.Value) error {
	if _, ok := r.(*jsrt.Object); !ok {
		return fmt.Errorf("not an object")
	}
	v, ok := jsrt.Field(r, "text")
	if !ok {
		return fmt.Errorf("text is missing")
	}
	switch v.(type) {
	case string, nil:
		return nil
	}
	return fmt.Errorf("text is not a string or null")
}

func validateMention(r host.Value) error {
	if _, ok := r.(*jsrt.Object); !ok {
		return fmt.Errorf("not an object")
	}
	if d, ok := jsrt.Field(r, "deny"); ok {
		if _, isStr := d.(string); !isStr {
			return fmt.Errorf("deny is not a string")
		}
		return nil
	}
	if err := ev3Strings("type")(r); err != nil {
		return err
	}
	return validateContextList(r)
}

// Skill is what skill.prompt hears.
type Skill struct {
	Name, Text, Source, PluginName, Path string
	Frontmatter                          map[string]any
	FrontmatterProblem                   string
}

// SkillPrompt is skill.prompt's e: {skill, text, frontmatter,
// frontmatterProblem?, source, pluginName?, path?}.
func SkillPrompt(s Skill) *jsrt.Object {
	fm := jsrt.NewObject()
	for k, v := range s.Frontmatter {
		fm.Set(k, v)
	}
	e := jsrt.NewObject("skill", s.Name, "text", s.Text, "frontmatter", fm)
	if s.FrontmatterProblem != "" {
		e.Set("frontmatterProblem", s.FrontmatterProblem)
	}
	e.Set("source", s.Source)
	if s.PluginName != "" {
		e.Set("pluginName", s.PluginName)
	}
	if s.Path != "" {
		e.Set("path", s.Path)
	}
	return e
}

// TextCore is the core answer {text: e.text} of the text events
// (skill.prompt, attribution.text, prompt.attachment).
func TextCore(e host.Value) host.Value {
	return jsrt.NewObject("text", jsrt.StringField(e, "text"))
}

// sectionStarts are the openings of Claude Code's sections of the main
// prompt and their ids (live, Claude Code 2.1.341, 2026-12-10: the
// lean prompt opens lean_body; the older one intro, system, doing_tasks,
// actions, tools, tone, communication).
var sectionStarts = []struct{ start, id string }{
	{"# System\n", "system"},
	{"# Doing tasks\n", "doing_tasks"},
	{"# Executing actions with care\n", "actions"},
	{"# Using your tools\n", "tools"},
	{"# Tone and style\n", "tone"},
	{"# Text output (does not apply to tool calls)\n", "communication"},
	{ccprompt.Pronouns, "pronouns"},
	{ccprompt.ActionCaution, "action_caution"},
	{ccprompt.PublishCaution, "action_caution"}, // the 5.6 models
	{ccprompt.Privacy, "user_privacy"},
	{"This iteration of Claude is ", "fable_identity"},
	{"The training of ", "llm_rnd_capabilities"},
	{"# Session-specific guidance\n", "session_guidance"},
	{"# Memory\n", "memory"},
	{"# auto memory\n", "memory"},
	{"# Environment\n", "env_info_simple"},
	{"# Context management\n", "context_management"},
	{ccprompt.ActDontRederive, "act_dont_rederive"},
	{ccprompt.GamesNote, "original_games"},
	{"If asked to build a copy of someone else's video game", "original_works"},
	{"The user knows their situation better than you do", "legitimate_work"},
	{"The reasoning effort setting changes how much you think", "heron_brook"},
	{"# Delivering work\n", "delivering_work_max"},
	{"# Corrections\n", "overcorrection"},
	{"Do not use the Agent tool, workflows, or deep-research", "opus5_reduced_delegation"},
	{"# Finishing work\n", "finishing_work"},
	{"# Memory, notes and feedback\n", "notes_and_feedback"},
	{"<total_tokens>", "total_tokens"},
}

// sharedSections are the sections before the prompt cache's boundary.
var sharedSections = map[string]bool{"lean_body": true, "intro": true, "system": true, "doing_tasks": true,
	"actions": true, "tools": true, "tone": true}

// SplitSections cuts a main prompt into Claude Code's sections: the
// identity line is not one (Prefix); each section starts at a blank
// line with one of Claude Code's openings, or a "# " heading of none of
// them (named by SectionID); what opens the prompt is lean_body, or
// intro in the older prompt. JoinSections puts them back.
func SplitSections(system string) (prefix string, out []ComposeSection) {
	body := system
	if i := strings.Index(system, "\n"); i >= 0 {
		prefix, body = system[:i], system[i:]
	} else {
		return "", []ComposeSection{{ID: "lean_body", Text: system, Scope: "shared"}}
	}
	type cut struct {
		at int
		id string
	}
	var cuts []cut
	for i := 0; i < len(body); {
		j := strings.Index(body[i:], "\n\n")
		if j < 0 {
			break
		}
		at := i + j + 2
		rest := body[at:]
		id := ""
		for _, st := range sectionStarts {
			if strings.HasPrefix(rest, st.start) {
				id = st.id
				break
			}
		}
		if id == "" && strings.HasPrefix(rest, "# ") && !strings.HasPrefix(rest, "# Harness\n") {
			id = SectionID(rest[:strings.IndexByte(rest+"\n", '\n')])
		}
		if id != "" {
			cuts = append(cuts, cut{at, id})
		}
		i = at
	}
	first := "lean_body"
	for _, c := range cuts {
		if c.id == "system" {
			first = "intro"
			break
		}
	}
	start, id := 0, first
	for _, c := range cuts {
		out = append(out, ComposeSection{ID: id, Text: body[start : c.at-2]})
		start, id = c.at, c.id
	}
	out = append(out, ComposeSection{ID: id, Text: body[start:]})
	seen := map[string]int{}
	for i := range out {
		n := seen[out[i].ID]
		seen[out[i].ID] = n + 1
		if n > 0 {
			out[i].ID = fmt.Sprintf("%s_%d", out[i].ID, n+1)
		}
		out[i].Scope = SectionScope(out[i].ID)
	}
	return prefix, out
}

// JoinSections is the prompt of a prefix (the identity line) and its
// sections, joined by a blank line as Claude Code joins them.
func JoinSections(prefix string, secs []ComposeSection) string {
	texts := make([]string, 0, len(secs))
	for _, s := range secs {
		texts = append(texts, s.Text)
	}
	return prefix + strings.Join(texts, "\n\n")
}

// SectionScope says which side of the cache boundary a section is on:
// Claude Code's static sections are shared, every other one session.
func SectionScope(id string) string {
	if sharedSections[id] {
		return "shared"
	}
	return "session"
}
