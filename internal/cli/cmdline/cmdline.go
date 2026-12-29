// Package cmdline parses a command line the way Claude Code's parser
// (commander) does, so that `sxh` takes Claude Code's flags with the
// same syntax, the same error messages and the same help layout:
//
//   - long options with two dashes, `--flag value` or `--flag=value`;
//     short options with one (`-p`), combinable (`-pc`), with an attached
//     value (`-nname`);
//   - a required value (`<x>`) is the next argument whatever it looks
//     like; an optional value (`[x]`) is the next argument unless it
//     starts with a dash; a variadic value (`<x...>`) takes every
//     following argument up to the next option, and the option may be
//     repeated;
//   - `--` ends the options;
//   - the first operand selects a subcommand when it names one and no
//     unknown option came before it; otherwise options and operands may
//     be mixed;
//   - errors are commander's: `error: unknown option '--x'` with a
//     `(Did you mean --y?)` line, `error: option '--x <v>' argument
//     missing`, `error: option '--x <v>' argument 'a' is invalid. …`;
//     a caller prints them and exits with status 1.
package cmdline

import (
	"fmt"
	"sort"
	"strings"
)

// Option declares one option of a command.
type Option struct {
	// Flags is commander's flags string: "-d, --debug [filter]",
	// "--allowedTools, --allowed-tools <tools...>", "--bare".
	Flags string
	// Desc is the help text. Choices are appended to it in help.
	Desc string
	// Hidden options parse and are left out of the help.
	Hidden bool
	// Choices are the accepted values ("" = any).
	Choices []string
	// Accept are further accepted values that help and the error text
	// do not list (Claude Code's --permission-mode still takes
	// "default", the old name of "manual").
	Accept []string
	// Extra is appended inside the description's parenthesis after the
	// choices, as commander prints defaults and presets:
	// `default: "host"`, `preset: "true"`.
	Extra string
	// Check validates a value; its error text follows "is invalid. ".
	Check func(value string) error
	// Required options must be given: commander reports a missing one
	// (`error: required option '--config <path>' not specified`)
	// before an unknown option.
	Required bool
	// EqOnly marks a flag that takes a value only as --flag=value
	// (`--tmux=classic`); alone it is a plain flag. With Accept set,
	// --flag=other is an unknown option, as commander has it.
	EqOnly bool
	// Repeat collects every value of a repeated option (commander's
	// collect argParser: --plugin-dir A --plugin-dir B); without it the
	// last value given wins.
	Repeat bool
	// Immediate options end the parsing where they stand, as
	// commander's version option does: `--bogus --version` prints the
	// version.
	Immediate bool

	short, long string // "-d", "--debug"; for two long names short is the first
	key         string // "debug"
	required    bool   // <value>
	optional    bool   // [value]
	variadic    bool   // <value...>
}

// Key is the option's name in a Parsed: its long name without dashes
// (of the last long name when it has two).
func (o *Option) Key() string { o.init(); return o.key }

func (o *Option) init() {
	if o.key != "" {
		return
	}
	var names []string
	for _, part := range strings.FieldsFunc(o.Flags, func(r rune) bool { return r == ' ' || r == ',' }) {
		switch {
		case strings.HasPrefix(part, "<"):
			o.required = true
			o.variadic = strings.HasSuffix(part, "...>")
		case strings.HasPrefix(part, "["):
			o.optional = true
			o.variadic = strings.HasSuffix(part, "...]")
		case strings.HasPrefix(part, "-"):
			names = append(names, part)
		}
	}
	switch len(names) {
	case 0:
		panic("cmdline: option without a flag: " + o.Flags)
	case 1:
		o.long = names[0]
	default:
		o.short, o.long = names[0], names[1]
	}
	o.key = strings.TrimLeft(o.long, "-")
}

// is reports whether flag ("-d", "--debug") names the option.
func (o *Option) is(flag string) bool { return flag != "" && (flag == o.short || flag == o.long) }

// takesValue reports an option with a value.
func (o *Option) takesValue() bool { return o.required || o.optional }

// Arg is a positional argument of a command: "<name>", "[path]",
// "[args...]".
type Arg struct {
	Name string // as written in the usage, with its brackets
	Desc string
}

func (a Arg) required() bool { return strings.HasPrefix(a.Name, "<") }
func (a Arg) variadic() bool { return strings.Contains(a.Name, "...") }
func (a Arg) bare() string {
	return strings.TrimSuffix(strings.Trim(a.Name, "<>[]"), "...")
}

// Command is a command with its options, arguments and subcommands.
type Command struct {
	// Name is the command's own name ("sxh", "mcp", "add").
	Name    string
	Aliases []string
	// Summary is the line in the parent's command list; Desc the text
	// of the command's own help (Summary when empty).
	Summary string
	Desc    string
	// Usage replaces the generated usage after the command path
	// ("[target] [options]").
	Usage    string
	Args     []Arg
	Options  []*Option
	Commands []*Command
	Hidden   bool
	// Text is a hand-written help page printed instead of the generated
	// one (Claude Code's attach, logs, stop, rm and respawn).
	Text string
	// After is printed after the generated help, behind an empty line.
	After string
	// AnyArgs accepts any number of operands (the prompt of the root
	// command).
	AnyArgs bool
	// StrictArgs makes more operands than Args an error ("too many
	// arguments"), as commander's allowExcessArguments(false); without
	// it the extra operands are left in Parsed.Args, as Claude Code's
	// commands mostly have it.
	StrictArgs bool
	// Raw commands take their arguments unparsed (Parsed.Args holds
	// everything after the name, options and --help included): the
	// sxh-only commands that parse with the standard flag package.
	Raw bool
	// OptionsTerm lists the command as "name [options]" in its parent's
	// help although it shows no option, as commander does for a command
	// whose options are all hidden (Claude Code's plugin details).
	OptionsTerm bool
	// HelpCommand lists `help [command]` among the subcommands, as
	// commander does for a command that has subcommands.
	HelpCommand bool
	// Run executes the command; the caller of Parse calls it.
	Run func(p *Parsed) int

	parent *Command
}

// Parsed is the result of parsing a command line.
type Parsed struct {
	// Command is the command selected (the root, or a subcommand).
	Command *Command
	// Parent holds the options given before the subcommand's name.
	Parent *Parsed
	// Args are the operands.
	Args []string
	// Help is set when -h or --help was given: the caller prints
	// Command.Help.
	Help bool

	values map[string][]string
	set    map[string]bool
	order  []string
	uses   []Use
}

// Use is one option as it was written on the command line: its key and
// its tokens (`--model sonnet`, `--model=sonnet`, `-d api`,
// `--allowedTools Read Write`).
type Use struct {
	Key    string
	Tokens []string
}

// Uses lists the options given, each time one was given, in
// command-line order and as written.
func (p *Parsed) Uses() []Use {
	if p == nil {
		return nil
	}
	return p.uses
}

// Has reports whether the option was given.
func (p *Parsed) Has(key string) bool { return p != nil && p.set[key] }

// String is the option's value, the last one given ("" for a flag or
// an optional value left out).
func (p *Parsed) String(key string) string {
	if p == nil || len(p.values[key]) == 0 {
		return ""
	}
	v := p.values[key]
	return v[len(v)-1]
}

// Strings are all the values of a variadic or repeated option.
func (p *Parsed) Strings(key string) []string {
	if p == nil {
		return nil
	}
	return p.values[key]
}

// Given lists the keys of the options given, in command-line order.
func (p *Parsed) Given() []string {
	if p == nil {
		return nil
	}
	return p.order
}

// Error is a command-line error in commander's wording; Error() is the
// full text to print (it starts with "error: ").
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errorf(format string, args ...any) *Error {
	return &Error{Msg: "error: " + fmt.Sprintf(format, args...)}
}

// find returns the subcommand called name.
func (c *Command) find(name string) *Command {
	for _, sub := range c.Commands {
		if sub.Name == name {
			return sub
		}
		for _, a := range sub.Aliases {
			if a == name {
				return sub
			}
		}
	}
	return nil
}

// Find returns the subcommand called name (or alias), nil when absent.
func (c *Command) Find(name string) *Command { return c.find(name) }

func (c *Command) option(flag string) *Option {
	for _, o := range c.Options {
		o.init()
		if o.is(flag) {
			return o
		}
	}
	return nil
}

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" }

// maybeOption is commander's test for an argument that looks like an
// option.
func maybeOption(arg string) bool { return len(arg) > 1 && arg[0] == '-' }

// Parse parses args (without the program name) against the command.
func (c *Command) Parse(args []string) (*Parsed, error) {
	c.Link()
	return c.parse(args, nil)
}

// Link records each subcommand's parent, which Path and Help need. Parse
// calls it; call it yourself to print help without parsing.
func (c *Command) Link() {
	for _, sub := range c.Commands {
		sub.parent = c
		sub.Link()
	}
}

func (c *Command) parse(args []string, parent *Parsed) (*Parsed, error) {
	p := &Parsed{Command: c, Parent: parent, values: map[string][]string{}, set: map[string]bool{}}
	if c.Raw {
		p.Args = args
		return p, nil
	}
	// tok are the tokens of the option being read; more marks a further
	// value of a variadic option.
	var (
		tok  []string
		more bool
	)
	emit := func(o *Option, value string, has bool) error {
		if n := len(p.uses); more && n > 0 && p.uses[n-1].Key == o.key {
			p.uses[n-1].Tokens = append(p.uses[n-1].Tokens, tok...)
		} else {
			p.uses = append(p.uses, Use{Key: o.key, Tokens: tok})
		}
		if has {
			if len(o.Choices) > 0 && !contains(o.Choices, value) && !contains(o.Accept, value) {
				return errorf("option '%s' argument '%s' is invalid. Allowed choices are %s.", o.Flags, value, strings.Join(o.Choices, ", "))
			}
			if o.Check != nil {
				if err := o.Check(value); err != nil {
					return errorf("option '%s' argument '%s' is invalid. %s", o.Flags, value, err.Error())
				}
			}
		}
		if !p.set[o.key] {
			p.order = append(p.order, o.key)
		}
		p.set[o.key] = true
		switch {
		case !has:
		case o.variadic, o.Repeat:
			p.values[o.key] = append(p.values[o.key], value)
		default:
			p.values[o.key] = []string{value}
		}
		return nil
	}
	var (
		unknown  string  // the first unknown option
		variadic *Option // the variadic option still taking values
	)
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			// As commander: what follows is operands, and the first one
			// still selects a subcommand (`claude -- doctor` runs doctor),
			// which then takes the rest as operands only.
			if len(p.Args) == 0 && unknown == "" && !p.Help && len(args) > 0 {
				if sub := c.find(args[0]); sub != nil {
					rest := args[1:]
					if !sub.Raw {
						rest = append([]string{"--"}, rest...)
					}
					return sub.parse(rest, p)
				}
			}
			p.Args = append(p.Args, args...)
			break
		}
		tok, more = []string{arg}, false
		if variadic != nil && !maybeOption(arg) {
			more = true
			if err := emit(variadic, arg, true); err != nil {
				return nil, err
			}
			continue
		}
		variadic = nil
		if maybeOption(arg) {
			if isHelp(arg) {
				p.Help = true
				continue
			}
			if o := c.option(arg); o != nil {
				switch {
				case o.EqOnly:
					if err := emit(o, "", false); err != nil {
						return nil, err
					}
				case o.required:
					if len(args) == 0 {
						return nil, errorf("option '%s' argument missing", o.Flags)
					}
					value := args[0]
					args = args[1:]
					tok = []string{arg, value}
					if err := emit(o, value, true); err != nil {
						return nil, err
					}
				case o.optional:
					if len(args) > 0 && !maybeOption(args[0]) {
						tok = []string{arg, args[0]}
						if err := emit(o, args[0], true); err != nil {
							return nil, err
						}
						args = args[1:]
					} else if err := emit(o, "", false); err != nil {
						return nil, err
					}
				default:
					if err := emit(o, "", false); err != nil {
						return nil, err
					}
				}
				if o.Immediate {
					return p, nil
				}
				if o.variadic {
					variadic = o
				}
				continue
			}
		}
		// -abc: several short flags, or a short option with its value.
		if len(arg) > 2 && arg[0] == '-' && arg[1] != '-' {
			if o := c.option(arg[:2]); o != nil {
				if o.required {
					if err := emit(o, arg[2:], true); err != nil {
						return nil, err
					}
				} else {
					tok = []string{arg[:2]}
					if err := emit(o, "", false); err != nil {
						return nil, err
					}
					args = append([]string{"-" + arg[2:]}, args...)
				}
				continue
			}
		}
		// --flag=value
		if strings.HasPrefix(arg, "--") {
			if i := strings.IndexByte(arg, '='); i > 2 {
				if o := c.option(arg[:i]); o != nil && (o.takesValue() || o.EqOnly) {
					if o.EqOnly && len(o.Accept) > 0 && !contains(o.Accept, arg[i+1:]) {
						if unknown == "" {
							unknown = arg
						}
						continue
					}
					if err := emit(o, arg[i+1:], true); err != nil {
						return nil, err
					}
					continue
				}
			}
		}
		if maybeOption(arg) {
			if unknown == "" {
				unknown = arg
			}
			continue
		}
		// An operand: a subcommand when it is the first one and nothing
		// unknown came before it.
		if len(p.Args) == 0 && unknown == "" && !p.Help {
			if sub := c.find(arg); sub != nil {
				return sub.parse(args, p)
			}
			if c.HelpCommand && arg == "help" {
				// `sxh mcp help add` prints the help of add.
				target := c
				if len(args) > 0 {
					if sub := c.find(args[0]); sub != nil {
						target = sub
					}
				}
				return &Parsed{Command: target, Parent: p, Help: true, values: map[string][]string{}, set: map[string]bool{}}, nil
			}
		}
		p.Args = append(p.Args, arg)
	}
	if p.Help {
		return p, nil
	}
	for _, o := range c.Options {
		if o.Required && !p.set[o.Key()] {
			return nil, errorf("required option '%s' not specified", o.Flags)
		}
	}
	if unknown != "" {
		return nil, c.unknownOption(unknown)
	}
	if len(c.Commands) > 0 && !c.AnyArgs && len(c.Args) == 0 && len(p.Args) > 0 {
		return nil, c.unknownCommand(p.Args[0])
	}
	if err := c.checkArgs(p.Args); err != nil {
		return nil, err
	}
	return p, nil
}

func (c *Command) checkArgs(got []string) error {
	if c.AnyArgs {
		return nil
	}
	for i, a := range c.Args {
		if a.required() && i >= len(got) {
			return errorf("missing required argument '%s'", a.bare())
		}
	}
	if n := len(c.Args); c.StrictArgs && len(got) > n && (n == 0 || !c.Args[n-1].variadic()) {
		s := "s"
		if n == 1 {
			s = ""
		}
		for_ := ""
		if c.parent != nil {
			for_ = " for '" + c.Name + "'"
		}
		return errorf("too many arguments%s. Expected %d argument%s but got %d.", for_, n, s, len(got))
	}
	return nil
}

func (c *Command) unknownOption(flag string) error {
	suggestion := ""
	if strings.HasPrefix(flag, "--") {
		var candidates []string
		for _, o := range c.Options {
			o.init()
			if !o.Hidden && strings.HasPrefix(o.long, "--") {
				candidates = append(candidates, o.long)
			}
		}
		candidates = append(candidates, "--help")
		suggestion = suggestSimilar(flag, candidates)
	}
	return errorf("unknown option '%s'%s", flag, suggestion)
}

func (c *Command) unknownCommand(name string) error {
	var candidates []string
	for _, sub := range c.Commands {
		if sub.Hidden {
			continue
		}
		candidates = append(candidates, sub.Name)
		candidates = append(candidates, sub.Aliases...)
	}
	if c.HelpCommand {
		candidates = append(candidates, "help")
	}
	return errorf("unknown command '%s'%s", name, suggestSimilar(name, candidates))
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// suggestSimilar is commander's suggestion line for a mistyped option or
// command ("" when nothing is close).
func suggestSimilar(word string, candidates []string) string {
	options := strings.HasPrefix(word, "--")
	if options {
		word = word[2:]
	}
	const maxDistance = 3
	best := maxDistance
	var similar []string
	seen := map[string]bool{}
	for _, cand := range candidates {
		if options {
			cand = strings.TrimPrefix(cand, "--")
		}
		if seen[cand] || len(cand) <= 1 {
			continue
		}
		seen[cand] = true
		d := editDistance(word, cand)
		length := max(len(word), len(cand))
		if float64(length-d)/float64(length) > 0.4 {
			if d < best {
				best, similar = d, []string{cand}
			} else if d == best {
				similar = append(similar, cand)
			}
		}
	}
	sort.Strings(similar)
	if options {
		for i := range similar {
			similar[i] = "--" + similar[i]
		}
	}
	switch len(similar) {
	case 0:
		return ""
	case 1:
		return "\n(Did you mean " + similar[0] + "?)"
	}
	return "\n(Did you mean one of " + strings.Join(similar, ", ") + "?)"
}

// editDistance is the optimal string alignment distance (insertions,
// deletions, substitutions and transpositions of two neighbours).
func editDistance(a, b string) int {
	if d := len(a) - len(b); d > 3 || d < -3 {
		return max(len(a), len(b))
	}
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := 0; j <= len(b); j++ {
		d[0][j] = j
	}
	for j := 1; j <= len(b); j++ {
		for i := 1; i <= len(a); i++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// WithParent is p with the options given before its command's name
// added (those of the parent commands; p's own win): `sxh -c agents`
// reads -c with the options of agents.
func (p *Parsed) WithParent() *Parsed {
	if p == nil || p.Parent == nil {
		return p
	}
	base := p.Parent.WithParent()
	out := &Parsed{Command: p.Command, Parent: p.Parent, Args: p.Args, Help: p.Help,
		values: map[string][]string{}, set: map[string]bool{}}
	for _, src := range []*Parsed{base, p} {
		for _, k := range src.order {
			if !out.set[k] {
				out.order = append(out.order, k)
			}
			out.set[k] = true
			if v, ok := src.values[k]; ok {
				out.values[k] = v
			}
		}
	}
	return out
}

// NearCommand is the subcommand of c one edit away from word, ignoring
// case ("" when none or when word is a command itself). Claude Code
// refuses such a word as a mistyped command instead of sending it as a
// prompt.
func (c *Command) NearCommand(word string) string {
	w := strings.ToLower(word)
	if w == "" || strings.ContainsAny(w, " \t\n") {
		return ""
	}
	best := ""
	for _, sub := range c.Commands {
		if sub.Hidden {
			continue
		}
		for _, n := range append([]string{sub.Name}, sub.Aliases...) {
			if n == w {
				return ""
			}
		}
		if best == "" && editDistance(w, sub.Name) <= 1 {
			best = sub.Name
		}
	}
	return best
}
