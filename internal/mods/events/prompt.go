package events

import (
	"fmt"
	"regexp"
	"strings"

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
	host.RegisterEvent(host.EventSpec{Name: "prompt.attachment", Validate: ev3Strings("text")})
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

// SectionID names a system prompt section by its heading ("# Doing
// tasks" → "doing_tasks"; the environment and memory sections keep
// Claude Code's ids).
func SectionID(heading string) string {
	h := strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(heading), "#")))
	switch h {
	case "environment":
		return "env_info_simple"
	case "auto memory", "memory":
		return "memory"
	}
	id := strings.Trim(headingRE.ReplaceAllString(h, "_"), "_")
	if id == "" {
		return "intro"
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

// SplitSections cuts a system prompt at its "# " headings; the texts
// add up to the prompt. What precedes the first heading is "intro"; a
// repeated heading's id gets a suffix.
func SplitSections(system string) []ComposeSection {
	var out []ComposeSection
	start, id := 0, "intro"
	pos := 0
	for i, l := range strings.SplitAfter(system, "\n") {
		if i > 0 && strings.HasPrefix(l, "# ") {
			out = append(out, ComposeSection{ID: id, Text: system[start:pos], Scope: SectionScope(id)})
			start, id = pos, SectionID(strings.TrimSpace(l))
		}
		pos += len(l)
	}
	out = append(out, ComposeSection{ID: id, Text: system[start:], Scope: SectionScope(id)})
	seen := map[string]int{}
	for i := range out {
		n := seen[out[i].ID]
		seen[out[i].ID] = n + 1
		if n > 0 {
			out[i].ID = fmt.Sprintf("%s_%d", out[i].ID, n+1)
		}
	}
	return out
}

// SectionScope says whether a section is the same in every session
// (shared, cached for everyone) or this session's.
func SectionScope(id string) string {
	switch id {
	case "env_info_simple", "memory", "session_specific_guidance", "language", "output_style", "mcp_instructions":
		return "session"
	}
	return "shared"
}
