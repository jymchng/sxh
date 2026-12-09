// Package commands is the slash-command registry (design §2.5). Each
// command lives in its own file (app/cmd_<name>.go for built-ins) and
// registers itself from init(). The registry is pure data: the composer
// menu, /help and did-you-mean all read it, and the app runs a command by
// calling Run with its Host.
//
// A command whose daemon capability is missing stays listed, dimmed, with
// the reason it cannot run (D11: honest unavailable states).
package commands

import (
	"sort"
	"strings"
	"sync"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Host is what a command may do. The app implements it; tests use a fake.
// Later features extend it (keep methods small and intent-shaped: the UI
// never mutates state directly, effects come back as daemon events).
type Host interface {
	// Session is the read-only mirror of the attached session.
	Session() *state.Session
	// Gate reports whether a daemon feature gate (daemonlink.Gate name) is open.
	Gate(name string) bool
	// Toast shows a transient footer message.
	Toast(text string)
	// Push opens a dialog on the dialog stack.
	Push(d dialogs.Dialog) tea.Cmd
	// Submit sends text as a user turn (queued when a turn is active).
	Submit(text string) tea.Cmd
	// Interrupt cancels the active turn.
	Interrupt() tea.Cmd
	// NewSession detaches and starts a fresh session in the same workspace.
	NewSession() tea.Cmd
	// Exit quits the TUI (the session keeps running in sxh-daemon).
	Exit() tea.Cmd
	// Commands lists the registry as the host sees it (with availability).
	Commands() []Entry
	// StatusLines returns the /status report rows (label, value).
	StatusLines() [][2]string
}

// Command is one slash command.
type Command struct {
	Name    string   // without the slash, lowercase
	Aliases []string // alternative names (also without the slash)
	ArgHint string   // e.g. "[name]"
	// Hint, when set, gives the argument hint from the host's state
	// (Claude Code's argumentHint getters, e.g. /effort's levels).
	Hint        func(h Host) string
	Description string
	// Describe, when set, gives the description from the host's state
	// (Claude Code's description getters, e.g. /fast's model).
	Describe func(h Host) string
	// Gate names the daemon feature gate the command needs ("" = none).
	Gate string
	// Requires explains the missing capability in the unavailable reason,
	// e.g. "coming soon". Defaults to "needs daemon <gate> support".
	Requires string
	// Planned marks a command registered ahead of its implementation:
	// listed dimmed with Requires as the reason, never runnable.
	Planned bool
	// Hidden commands run but are not listed.
	Hidden bool
	// Prompt marks a command that, in Claude Code, is a prompt command
	// (type "prompt": /init, /statusline, bundled skills): the "/" menu
	// lists those after the local commands, as Claude Code does.
	Prompt bool
	// Enabled, when set, is the command's state predicate (Claude Code's
	// isEnabled): while it reports false the command does not exist for
	// this client. It is not listed, and typing it is an unknown command.
	Enabled func(h Host) bool
	// Complete, when set, lists the completions of the argument being
	// typed (Claude Code's getArgumentCompletions): args are the complete
	// words before it and partial is the word at the caret ("" after a
	// space). The composer shows them above the prompt.
	Complete func(h Host, args []string, partial string) []Completion
	// Run executes the command; args is the text after the name, trimmed.
	Run func(h Host, args string) tea.Cmd
}

// Completion is one argument completion of a command.
type Completion struct {
	Value       string
	Description string
	// Final marks a value that completes the argument: accepting it adds
	// no space and Enter on it runs the command. A value that is not
	// final (a "key=" prefix) leaves the list open for more.
	Final bool
	// NoSpace keeps a non-final value from being followed by a space.
	NoSpace bool
}

// unsafeValue reports what Claude Code keeps out of completion values
// (control and format characters, line and paragraph separators).
func unsafeValue(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return true
		}
	}
	return false
}

// PrefixCompletions is Claude Code's hdi: the items whose value starts
// with partial, case ignored; nothing when every one that remains is
// final and is exactly what was typed.
func PrefixCompletions(items []Completion, partial string) []Completion {
	p := strings.ToLower(partial)
	var out []Completion
	done := true
	for _, it := range items {
		if !strings.HasPrefix(strings.ToLower(it.Value), p) || unsafeValue(it.Value) {
			continue
		}
		out = append(out, it)
		if !it.Final || it.Value != partial {
			done = false
		}
	}
	if done {
		return nil
	}
	return out
}

// FixedCompletions is Claude Code's _xt: a fixed list of values for the
// first argument only, each of them final.
func FixedCompletions(items []Completion, args []string, partial string) []Completion {
	if len(args) > 0 {
		return nil
	}
	final := make([]Completion, len(items))
	for i, it := range items {
		it.Final = true
		final[i] = it
	}
	return PrefixCompletions(final, partial)
}

// Values makes completions of plain values.
func Values(vals ...string) []Completion {
	out := make([]Completion, len(vals))
	for i, v := range vals {
		out[i] = Completion{Value: v}
	}
	return out
}

// Entry is a command plus its availability on the current daemon.
type Entry struct {
	*Command
	Unavailable string // non-empty: why it cannot run now
}

var (
	mu       sync.RWMutex
	registry = map[string]*Command{}
	aliases  = map[string]string{}
)

// Register adds a command. It panics on duplicate names or aliases so
// conflicts surface at startup in tests.
func Register(c *Command) {
	mu.Lock()
	defer mu.Unlock()
	name := strings.ToLower(c.Name)
	c.Name = name
	if _, dup := registry[name]; dup {
		panic("commands: duplicate command /" + name)
	}
	if _, dup := aliases[name]; dup {
		panic("commands: /" + name + " is already an alias")
	}
	registry[name] = c
	for _, a := range c.Aliases {
		a = strings.ToLower(a)
		if _, dup := registry[a]; dup {
			panic("commands: alias /" + a + " collides with a command")
		}
		if _, dup := aliases[a]; dup {
			panic("commands: duplicate alias /" + a)
		}
		aliases[a] = name
	}
}

// Lookup finds a command by name or alias.
func Lookup(name string) (*Command, bool) {
	mu.RLock()
	defer mu.RUnlock()
	name = strings.ToLower(strings.TrimPrefix(name, "/"))
	if c, ok := registry[name]; ok {
		return c, true
	}
	if n, ok := aliases[name]; ok {
		return registry[n], true
	}
	return nil, false
}

// All returns every registered command sorted by name.
func All() []*Command {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]*Command, 0, len(registry))
	for _, c := range registry {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Availability computes the unavailable reason for c given a gate check.
func Availability(c *Command, gate func(string) bool) string {
	gateClosed := c.Gate != "" && (gate == nil || !gate(c.Gate))
	req := c.Requires
	if req == "" && c.Gate != "" {
		req = "needs daemon " + c.Gate + " support"
	}
	if c.Planned {
		// A planned command is never runnable. Blame the daemon only when
		// it really lacks the feature; otherwise the gap is sxh's.
		switch {
		case c.Requires != "":
			return c.Requires
		case gateClosed:
			return req
		default:
			return "not yet in sxh"
		}
	}
	if c.Gate != "" && (gate == nil || !gate(c.Gate)) {
		return req
	}
	return ""
}

// Entries returns the visible commands with availability.
func Entries(gate func(string) bool) []Entry {
	var out []Entry
	for _, c := range All() {
		if c.Hidden {
			continue
		}
		out = append(out, Entry{Command: c, Unavailable: Availability(c, gate)})
	}
	return out
}

// Parse splits "/name args" into a lowercase name and trimmed args. ok is
// false when text is not a slash command (no leading slash, or "/ ").
func Parse(text string) (name, args string, ok bool) {
	if !strings.HasPrefix(text, "/") || len(text) < 2 {
		return "", "", false
	}
	body := text[1:]
	if body[0] == ' ' || body[0] == '/' {
		return "", "", false
	}
	name, args, _ = strings.Cut(body, " ")
	if i := strings.IndexAny(name, "\n\t"); i >= 0 {
		args = strings.TrimSpace(name[i:] + " " + args)
		name = name[:i]
	}
	return strings.ToLower(name), strings.TrimSpace(args), true
}

// Suggest returns the closest command name for a typo ("" if none): a
// unique prefix match first, then edit distance <= 2.
func Suggest(name string) string {
	name = strings.ToLower(strings.TrimPrefix(name, "/"))
	if name == "" {
		return ""
	}
	best, bestD := "", 3
	var prefix []string
	for _, c := range All() {
		if c.Hidden {
			continue
		}
		for _, n := range append([]string{c.Name}, c.Aliases...) {
			if strings.HasPrefix(n, name) {
				prefix = append(prefix, c.Name)
			}
			if d := distance(name, n); d < bestD {
				best, bestD = c.Name, d
			}
		}
	}
	if len(prefix) == 1 {
		return prefix[0]
	}
	return best
}

// distance is the Levenshtein distance (small strings only).
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}
