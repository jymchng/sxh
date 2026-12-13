package memory

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// What Claude Code 2.1.337 does to the memory files the model writes
// and reads with its file tools: the provenance stamp in a memory's
// frontmatter (stampNewMemoryContent), the size check of the MEMORY.md
// index after a write (ZHe) and the age sentence of an old memory (ZJt).

// AgeNotice is Claude Code's sentence for a memory last changed at
// mtime: "" until it is more than one day old.
func AgeNotice(mtime, now time.Time) string {
	days := int(now.Sub(mtime) / (24 * time.Hour))
	if days <= 1 {
		return ""
	}
	return fmt.Sprintf("This memory is %d days old. Memories are point-in-time observations, not live state — claims about code behavior or file:line citations may be outdated. Verify against current code before asserting as fact.", days)
}

// AgeReminder is the reminder Read puts before an old memory file's
// text ("" for a recent one).
func AgeReminder(mtime, now time.Time) string {
	n := AgeNotice(mtime, now)
	if n == "" {
		return ""
	}
	return "<system-reminder>" + n + "</system-reminder>\n"
}

// RecallHeader heads a recalled memory: the age sentence of an old one,
// then "Memory: <path>:".
func RecallHeader(path string, mtime, now time.Time) string {
	if n := AgeNotice(mtime, now); n != "" {
		return n + "\n\nMemory: " + path + ":"
	}
	return "Memory: " + path + ":"
}

// Index size check: a warning from 80% of a limit, a target of 70%.
const (
	indexWarnFraction   = 0.8
	indexTargetFraction = 0.7
	// indexByteCap is Claude Code's byte limit of the index (25,000).
	indexByteCap = 25000
)

// IndexSizeNotice is what the model is told after a write left a
// MEMORY.md index near or over its read limit (200 lines, 25,000
// bytes): "" below 80% of both. over reports a file past a limit.
func IndexSizeNotice(content string) (text string, over bool) {
	trimmed := strings.TrimSpace(content)
	lines := strings.Count(trimmed, "\n") + 1
	size := len(trimmed)
	byteFrac := float64(size) / indexByteCap
	lineFrac := float64(lines) / IndexMaxLines
	var sizeDesc, capDesc, targetDesc string
	frac := byteFrac
	if lineFrac > byteFrac {
		frac, over = lineFrac, lines > IndexMaxLines
		sizeDesc, capDesc = fmt.Sprintf("%d lines", lines), fmt.Sprintf("%d-line", IndexMaxLines)
		targetDesc = fmt.Sprintf("%d lines", int(float64(IndexMaxLines)*indexTargetFraction))
	} else {
		over = size > indexByteCap
		sizeDesc, capDesc = fileSize(int64(size)), fileSize(indexByteCap)
		targetDesc = fileSize(int64(float64(indexByteCap) * indexTargetFraction))
	}
	if frac < indexWarnFraction {
		return "", false
	}
	const tail = " to under %s now: keep one line per entry, move detail into topic files, and merge or drop stale entries."
	if over {
		return fmt.Sprintf("Error: this write left the memory index at %s at %s, over its %s read limit. The write succeeded, but everything past the limit is silently dropped each time the index is loaded — entries at the end are already invisible to readers. Rewrite it"+tail, IndexFile, sizeDesc, capDesc, targetDesc), true
	}
	return fmt.Sprintf("The memory index at %s is %s, approaching the %s read limit. Compact it"+tail, IndexFile, sizeDesc, capDesc, targetDesc), false
}

// fileSize is Claude Code's byte formatter: "1023 bytes", "24.4KB".
func fileSize(n int64) string {
	fixed := func(v float64) string { return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") }
	kb := float64(n) / 1024
	if kb < 1 {
		return fmt.Sprintf("%d bytes", n)
	}
	if kb < 1024 {
		return fixed(kb) + "KB"
	}
	return fixed(kb/1024) + "MB"
}

var (
	frontmatterRE = regexp.MustCompile(`\A---[ \t]*\n((?s:.*?)\n|)---[ \t]*(?:\n|\z)`)
	topKeyRE      = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*):(?:[ \t]+(.*))?$`)
	subKeyRE      = regexp.MustCompile(`^([ \t]+)([A-Za-z_][A-Za-z0-9_-]*):(?:[ \t]+(.*))?$`)
	modifiedRE    = regexp.MustCompile(`^(\s*)modified\s*:`)
	slugRE        = regexp.MustCompile(`^[a-z0-9_-]+$`)
	notSlugRE     = regexp.MustCompile(`[^a-z0-9]+`)
)

type field struct{ key, value string }

// Stamp returns the text of a memory file as Claude Code stores it:
// a file with frontmatter gets, in its metadata, node_type: memory,
// originSessionId (the session that first wrote it) and modified (now,
// ISO 8601 in UTC). A file already carrying an originSessionId only has
// its modified line updated. A file without frontmatter (the MEMORY.md
// index among them) and a frontmatter that cannot be rewritten
// faithfully are left as they are.
func Stamp(content, sessionID string, now time.Time) string {
	bom := strings.HasPrefix(content, "\ufeff")
	crlf := strings.Contains(content, "\r\n")
	text := strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n")
	out := stamp(text, sessionID, now.UTC().Format("2006-01-02T15:04:05.000Z"))
	if out == text {
		return content
	}
	if crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if bom {
		out = "\ufeff" + out
	}
	return out
}

func stamp(text, sessionID, modified string) string {
	m := frontmatterRE.FindStringSubmatchIndex(text)
	if m == nil {
		return text
	}
	head, body := text[m[2]:m[3]], text[m[1]:]
	top, meta, simple := parseFrontmatter(head)
	origin := ""
	for _, f := range meta {
		if f.key == "originSessionId" {
			origin = f.value
		}
	}
	if len(top) == 0 && len(meta) == 0 {
		return text
	}
	if simple && origin == "" {
		return rewriteFrontmatter(top, meta, sessionID, modified) + strings.TrimLeft(body, "\n")
	}
	// Only the date: replace the one modified line, or add one to the
	// metadata block.
	lines := strings.Split(strings.TrimSuffix(head, "\n"), "\n")
	var at []int
	for i, l := range lines {
		if modifiedRE.MatchString(l) {
			at = append(at, i)
		}
	}
	switch {
	case len(at) == 1:
		indent := modifiedRE.FindStringSubmatch(lines[at[0]])[1]
		lines[at[0]] = indent + "modified: " + modified
	case len(at) == 0:
		i, indent := metadataEnd(lines)
		if i < 0 {
			return text
		}
		lines = append(lines[:i], append([]string{indent + "modified: " + modified}, lines[i:]...)...)
	default:
		return text
	}
	return "---\n" + strings.Join(lines, "\n") + "\n---\n" + body
}

// parseFrontmatter reads the plain frontmatter Claude Code's memories
// carry: scalar keys, and a metadata block of scalar keys. simple is
// false for anything else (lists, nested blocks, multi-line scalars).
func parseFrontmatter(head string) (top, meta []field, simple bool) {
	simple = true
	inMeta := false
	for _, l := range strings.Split(strings.TrimSuffix(head, "\n"), "\n") {
		if t := strings.TrimSpace(l); t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if k := topKeyRE.FindStringSubmatch(l); k != nil {
			inMeta = false
			val := strings.TrimSpace(k[2])
			if k[1] == "metadata" {
				if val != "" {
					simple = false
				}
				inMeta = true
				continue
			}
			if val == "" || blockScalar(val) {
				simple = false
				continue
			}
			top = append(top, field{k[1], val})
			continue
		}
		if k := subKeyRE.FindStringSubmatch(l); k != nil && inMeta {
			val := strings.TrimSpace(k[3])
			if val == "" || blockScalar(val) {
				simple = false
				continue
			}
			meta = append(meta, field{k[2], val})
			continue
		}
		simple = false
	}
	return top, meta, simple
}

// blockScalar reports a value that continues on the following lines or
// refers elsewhere.
func blockScalar(v string) bool {
	return strings.ContainsAny(v[:1], "|>&*")
}

// rewriteFrontmatter is Claude Code's stamped frontmatter: name (as a
// slug), description, then metadata with node_type first, the file's own
// keys (top-level keys it does not know join them), originSessionId and
// modified.
func rewriteFrontmatter(top, meta []field, sessionID, modified string) string {
	var name, desc string
	hasDesc := false
	fields := []field{{"node_type", "memory"}}
	set := func(k, v string) {
		if k == "node_type" {
			return
		}
		for i := range fields {
			if fields[i].key == k {
				fields[i].value = v
				return
			}
		}
		fields = append(fields, field{k, v})
	}
	for _, f := range top {
		switch f.key {
		case "name":
			name = unquote(f.value)
		case "description":
			desc, hasDesc = f.value, true
		default:
			set(f.key, f.value)
		}
	}
	for _, f := range meta {
		set(f.key, f.value)
	}
	set("originSessionId", sessionID)
	set("modified", modified)
	if !slugRE.MatchString(name) {
		name = strings.Trim(notSlugRE.ReplaceAllString(strings.ToLower(name), "-"), "-")
	}
	if name == "" {
		name = `""`
	}
	var b strings.Builder
	b.WriteString("---\nname: " + name + "\n")
	if hasDesc {
		b.WriteString("description: " + desc + "\n")
	}
	b.WriteString("metadata:\n")
	for _, f := range fields {
		b.WriteString("  " + f.key + ": " + f.value + "\n")
	}
	b.WriteString("---\n\n")
	return b.String()
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// metadataEnd finds where a line joins the metadata block: the line
// index after its last key and the block's indentation (-1: no block).
func metadataEnd(lines []string) (int, string) {
	for i, l := range lines {
		if k := topKeyRE.FindStringSubmatch(l); k == nil || k[1] != "metadata" || strings.TrimSpace(k[2]) != "" {
			continue
		}
		end, indent := i+1, "  "
		for j := i + 1; j < len(lines); j++ {
			k := subKeyRE.FindStringSubmatch(lines[j])
			if k == nil {
				if strings.TrimSpace(lines[j]) == "" || strings.HasPrefix(lines[j], " ") || strings.HasPrefix(lines[j], "\t") {
					continue
				}
				break
			}
			if j == i+1 {
				indent = k[1]
			}
			if k[1] == indent {
				end = j + 1
			}
		}
		return end, indent
	}
	return -1, ""
}

// What Claude Code 2.1.346 tells the model, in a system message after
// the next prompt, when Auto-memory is switched in an open conversation
// whose system prompt holds the memory instructions (live,
// docs/cc-parity/captures/cc-2.1.346/auto-memory-toggle).
const (
	AutoMemoryOffNotice = "Auto-memory was turned off, so the instructions in your system prompt to save memories no longer apply. Saved memories are kept: if the user asks, look them up, edit them or delete them."
	AutoMemoryOnNotice  = "Auto-memory was turned back on, so the instructions in your system prompt to save memories apply again to what comes from here on. Do not save what was said while it was off unless the user asks."
)
