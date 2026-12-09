// Package diffview draws /diff: Claude Code's side diff panel (dock.go).
package diffview

import (
	"strconv"
	"strings"
)

// File is one changed file.
type File struct {
	Path      string
	Added     int
	Removed   int
	Binary    bool
	Untracked bool
	Truncated bool
	Status    string // turn sources: added|modified|deleted|unknown
	Note      string // e.g. "not restorable", "diff unavailable: …"
	Diff      string // unified diff, "" until loaded
	Loaded    bool
	Err       string
}

// hunkStarts parses "@@ -a,b +c,d @@".
func hunkStarts(h string) (int, int) {
	var o, n int
	f := strings.Fields(h)
	for _, p := range f {
		switch {
		case strings.HasPrefix(p, "-") && o == 0:
			o, _ = strconv.Atoi(strings.SplitN(p[1:], ",", 2)[0])
		case strings.HasPrefix(p, "+") && n == 0:
			n, _ = strconv.Atoi(strings.SplitN(p[1:], ",", 2)[0])
		}
	}
	return o, n
}
