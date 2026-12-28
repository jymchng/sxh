package builtin

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"unicode/utf8"
)

// Edit hunks: what a client needs to draw an Edit call as a diff
// with real file line numbers and context (docs/protocol/turns.md,
// "Edit hunks"). A hunk is a line-aligned region of the file around one
// or more replacements, before and after the edit.

const (
	// editContextLines is the unchanged lines kept on each side of a
	// replacement.
	editContextLines = 3
	// maxEditHunkBytes bounds the hunks of one call; past it the hunks
	// are omitted and clients fall back to old_string / new_string.
	maxEditHunkBytes = 256 << 10
)

// editHunks computes the hunks of replacing old with nw in content (the
// first occurrence, or every one with all). It returns nil when old does
// not occur or the hunks would exceed maxEditHunkBytes.
func editHunks(content, old, nw string, all bool) []map[string]any {
	if old == "" {
		return nil
	}
	// Match offsets in the pre-image.
	var matches []int
	for from := 0; from <= len(content); {
		i := strings.Index(content[from:], old)
		if i < 0 {
			break
		}
		matches = append(matches, from+i)
		from += i + len(old)
		if !all {
			break
		}
	}
	if len(matches) == 0 {
		return nil
	}
	// Line starts of the pre-image.
	starts := []int{0}
	for i := 0; i < len(content); i++ {
		if content[i] == '\n' && i+1 < len(content) {
			starts = append(starts, i+1)
		}
	}
	lineOf := func(off int) int { // 0-based line holding byte off
		lo, hi := 0, len(starts)-1
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if starts[mid] <= off {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		return lo
	}
	type region struct {
		first, last int // 0-based lines, inclusive
		matches     []int
	}
	var regions []region
	for _, m := range matches {
		end := min(m+len(old)-1, len(content)-1)
		first := max(lineOf(m)-editContextLines, 0)
		last := min(lineOf(end)+editContextLines, len(starts)-1)
		if n := len(regions); n > 0 && first <= regions[n-1].last+1 {
			regions[n-1].last = max(regions[n-1].last, last)
			regions[n-1].matches = append(regions[n-1].matches, m)
			continue
		}
		regions = append(regions, region{first: first, last: last, matches: []int{m}})
	}
	var hunks []map[string]any
	total, shift := 0, 0
	for _, r := range regions {
		a := starts[r.first]
		b := len(content)
		if r.last+1 < len(starts) {
			b = starts[r.last+1]
		}
		oldText := content[a:b]
		var nb strings.Builder
		pos := a
		for _, m := range r.matches {
			nb.WriteString(content[pos:m])
			nb.WriteString(nw)
			pos = m + len(old)
		}
		if pos < b {
			nb.WriteString(content[pos:b])
		}
		newText := nb.String()
		total += len(oldText) + len(newText)
		if total > maxEditHunkBytes {
			return nil
		}
		oldLines, newLines := hunkLines(oldText), hunkLines(newText)
		hunks = append(hunks, map[string]any{
			"old_start": r.first + 1,
			"new_start": r.first + 1 + shift,
			"old_lines": oldLines,
			"new_lines": newLines,
		})
		shift += len(newLines) - len(oldLines)
	}
	return hunks
}

// hunkLines splits text into lines without their newline; a final newline
// does not start an extra line.
func hunkLines(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// editData is the "edit" value of an Edit result or preview.
func editData(path string, hunks []map[string]any, replacements int) map[string]any {
	return map[string]any{"path": path, "hunks": hunks, "replacements": replacements}
}

// Preview implements tools.Previewer: the hunks the call would produce,
// computed from the file as it is now. nil when the input does not apply.
func (t *editFile) Preview(_ context.Context, input json.RawMessage) map[string]any {
	var a struct {
		FilePath   string `json:"file_path"`
		Path       string `json:"path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if json.Unmarshal(input, &a) != nil {
		return nil
	}
	if a.FilePath != "" {
		a.Path = a.FilePath
	}
	if a.Path == "" || a.OldString == "" {
		return nil
	}
	// The file is read where it is, inside the working directories or
	// not: Claude Code shows the diff of an outside file in its prompt
	// too. The preview goes to the approver, never to the model.
	loc := t.ws.Locate(a.Path)
	if loc.Real == "" {
		return nil
	}
	data, err := t.ws.ReadFileAt(loc.Real, a.Path, 0)
	if err != nil {
		return nil
	}
	if actual := findActualString(string(data), a.OldString); actual != "" && actual != a.OldString {
		a.OldString, a.NewString = actual, adaptNewString(a.OldString, actual, a.NewString)
	}
	hunks := editHunks(string(data), a.OldString, a.NewString, a.ReplaceAll)
	if hunks == nil {
		return nil
	}
	n := 1
	if a.ReplaceAll {
		n = strings.Count(string(data), a.OldString)
	}
	return map[string]any{"edit": editData(a.Path, hunks, n)}
}

// Preview implements tools.Previewer for Write: when the call replaces
// an existing file with other text, the file's lines before and after
// as one hunk, so that the prompt shows the diff (Claude Code's
// "Overwrite file"). nil for a new file.
func (t *writeFile) Preview(_ context.Context, input json.RawMessage) map[string]any {
	a, err := decodeWrite(input)
	if err != nil || a.Path == "" {
		return nil
	}
	loc := t.ws.Locate(a.Path)
	if loc.Real == "" {
		return nil
	}
	if st, err := os.Stat(loc.Real); err != nil || st.IsDir() || st.Size() > maxEditHunkBytes {
		return nil
	}
	data, err := t.ws.ReadFileAt(loc.Real, a.Path, 0)
	if err != nil || len(data) == 0 || notTextKind(data) != "" {
		return nil
	}
	// The text without its byte-order mark, as Execute compares it.
	before, _ := decodeTextFile(data)
	if before == "" || !utf8.ValidString(before) || before == a.Content {
		return nil
	}
	hunks := editHunks(before, before, a.Content, false)
	if hunks == nil {
		return nil
	}
	return map[string]any{"edit": editData(a.Path, hunks, 1)}
}
