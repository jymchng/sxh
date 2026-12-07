package mcpcli

import (
	"fmt"
	"sort"
	"strings"
)

// The parser follows the rules of commander.js, which Claude Code's
// command line uses, so that "sxh mcp ..." accepts and refuses the same
// argument lists as "claude mcp ...":
//
//   - options may come before, between or after the positional arguments;
//     "--" ends them;
//   - "--name=value", "--name value", "-svalue" and "-s value" all work; a
//     required option argument is taken even when it starts with "-";
//   - a variadic option ("-e, --env <env...>") also takes the arguments
//     that follow it, up to the next one that starts with "-";
//   - an unknown option is "error: unknown option '<arg>'", possibly with
//     "(Did you mean --x?)"; a missing positional argument is "error:
//     missing required argument '<name>'"; extra positional arguments are
//     accepted.

// opt is one option of a command.
type opt struct {
	short, long string // "-s", "--scope"
	arg         string // "<scope>" (empty: a flag)
	variadic    bool
}

// flags renders the option as commander's errors name it.
func (o opt) flags() string {
	var parts []string
	if o.short != "" {
		parts = append(parts, o.short)
	}
	parts = append(parts, o.long)
	s := strings.Join(parts, ", ")
	if o.arg != "" {
		s += " " + o.arg
	}
	return s
}

// key is the option's name without dashes ("scope").
func (o opt) key() string { return strings.TrimPrefix(o.long, "--") }

// command is the grammar of one subcommand.
type command struct {
	name string
	// args are the positional arguments: "<name>" required, "[args...]"
	// optional and variadic.
	args []string
	opts []opt
	help string
}

// parsed is the result of parsing a command line.
type parsed struct {
	args   []string
	values map[string][]string
	set    map[string]bool
	help   bool
}

func (p parsed) value(key string) string {
	v := p.values[key]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

// cliError is an error commander reports ("error: ..."), exit status 1.
type cliError struct{ msg string }

func (e cliError) Error() string { return e.msg }

var helpOpt = opt{short: "-h", long: "--help"}

func (c *command) find(arg string) (opt, bool) {
	for _, o := range append(c.opts, helpOpt) {
		if arg == o.long || (o.short != "" && arg == o.short) {
			return o, true
		}
	}
	return opt{}, false
}

// suggestOption is commander's "(Did you mean --x?)" for an unknown long
// option.
func (c *command) suggestOption(arg string) string {
	if !strings.HasPrefix(arg, "--") {
		return ""
	}
	name, _, _ := strings.Cut(arg, "=")
	var names []string
	for _, o := range append(c.opts, helpOpt) {
		names = append(names, o.long)
	}
	return suggest(name, names)
}

func (c *command) parse(argv []string) (parsed, error) {
	p := parsed{values: map[string][]string{}, set: map[string]bool{}}
	var unknown string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			p.args = append(p.args, argv[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			p.args = append(p.args, a)
			continue
		}
		name, inline, hasInline := a, "", false
		if strings.HasPrefix(a, "--") {
			name, inline, hasInline = strings.Cut(a, "=")
		} else if len(a) > 2 {
			name, inline, hasInline = a[:2], a[2:], true
		}
		o, ok := c.find(name)
		if !ok {
			if unknown == "" {
				unknown = a
			}
			continue
		}
		if o.long == "--help" {
			p.help = true
			continue
		}
		if o.arg == "" {
			if hasInline && strings.HasPrefix(a, "--") {
				return p, cliError{fmt.Sprintf("error: option '%s' argument '%s' is invalid.", o.flags(), inline)}
			}
			if hasInline {
				// Combined short flags ("-dv"): commander expands them.
				p.set[o.key()] = true
				rest := "-" + inline
				argv = append(argv[:i+1], append([]string{rest}, argv[i+1:]...)...)
				continue
			}
			p.set[o.key()] = true
			continue
		}
		var val string
		switch {
		case hasInline:
			val = inline
		case i+1 < len(argv):
			i++
			val = argv[i]
		default:
			return p, cliError{fmt.Sprintf("error: option '%s' argument missing", o.flags())}
		}
		p.set[o.key()] = true
		p.values[o.key()] = append(p.values[o.key()], val)
		if o.variadic {
			for i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
				i++
				p.values[o.key()] = append(p.values[o.key()], argv[i])
			}
		}
	}
	if p.help {
		return p, nil
	}
	if unknown != "" {
		return p, cliError{fmt.Sprintf("error: unknown option '%s'%s", unknown, c.suggestOption(unknown))}
	}
	for i, a := range c.args {
		if strings.HasPrefix(a, "<") && i >= len(p.args) {
			return p, cliError{fmt.Sprintf("error: missing required argument '%s'", strings.Trim(a, "<>"))}
		}
	}
	return p, nil
}

// suggest is commander's suggestSimilar: "\n(Did you mean x?)" or
// "\n(Did you mean one of x, y?)", or "".
func suggest(word string, candidates []string) string {
	options := strings.HasPrefix(word, "--")
	if options {
		word = word[2:]
	}
	seen := map[string]bool{}
	var similar []string
	best := 3
	for _, c := range candidates {
		if options {
			c = strings.TrimPrefix(c, "--")
		}
		if seen[c] || len(c) <= 1 {
			continue
		}
		seen[c] = true
		d := editDistance(word, c)
		length := max(len(word), len(c))
		if float64(length-d)/float64(length) <= 0.4 {
			continue
		}
		switch {
		case d < best:
			best, similar = d, []string{c}
		case d == best:
			similar = append(similar, c)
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

// editDistance is the optimal string alignment distance.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := 0; j <= len(rb); j++ {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

// closestName is Claude Code's "Did you mean" for a server name: the
// first name (sorted) at the smallest distance up to max, else "".
func closestName(word string, names []string, max int) string {
	best, dist := "", max+1
	for _, n := range names {
		if l := len([]rune(n)) - len([]rune(word)); l > max || -l > max {
			continue
		}
		if d := editDistance(word, n); d < dist {
			best, dist = n, d
		}
	}
	return best
}
