package builtin

import (
	"fmt"
	"strconv"
	"strings"
)

// The large output of Bash as Claude Code 2.1.339's Bash tool hands it
// to the model (docs/cc-parity/tool-audit.md §2.1, TOOL-30; parity
// harness longoutput/bash, 2026-12-10): the whole output is saved to a
// file and the model gets a <persisted-output> block naming it, with the
// first 2000 characters cut at a line end (Claude Code O4e) and "..."
// after them:
//
//	<persisted-output>
//	Output too large (164.9KB). Full output saved to: <path>
//
//	Preview (first 2KB):
//	<start>
//	...
//	</persisted-output>
//
// (2.1.336 showed the start and the end: "Preview (start and end):".)
const (
	persistedOpen       = "<persisted-output>"
	persistedClose      = "</persisted-output>"
	persistPreviewTotal = 2000
	// persistEscapeNote follows a preview whose angle brackets were
	// escaped.
	persistEscapeNote = "The backslash after each opening angle bracket and before each closing one in this preview was added by sxh; it is not in the output or the saved file.\n"
)

// persistedOutput renders the block for an output of size bytes saved to
// path, from its head (longer than the preview is fine). tail is unused
// since 2.1.339 and kept for the spool's callers.
func persistedOutput(size int64, path, head, tail string) string {
	_ = tail
	start := previewStart(head, persistPreviewTotal)
	var b strings.Builder
	fmt.Fprintf(&b, "Output too large (%s). Full output saved to: %s\n\n", formatFileSize(size), path)
	raw := "Preview (first " + formatFileSize(persistPreviewTotal) + "):\n" + start + "\n...\n"
	esc := escapeBrackets(raw)
	b.WriteString(esc)
	if esc != raw {
		b.WriteString(persistEscapeNote)
	}
	return persistedOpen + "\n" + b.String() + persistedClose
}

// previewStart is Claude Code's O4e: the first n characters, cut at the
// last line end when that keeps more than half.
func previewStart(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if utf16Len(s) <= n {
		return strings.TrimRight(s, "\n")
	}
	head := utf16Prefix(s, n)
	if i := strings.LastIndexByte(head, '\n'); i >= 0 && utf16Len(head[:i]) > n/2 {
		return head[:i]
	}
	return head
}

// utf16Len (the JavaScript length of a string) is in grep.go.

// utf16Prefix returns the longest prefix of s of at most n UTF-16 code
// units.
func utf16Prefix(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// formatFileSize is Claude Code's byte formatter (bn): "1023 bytes",
// "106.3KB", "1GB".
func formatFileSize(n int64) string {
	fixed := func(v float64) string {
		return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0")
	}
	round1 := func(v float64) float64 {
		f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 1, 64), 64)
		return f
	}
	kb := float64(n) / 1024
	if kb < 1 {
		return fmt.Sprintf("%d bytes", n)
	}
	if round1(kb) < 1024 {
		return fixed(kb) + "KB"
	}
	mb := kb / 1024
	if round1(mb) < 1024 {
		return fixed(mb) + "MB"
	}
	return fixed(mb/1024) + "GB"
}

// Angle brackets Claude Code escapes in a preview: ASCII and the
// lookalikes its sanitizer folds onto them.
const (
	openBrackets  = "<≪⋘⪡⫷⟪︽"
	closeBrackets = ">≫⋙⪢⫸⟫︾"
)

// escapeBrackets puts a backslash after each opening angle bracket and
// before each closing one, so that the output cannot close or open a tag
// around it.
func escapeBrackets(s string) string {
	if !strings.ContainsAny(s, openBrackets+closeBrackets) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case strings.ContainsRune(openBrackets, r):
			b.WriteRune(r)
			b.WriteByte('\\')
		case strings.ContainsRune(closeBrackets, r):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
