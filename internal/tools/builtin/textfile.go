package builtin

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/tools"
)

// How Claude Code 2.1.358's Edit and Write treat a file's bytes (live,
// parity runs oddedit and oddedit2; bundle 2.1.337 `o3n`, `dat`):
//
//   - a file that is not UTF-8 text (a legacy encoding, NUL bytes,
//     UTF-16BE, UTF-32) is refused, nothing is written;
//   - UTF-16LE behind its byte-order mark is edited as text and written
//     back as UTF-16LE; a UTF-8 byte-order mark is kept;
//   - Edit matches against the text with "\r\n" read as "\n", so an
//     old_string with "\r\n" is not found; the lines it does not touch
//     keep their endings, the lines it writes take the file's (CRLF when
//     the first 4096 characters have more "\r\n" than lone "\n");
//   - trailing blanks of the lines of new_string and of Write's content
//     are dropped, except in Markdown.

// textFileEnc is how a file's text is stored.
type textFileEnc struct {
	utf16le bool // UTF-16LE behind FF FE
	bom     bool // UTF-8 behind EF BB BF
}

// decodeTextFile is the text of raw and how to write it back.
func decodeTextFile(raw []byte) (string, textFileEnc) {
	switch {
	case len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE:
		return decodeUTF16LE(raw[2:]), textFileEnc{utf16le: true}
	case len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF:
		return string(raw[3:]), textFileEnc{bom: true}
	}
	return string(raw), textFileEnc{}
}

// encode is text as the file stores it.
func (e textFileEnc) encode(text string) []byte {
	switch {
	case e.utf16le:
		u := utf16.Encode([]rune(text))
		out := make([]byte, 2, 2+2*len(u))
		out[0], out[1] = 0xFF, 0xFE
		for _, c := range u {
			out = append(out, byte(c), byte(c>>8))
		}
		return out
	case e.bom:
		return append([]byte{0xEF, 0xBB, 0xBF}, text...)
	}
	return []byte(text)
}

// crlfFile reports a file whose lines end with "\r\n": more of them
// than lone "\n" in its first 4096 characters.
func crlfFile(text string) bool {
	if len(text) > 4096 {
		text = text[:4096]
	}
	crlf := strings.Count(text, "\r\n")
	return crlf > strings.Count(text, "\n")-crlf
}

// restoreLineEndings gives the edited text its line endings: raw is the
// file's text, norm the same with "\r\n" read as "\n", updated the
// edited norm. The lines before and after the change keep the endings
// they had; the changed lines take CRLF in a CRLF file.
func restoreLineEndings(raw, norm, updated string) string {
	if !strings.Contains(raw, "\r\n") {
		return updated
	}
	rawLines := strings.SplitAfter(raw, "\n")
	normLines := strings.SplitAfter(norm, "\n")
	updLines := strings.SplitAfter(updated, "\n")
	p := 0
	for p < len(normLines) && p < len(updLines) && normLines[p] == updLines[p] {
		p++
	}
	s := 0
	for s < len(normLines)-p && s < len(updLines)-p && normLines[len(normLines)-1-s] == updLines[len(updLines)-1-s] {
		s++
	}
	middle := strings.Join(updLines[p:len(updLines)-s], "")
	if crlfFile(raw) {
		middle = strings.ReplaceAll(strings.ReplaceAll(middle, "\r\n", "\n"), "\n", "\r\n")
	}
	return strings.Join(rawLines[:p], "") + middle + strings.Join(rawLines[len(rawLines)-s:], "")
}

// The conversation keeps an Edit's new_string and a Write's content as
// they were written: without the blanks that end their lines
// (tools.RecordedInput).
func init() {
	for name, field := range map[string]string{"Edit": "new_string", "Write": "content"} {
		tools.RegisterRecordedInput(name, func(input json.RawMessage) json.RawMessage {
			var a struct {
				FilePath string `json:"file_path"`
				Path     string `json:"path"`
			}
			if json.Unmarshal(input, &a) != nil {
				return input
			}
			if a.FilePath != "" {
				a.Path = a.FilePath
			}
			return tools.RewriteStringField(input, field, func(s string) string { return stripTrailingBlanks(a.Path, s) })
		})
	}
}

// stripTrailingBlanks drops the blanks that end each line of text,
// unless path names a Markdown file (where two spaces end a line).
func stripTrailingBlanks(path, text string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".mdx":
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for len(text) > 0 {
		i := strings.IndexAny(text, "\r\n")
		line, end := text, ""
		if i >= 0 {
			line, end = text[:i], text[i:i+1]
			if strings.HasPrefix(text[i:], "\r\n") {
				end = "\r\n"
			}
		}
		b.WriteString(strings.TrimRightFunc(line, unicode.IsSpace))
		b.WriteString(end)
		text = text[len(line)+len(end):]
	}
	return b.String()
}

// lossyUTF8 is s with what is not UTF-8 replaced as a JavaScript
// TextDecoder replaces it: one U+FFFD for every byte that can start or
// continue nothing, and one for a sequence cut short. Claude Code
// 2.1.358 shows the two bytes FE FF of a UTF-16 big-endian mark as two
// U+FFFD (live, parity scenario oddedit2 step 56).
func lossyUTF8(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r != utf8.RuneError || size != 1 {
			b.WriteString(s[i : i+size])
			i += size
			continue
		}
		b.WriteRune(utf8.RuneError)
		i += truncatedUTF8(s[i:])
	}
	return b.String()
}

// truncatedUTF8 is the number of bytes at the start of s that one U+FFFD
// stands for: the longest start of a UTF-8 sequence there, at least 1.
func truncatedUTF8(s string) int {
	lo, hi, need := byte(0x80), byte(0xBF), 0
	switch c := s[0]; {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c == 0xE0:
		lo, need = 0xA0, 2
	case c == 0xED:
		hi, need = 0x9F, 2
	case c >= 0xE1 && c <= 0xEF:
		need = 2
	case c == 0xF0:
		lo, need = 0x90, 3
	case c == 0xF4:
		hi, need = 0x8F, 3
	case c >= 0xF1 && c <= 0xF3:
		need = 3
	}
	n := 1
	for ; n <= need && n < len(s); n++ {
		if s[n] < lo || s[n] > hi {
			break
		}
		lo, hi = 0x80, 0xBF
	}
	return n
}
