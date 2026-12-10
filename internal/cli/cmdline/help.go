package cmdline

import (
	"regexp"
	"sort"
	"strings"
)

// HelpWidth is the width help text is wrapped to when the caller gives
// none: commander's default for output that is not a terminal.
const HelpWidth = 80

// maxTerm is the widest option or command term that still has its
// description beside it; a wider one stands on its own line with the
// description below, as in `claude --help`.
const maxTerm = 36

// Path is the command's full name: "sxh plugin install".
func (c *Command) Path() string {
	if c.parent == nil {
		return c.Name
	}
	return c.parent.Path() + " " + c.Name
}

// Help renders the command's help page, in commander's layout as Claude
// Code configures it: usage, description, arguments, options sorted by
// long name, commands sorted by name. width 0 means HelpWidth.
func (c *Command) Help(width int) string {
	c.Link()
	if c.Text != "" {
		return c.Text
	}
	if width <= 0 {
		width = HelpWidth
	}
	type item struct{ term, desc, key string }
	var args, opts, cmds []item
	described := false
	for _, a := range c.Args {
		described = described || a.Desc != ""
	}
	if described {
		for _, a := range c.Args {
			args = append(args, item{term: a.bare(), desc: a.Desc})
		}
	}
	for _, o := range c.Options {
		o.init()
		if !o.Hidden {
			opts = append(opts, item{term: o.Flags, desc: o.description(), key: o.key})
		}
	}
	opts = append(opts, item{term: "-h, --help", desc: "Display help for command", key: "help"})
	sort.SliceStable(opts, func(i, j int) bool { return sortKey(opts[i].key) < sortKey(opts[j].key) })
	for _, sub := range c.Commands {
		if !sub.Hidden {
			cmds = append(cmds, item{term: sub.term(), desc: sub.Summary, key: sub.Name})
		}
	}
	if c.HelpCommand {
		cmds = append(cmds, item{term: "help [command]", desc: "display help for command", key: "help"})
	}
	sort.SliceStable(cmds, func(i, j int) bool { return sortKey(cmds[i].key) < sortKey(cmds[j].key) })

	pad := 0
	for _, list := range [][]item{args, opts, cmds} {
		for _, it := range list {
			pad = max(pad, len([]rune(it.term)))
		}
	}
	pad = min(pad, maxTerm)

	var b strings.Builder
	b.WriteString("Usage: " + c.usageLine() + "\n\n")
	if desc := firstNonEmpty(c.Desc, c.Summary); desc != "" {
		b.WriteString(wrap(desc, width) + "\n\n")
	}
	section := func(title string, list []item) {
		if len(list) == 0 {
			return
		}
		b.WriteString(title + "\n")
		for _, it := range list {
			b.WriteString(formatItem(it.term, it.desc, pad, width) + "\n")
		}
		b.WriteString("\n")
	}
	section("Arguments:", args)
	section("Options:", opts)
	section("Commands:", cmds)
	out := strings.TrimSuffix(b.String(), "\n")
	if c.After != "" {
		out += "\n" + c.After
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
	}
	return out
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// sortKey orders options and commands as Claude Code's help does: by
// name, letters without regard to case.
func sortKey(s string) string { return strings.ToLower(s) }

// description is the option's help text with its choices, default and
// preset, as commander appends them.
func (o *Option) description() string {
	var extra []string
	if len(o.Choices) > 0 {
		quoted := make([]string, len(o.Choices))
		for i, c := range o.Choices {
			quoted[i] = `"` + c + `"`
		}
		extra = append(extra, "choices: "+strings.Join(quoted, ", "))
	}
	if o.Extra != "" {
		extra = append(extra, o.Extra)
	}
	if len(extra) == 0 {
		return o.Desc
	}
	return o.Desc + " (" + strings.Join(extra, ", ") + ")"
}

// term is the command as its parent lists it: `name|alias [options]
// <args>`.
func (c *Command) term() string {
	t := c.Name
	if len(c.Aliases) > 0 {
		t += "|" + c.Aliases[0]
	}
	if len(c.Options) > 0 || c.OptionsTerm {
		t += " [options]"
	}
	for _, a := range c.Args {
		t += " " + a.Name
	}
	return t
}

func (c *Command) usageLine() string {
	name := c.Name
	if len(c.Aliases) > 0 {
		name += "|" + c.Aliases[0]
	}
	if c.parent != nil {
		name = c.parent.Path() + " " + name
	}
	if c.Usage != "" {
		return name + " " + c.Usage
	}
	usage := " [options]"
	if len(c.Commands) > 0 {
		usage += " [command]"
	}
	for _, a := range c.Args {
		usage += " " + a.Name
	}
	return name + usage
}

// formatItem lays out one term with its description (commander's
// formatItem; a term wider than the column goes on its own line).
func formatItem(term, desc string, pad, width int) string {
	const indent, spacer = 2, 2
	if desc == "" {
		return "  " + term
	}
	n := len([]rune(term))
	if n > pad {
		const under = 6
		return "  " + term + "\n" + strings.Repeat(" ", under) +
			strings.ReplaceAll(wrap(desc, width-under), "\n", "\n"+strings.Repeat(" ", under))
	}
	remaining := width - pad - spacer - indent
	text := desc
	if remaining >= minWidthToWrap {
		text = strings.ReplaceAll(wrap(desc, remaining), "\n", "\n"+strings.Repeat(" ", pad+spacer+indent))
	}
	return "  " + term + strings.Repeat(" ", pad-n+spacer) + text
}

// minWidthToWrap is commander's threshold below which text is left
// unwrapped.
const minWidthToWrap = 40

var chunkPattern = regexp.MustCompile(`\s*\S+`)

// wrap is commander's boxWrap: words are kept whole, a line break
// replaces the space before the word that does not fit.
func wrap(s string, width int) string {
	if width < minWidthToWrap {
		return s
	}
	var lines []string
	for _, raw := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		chunks := chunkPattern.FindAllString(raw, -1)
		if len(chunks) == 0 {
			lines = append(lines, "")
			continue
		}
		line := chunks[0]
		sum := len([]rune(line))
		for _, chunk := range chunks[1:] {
			w := len([]rune(chunk))
			if sum+w <= width {
				line += chunk
				sum += w
				continue
			}
			lines = append(lines, line)
			line = strings.TrimLeft(chunk, " \t")
			sum = len([]rune(line))
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
