package ccprompt

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// Pasted text in a prompt, as Claude Code 2.1.337 sends it (bundle Zit,
// HYn, Ebr, FQ, NQ, Z0e): each paste goes between
// <pasted_content id="xxxx"> and </pasted_content id="xxxx"> tags whose
// id is the first 4 hex digits of the SHA-256 of the session id, and the
// harness tells the model how to read them (PastedContentNote).

// PasteTag is the tag name.
const PasteTag = "pasted_content"

// PasteMinChars is the shortest paste (trimmed) that is tagged when it
// stays inline in the prompt (bundle lun).
const PasteMinChars = 20

// PasteID is the id of a session's paste tags (bundle Z0e).
func PasteID(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:])[:4]
}

// PasteOpen and PasteClose are the tags of one block (bundle HYn, Ebr).
func PasteOpen(id string) string  { return `<pasted_content id="` + id + "\">\n" }
func PasteClose(id string) string { return `</pasted_content id="` + id + "\">\n" }

// WrapPaste is one tagged block (bundle FQ): a blank line, the opening
// tag, the text (neutralised, with a final newline) and the closing tag.
func WrapPaste(text, id string) string {
	t := NeutralizePaste(text)
	if !strings.HasSuffix(t, "\n") {
		t += "\n"
	}
	return "\n\n" + PasteOpen(id) + t + PasteClose(id)
}

var pasteTagRE = regexp.MustCompile(`(?i)<(\s*/?\s*pasted_content)`)

// NeutralizePaste makes paste tags in text inert as Claude Code does
// (bundle NQ): a backslash after the "<" of each opening or closing tag.
func NeutralizePaste(text string) string {
	if !strings.Contains(text, "<") {
		return text
	}
	return pasteTagRE.ReplaceAllString(text, `<\$1`)
}

// PasteSegment is one part of a prompt to tag: typed text, or a paste.
type PasteSegment struct {
	Text  string
	Paste bool
}

// TagPastes joins the parts of a prompt as Claude Code's composer sends
// them (bundle Be, Ue): typed text neutralised, each paste a tagged
// block, and a line break after a block when the next text does not
// start with one.
func TagPastes(parts []PasteSegment, id string) string {
	var out []string
	for _, p := range parts {
		if p.Paste {
			out = append(out, WrapPaste(p.Text, id))
		} else {
			out = append(out, NeutralizePaste(p.Text))
		}
	}
	var b strings.Builder
	for i, s := range out {
		b.WriteString(s)
		if parts[i].Paste && i+1 < len(out) && out[i+1] != "" && !strings.HasPrefix(out[i+1], "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

var pasteBlockRE = regexp.MustCompile(`(?s)\n{0,2}<pasted_content id="([0-9a-f]{4})">\n(.*?)\n</pasted_content id="([0-9a-f]{4})">\n?\n?`)

// UntagPastes is the text a person reads for a tagged prompt: each block
// replaced by its text (the tags and their id are not shown).
func UntagPastes(text string) string {
	if !strings.Contains(text, "<pasted_content id=\"") {
		return text
	}
	out := pasteBlockRE.ReplaceAllStringFunc(text, func(m string) string {
		sm := pasteBlockRE.FindStringSubmatch(m)
		if sm[1] != sm[3] {
			return m
		}
		lead := ""
		if strings.HasPrefix(m, "\n") {
			lead = "\n"
		}
		return lead + sm[2] + "\n"
	})
	return strings.TrimRight(out, "\n")
}
