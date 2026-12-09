package automodesetup

import (
	"sort"
	"strings"
)

const (
	listCap    = 20  // entries of a list in the recon block
	maxNameLen = 256 // a longer name is dropped, not shown
)

type count struct {
	name string
	n    int
}

// topCounts counts names and returns the most frequent, ties by name.
func topCounts(names []string, limit int) []count {
	seen := map[string]int{}
	for _, s := range names {
		if len(s) <= maxNameLen {
			seen[s]++
		}
	}
	out := make([]count, 0, len(seen))
	for s, n := range seen {
		out = append(out, count{s, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].n != out[j].n {
			return out[i].n > out[j].n
		}
		return out[i].name < out[j].name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// uniqueSorted returns the distinct names, sorted, at most limit.
func uniqueSorted(names []string, limit int) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range names {
		if len(s) <= maxNameLen && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func countLines(cs []count, name func(string) string) string {
	lines := make([]string, len(cs))
	for i, c := range cs {
		lines[i] = "- " + name(c.name) + " (" + itoa(c.n) + "×)"
	}
	return strings.Join(lines, "\n")
}

func same(s string) string { return s }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// plural picks the singular or plural word for n.
func plural(n int, one string, many ...string) string {
	if n == 1 {
		return one
	}
	if len(many) > 0 {
		return many[0]
	}
	return one + "s"
}

// section renders one "### title" block of the recon.
func section(title, body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		body = "_nothing found_"
	}
	return "### " + title + "\n\n" + body + "\n"
}
