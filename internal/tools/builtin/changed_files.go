package builtin

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Files changed on disk: Claude Code's changed_files attachment
// (edited_text_file), live in 2.1.346 (capture cc-2.1.346/changed-files,
// code 2.1.337 Qei and qgd). Before every model call, a file of the read
// state whose entry is watched (what Write, Edit or `cat` left; not a
// Read) and whose modification time is past the entry is read again; if
// its text differs, the model is told, in the system message after the
// last message, with the new side of a diff, and the entry becomes a Read
// of the new text. D346-11: an "@file#L" mention keeps a watched entry
// (KeepWatchedRead), so the note still comes after the user changed the
// file.

const (
	// changedSnippetContext is the unchanged lines kept around a change
	// (Claude Code's structuredPatch context 8).
	changedSnippetContext = 8
	// changedSnippetMax bounds the snippet (Claude Code's 8192
	// characters, UTF-16 code units).
	changedSnippetMax = 8192
)

// Claude Code 2.1.346's texts of the note, word for word.
const (
	changedNoteHead     = " changed on disk since you last read it. That's usually deliberate, so take it as the current state rather than reverting it; if the change looks wrong, say so rather than undoing it yourself — otherwise no need to call it out."
	changedNoteChanges  = " Here are the relevant changes (shown with line numbers):\n"
	changedNoteNotShown = " The changes are not shown here; use Read if you need the current content."
	changedNoteEscaped  = " is not shown exactly as it is on disk. Each closing system-reminder tag in it starts with `<` on disk and is shown above with `&lt;` instead, so that it cannot end the reminder around the text."
)

// ChangedFileNotes returns the notes of the session's watched files that
// changed on disk since the session last saw them, the most recently
// used first, and records each as read again. allowed reports whether
// the session may Read a path (Claude Code checks Read's input first: a
// denied file is not reported); nil allows every path.
func ChangedFileNotes(sessionID string, allowed func(path string) bool) []string {
	if sessionID == "" {
		return nil
	}
	type cand struct {
		path string
		r    fileRead
	}
	var cands []cand
	withSessionFiles(sessionID, func(s *sessionFiles) {
		for el := s.order.Front(); el != nil; el = el.Next() {
			p := el.Value.(string)
			if r := s.reads[p]; r.watched() {
				cands = append(cands, cand{p, r})
			}
		}
	})
	var notes []string
	for _, c := range cands {
		if n := changedFileNote(sessionID, c.path, c.r, allowed); n != "" {
			notes = append(notes, n)
		}
	}
	return notes
}

// changedFileNote checks one watched entry; "" when nothing is to be
// said.
func changedFileNote(sessionID, path string, was fileRead, allowed func(string) bool) string {
	// replace sets the entry when it is still the one checked.
	replace := func(r fileRead, drop bool) {
		withSessionFiles(sessionID, func(s *sessionFiles) {
			cur, ok := s.reads[path]
			if !ok || cur != was {
				return
			}
			if drop {
				s.order.Remove(s.byKey[path])
				delete(s.byKey, path)
				delete(s.reads, path)
				return
			}
			s.reads[path] = r
		})
	}
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			replace(fileRead{}, true)
		}
		return ""
	}
	m := mtimeMillis(st.ModTime())
	if !st.Mode().IsRegular() || m <= was.mtime || st.Size() > readMaxSizeBytes {
		return ""
	}
	if allowed != nil && !allowed(path) {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if was.sameText(data) {
		// Touched, same text: the entry takes the new time.
		r := was
		r.mtime = m
		replace(r, false)
		return ""
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "" // not text: Read would not show it as text
	}
	now := normText(data)
	if len(now)/4 > readMaxTokens {
		return "" // Read would cut it at the token cap
	}
	r := newFileRead(now, m)
	r.fromRead = true
	replace(r, false)
	head := "Note: " + path + changedNoteHead
	if was.text == "" && was.size > 0 {
		return head + changedNoteNotShown
	}
	snip := changedSnippet(was.text, now)
	if snip == "" {
		return ""
	}
	shown := strings.ReplaceAll(snip, "</system-reminder", "&lt;/system-reminder")
	out := head + changedNoteChanges + shown
	if shown != snip {
		out += "\nNote: " + path + changedNoteEscaped
	}
	return out
}

// changedSnippet is Claude Code's qgd: the hunks of a line diff of old
// and now with changedSnippetContext lines of context, each the new
// side's lines (context and added) numbered from its first line as Read
// numbers them, joined by "\n...\n", cut at changedSnippetMax.
func changedSnippet(old, now string) string {
	a, b := snippetLines(old), snippetLines(now)
	ops := lineOps(a, b)
	var hunks []string
	ctx := changedSnippetContext
	for i := 0; i < len(ops); {
		for i < len(ops) && ops[i].kind == ' ' {
			i++
		}
		if i >= len(ops) {
			break
		}
		start := max(i-ctx, 0)
		end, last := i, i
		for end < len(ops) {
			if ops[end].kind != ' ' {
				last = end
			} else if end-last > 2*ctx {
				break
			}
			end++
		}
		stop := min(last+ctx+1, len(ops))
		line := 1
		for _, op := range ops[:start] {
			if op.kind != '-' {
				line++
			}
		}
		var kept []string
		for _, op := range ops[start:stop] {
			if op.kind != '-' {
				kept = append(kept, strings.TrimSuffix(op.line, noEOL))
			}
		}
		if len(kept) > 0 {
			hunks = append(hunks, numberLines(strings.Join(kept, "\n"), line))
		} else {
			hunks = append(hunks, "")
		}
		i = stop
	}
	g := strings.Join(hunks, "\n...\n")
	u := utf16.Encode([]rune(g))
	if len(u) <= changedSnippetMax {
		return g
	}
	// JavaScript's lastIndexOf("\n", 8192), in UTF-16 code units.
	cut := -1
	for k := min(changedSnippetMax, len(u)-1); k >= 0; k-- {
		if u[k] == '\n' {
			cut = k
			break
		}
	}
	keep := u[:changedSnippetMax]
	if cut > 0 {
		keep = u[:cut]
	}
	rest := 0
	for _, c := range u[min(len(keep)+1, len(u)):] {
		if c == '\n' {
			rest++
		}
	}
	return string(utf16.Decode(keep)) + "\n\n... [" + strconv.Itoa(rest+1) + " lines truncated] ..."
}

// noEOL marks a last line without a line end, so that a text that only
// gains or loses its final newline still differs (jsdiff's "\ No
// newline at end of file").
const noEOL = "\x00"

func snippetLines(s string) []string {
	if s == "" {
		return nil
	}
	nl := strings.HasSuffix(s, "\n")
	if nl {
		s = s[:len(s)-1]
	}
	l := strings.Split(s, "\n")
	if !nl {
		l[len(l)-1] += noEOL
	}
	return l
}

type lineOp struct {
	kind byte // ' ', '-', '+'
	line string
}

// lineOps is a line edit script of a to b: the common prefix and
// suffix, and a longest common subsequence of the middle (Myers),
// degraded to "delete all, insert all" past snippetMaxEdits.
func lineOps(a, b []string) []lineOp {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ops := make([]lineOp, 0, len(a)+len(b))
	for _, l := range a[:pre] {
		ops = append(ops, lineOp{' ', l})
	}
	ops = append(ops, myersOps(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	for _, l := range a[len(a)-suf:] {
		ops = append(ops, lineOp{' ', l})
	}
	return ops
}

// snippetMaxEdits bounds the edit distance lineOps searches.
const snippetMaxEdits = 2000

func myersOps(a, b []string) []lineOp {
	n, m := len(a), len(b)
	all := func() []lineOp {
		ops := make([]lineOp, 0, n+m)
		for _, l := range a {
			ops = append(ops, lineOp{'-', l})
		}
		for _, l := range b {
			ops = append(ops, lineOp{'+', l})
		}
		return ops
	}
	if n == 0 || m == 0 {
		return all()
	}
	maxD := min(n+m, snippetMaxEdits)
	off := maxD + 1
	v := make([]int, 2*maxD+3)
	var trace [][]int
	found := -1
	for d := 0; d <= maxD; d++ {
		trace = append(trace, append([]int(nil), v[off-d-1:off+d+2]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				found = d
				break
			}
		}
		if found >= 0 {
			break
		}
	}
	if found < 0 {
		return all()
	}
	rev := make([]lineOp, 0, n+m)
	x, y := n, m
	for d := found; d >= 0; d-- {
		win := trace[d]
		at := func(k int) int { return win[k+d+1] }
		k := x - y
		prevK := k - 1
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			prevK = k + 1
		}
		prevX := at(prevK)
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, lineOp{' ', a[x]})
		}
		if d > 0 {
			if x == prevX {
				y--
				rev = append(rev, lineOp{'+', b[y]})
			} else {
				x--
				rev = append(rev, lineOp{'-', a[x]})
			}
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// KeepWatchedRead is called before an "@file#L" mention reads part of
// the file at path (symlink-free, absolute); the function it returns,
// called after the read, puts back the session's entry when it was a
// watched one. Claude Code 2.1.346 (D346-11, capture
// cc-2.1.346/changed-files): after Claude wrote a file and the user
// changed it, a mention of some of its lines no longer hides the change,
// so the model is told before it writes the file again (2.1.341 sent no
// note, and Claude's next Write undid the user's edit).
func KeepWatchedRead(sessionID, path string) func() {
	was, ok := lastRead(sessionID, path)
	if !ok || !was.watched() {
		return func() {}
	}
	return func() {
		withSessionFiles(sessionID, func(s *sessionFiles) { s.set(path, was) })
	}
}
